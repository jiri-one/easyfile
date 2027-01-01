package one.jiri.easyfile

import android.app.Notification
import android.app.Service
import android.content.Context
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.IpPrefix
import android.net.LinkAddress
import android.net.LinkProperties
import android.net.RouteInfo
import android.net.wifi.WifiManager
import android.os.Looper
import android.os.SystemClock.elapsedRealtime
import android.os.VibratorManager
import androidx.wear.ongoing.OngoingActivity
import java.net.InetAddress
import java.time.Duration
import java.util.concurrent.Executor
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.launchIn
import kotlinx.coroutines.flow.onEach
import org.json.JSONArray
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.shadows.ShadowNetwork
import org.robolectric.shadows.ShadowPowerManager
import org.robolectric.shadows.ShadowSystemClock

internal class Watch : Host {
    override var io: CoroutineDispatcher = Dispatchers.Main.immediate
    override val traffic get() = Traffic(reached, moving, file)
    var moving = false
    var reached = false
    var file: Transfer? = null
    var link: LinkProperties? = null
    var listening = false
    var portTaken = false
    var broken = false
    var paired: Long? = null
    var code: String? = null
    var expires = Long.MAX_VALUE
    var onStop = {}
    private var codes = 0

    override fun ensure(app: Context) {
        if (broken) throw UnsatisfiedLinkError("Missing library")
    }

    override fun network(link: LinkProperties?) {
        this.link = link
        reached = false
    }

    override fun open() {
        check(!portTaken) { "Port in use" }
        listening = true
    }

    override fun stop(): Boolean {
        listening = false
        onStop()
        return true
    }

    override fun call(method: String, path: String): String = when ("$method $path") {
        "GET /v1/devices" -> JSONArray().apply {
            paired?.let { put(JSONObject().put("id", "a").put("name", "Desktop").put("paired", it)) }
        }.toString()
        "POST /v1/pairing" -> {
            check(listening)
            code = if (codes++ == 0) "KD7F-M2QX-9RTA-5HJK" else "KD7F-M2QX-9RTA-ABCD"
            JSONObject().put("code", code).put("expires", expires).toString()
        }
        "DELETE /v1/pairing" -> {
            code = null
            ""
        }
        else -> error("$method $path")
    }
}

@RunWith(RobolectricTestRunner::class)
class AccessServiceTest {
    private val app = RuntimeEnvironment.getApplication()
    private val main = shadowOf(Looper.getMainLooper())
    private val scope = CoroutineScope(Dispatchers.Main.immediate)
    private val watch = Watch()
    private var controller = Robolectric.buildService(AccessService::class.java)
    private val service get() = shadowOf(controller.get())
    private val wake get() = ShadowPowerManager.getLatestWakeLock()
    private val wifi = shadowOf(app.getSystemService(WifiManager::class.java))
    private val callbacks get() = shadowOf(controller.get().getSystemService(ConnectivityManager::class.java)).networkCallbacks
    private val vibrator get() = shadowOf(controller.get().getSystemService(VibratorManager::class.java).defaultVibrator)
    private val network = ShadowNetwork.newInstance(1)
    private val state get() = Access.state.value
    private val start = elapsedRealtime()
    private val updates get() = shadowOf(app).broadcastIntents.count { it.action == "androidx.wear.tiles.action.REQUEST_TILE_UPDATE" }

    @Before
    fun setUp() {
        backend = watch
    }

    @After
    fun tearDown() {
        scope.cancel()
        controller.destroy()
        main.idle()
        backend = Backend
    }

    private fun advance(ms: Long) = main.idleFor(Duration.ofMillis(ms))

    private fun launch() {
        Access.open(app)
        assertEquals(AccessService::class.java.name, shadowOf(app).nextStartedService.component!!.className)
        controller.create().startCommand(0, 1)
        main.idle()
    }

    private fun open() {
        launch()
        assertTrue(state.error, watch.listening)
        assertEquals(ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE, controller.get().foregroundServiceType)
        assertTrue(wake.isHeld)
        assertEquals(1, wifi.activeLockCount)
        assertEquals(1, callbacks.size)
        assertEquals(Wifi.STARTING, state.wifi)
    }

    private fun closed() {
        assertNull(state.until)
        assertFalse(watch.listening)
        assertTrue(service.isStoppedBySelf)
        assertTrue(service.isForegroundStopped)
        assertFalse(service.isLastForegroundNotificationAttached)
        assertFalse(wake.isHeld)
        assertEquals(0, wifi.activeLockCount)
        assertTrue(callbacks.isEmpty())
    }

    private fun notification(end: Long?) {
        val note = service.lastForegroundNotification
        assertEquals(Notification.CATEGORY_SERVICE, note.category)
        assertTrue(note.flags and Notification.FLAG_ONGOING_EVENT != 0)
        val word = app.getString(if (end == null) R.string.closing else R.string.access_open)
        assertEquals(word, note.extras.getString(Notification.EXTRA_TEXT))
        val ongoing = checkNotNull(OngoingActivity.recoverOngoingActivity(app))
        assertEquals(MainActivity::class.java.name, shadowOf(ongoing.touchIntent).savedIntent.component!!.className)
        val text = ongoing.status!!.getText(app, (end ?: 0) - 65_000).toString()
        assertEquals(if (end == null) word else "01:05 $word", text)
    }

    @Test
    fun preparingAndAnUnrequestedServiceStartKeepAccessClosed() {
        Access.prepare(app)
        main.idle()
        assertFalse(state.paired)
        assertNull(shadowOf(app).nextStartedService)
        val work = mutableListOf<Runnable>()
        watch.io = Executor { work += it }.asCoroutineDispatcher()
        controller.create()
        // Android ends an app whose started service does not come to the foreground.
        assertTrue(service.isLastForegroundNotificationAttached)
        assertEquals(Service.START_NOT_STICKY, controller.get().onStartCommand(null, 0, 1))
        work.single().run()
        closed()
    }

    @Test
    fun tenMinutesThenEverythingIsReleased() {
        open()
        notification(start + 600_000)
        advance(599_999)
        assertTrue(watch.listening)
        advance(1)
        closed()
        assertEquals(2, updates)
        Access.close()
        closed()
    }

    @Test
    fun extraTimeAddsToWhatIsLeft() {
        open()
        advance(240_000)
        Access.open(app)
        main.idle()
        assertNull(shadowOf(app).nextStartedService)
        notification(start + 1_200_000)
        assertEquals(2, updates)
        advance(959_999)
        assertTrue(watch.listening)
        advance(1)
        closed()
    }

    @Test
    fun sleepingDoesNotAddTime() {
        open()
        ShadowSystemClock.simulateDeepSleep(Duration.ofMinutes(11))
        advance(1000)
        closed()
    }

    @Test
    fun notificationClosesNow() {
        open()
        val close = service.lastForegroundNotification.actions.single()
        assertEquals(app.getString(R.string.close), close.title)
        controller.get().onStartCommand(shadowOf(close.actionIntent).savedIntent, 0, 2)
        main.idle()
        closed()
    }

    @Test
    fun closingBeforeTheServiceStartsDoesNotOpenTheListener() {
        watch.portTaken = true
        Access.open(app)
        Access.close()
        controller.create().startCommand(0, 1)
        main.idle()
        closed()
        assertNull(state.error)
    }

    @Test
    fun destroyingTheServiceAlsoClosesTheListenerAndReleasesWifi() {
        open()
        connect()
        controller.destroy()
        main.idle()
        closed()
        assertNull(watch.link)
    }

    @Test
    fun transferOutlastsTheDeadline() {
        open()
        watch.moving = true
        advance(610_000)
        notification(null)
        assertTrue(watch.listening)
        assertTrue(wake.isHeld)
        assertEquals(2, updates)
        watch.moving = false
        advance(1000)
        closed()
    }

    @Test
    fun closingDuringTransferCanBeExtended() {
        open()
        watch.moving = true
        Access.close()
        advance(30_000)
        notification(null)
        Access.open(app)
        main.idle()
        notification(start + 630_000)
        watch.moving = false
        advance(599_999)
        assertTrue(watch.listening)
        advance(1)
        closed()
    }

    @Test
    fun openingWhileItClosesStartsAgain() {
        open()
        connect()
        watch.onStop = {
            watch.onStop = {}
            Access.open(app)
        }
        Access.close()
        main.idle()
        assertTrue(watch.listening)
        assertEquals(Wifi.STARTING, state.wifi)
        assertNull(state.address)
        connect()
        advance(600_000)
        closed()
    }

    @Test
    fun closingWaitsForTheWholeBatch() {
        open()
        val files = mutableListOf<Transfer?>()
        val poll = Access.transfer().onEach { files.add(it) }.launchIn(scope)
        main.idle()
        watch.moving = true
        val first = Transfer("A", 33, 99)
        watch.file = first
        advance(1000)
        Access.close()
        watch.file = null
        advance(1000)
        assertTrue(watch.listening)
        val second = Transfer("B", 2, 4)
        watch.file = second
        advance(1000)
        watch.moving = false
        advance(1000)
        closed()
        assertEquals(listOf(null, first, first, second, null), files)
        poll.cancel()
        advance(3000)
        assertEquals(5, files.size)
    }

    @Test
    fun unavailablePortClosesWithReason() {
        watch.portTaken = true
        launch()
        closed()
        assertEquals("Port in use", state.error)
    }

    @Test
    fun missingLibraryClosesWithReason() {
        watch.broken = true
        launch()
        closed()
        assertEquals("Missing library", state.error)
    }

    @Test
    fun aFailedPreparationDoesNotEndAnOpenAccess() {
        open()
        watch.broken = true
        Access.prepare(app)
        main.idle()
        assertNotNull(state.until)
        assertNull(state.error)
    }

    private fun connect(address: String = "192.0.2.2/24", gateway: String = "192.0.2.1") {
        val link = LinkProperties().apply {
            interfaceName = "wlan0"
            setLinkAddresses(listOf(LinkAddress::class.java.getConstructor(String::class.java).newInstance(address)))
            val route = RouteInfo::class.java.getConstructor(IpPrefix::class.java, InetAddress::class.java, String::class.java)
            addRoute(route.newInstance(null, InetAddress.getByName(gateway), interfaceName))
        }
        callbacks.single().onLinkPropertiesChanged(network, link)
        main.idle()
        assertEquals(address.substringBefore('/'), state.address)
        assertEquals(link, watch.link)
    }

    @Test
    fun missingThenLateThenLostWifiOnlyWarnsOnce() {
        open()
        advance(9999)
        assertEquals(Wifi.STARTING, state.wifi)
        advance(1)
        assertEquals(Wifi.MISSING, state.wifi)
        assertTrue(vibrator.isVibrating)
        assertArrayEquals(longArrayOf(0, 80, 120, 80), vibrator.pattern)
        advance(1000)
        connect()
        assertEquals(Wifi.READY, state.wifi)
        callbacks.single().onLost(network)
        advance(9999)
        assertNull(state.address)
        assertNull(watch.link)
        assertEquals(Wifi.STARTING, state.wifi)
        advance(1)
        assertEquals(Wifi.MISSING, state.wifi)
        assertFalse(vibrator.isVibrating)
        connect()
        assertEquals(Wifi.READY, state.wifi)
    }

    @Test
    fun incompleteLinkUpdatesDoNotInterruptWifi() {
        open()
        connect()
        advance(15_000)
        callbacks.single().onLinkPropertiesChanged(network, LinkProperties())
        callbacks.single().onLost(ShadowNetwork.newInstance(2))
        advance(11_000)
        assertEquals(Wifi.READY, state.wifi)
        assertEquals("192.0.2.2", state.address)
        assertNull(vibrator.pattern)
    }

    @Test
    fun remembersOnlyNetworksWhereAnotherMachineReachedTheWatch() {
        open()
        connect()
        watch.reached = true
        advance(1000)
        Access.close()
        main.idle()
        closed()
        controller.destroy()
        controller = Robolectric.buildService(AccessService::class.java)
        open()
        connect("192.0.2.99/24")
        assertEquals(Wifi.READY, state.wifi)
        connect(gateway = "192.0.2.254")
        assertEquals(Wifi.OTHER, state.wifi)
        connect("192.0.2.2/25")
        assertEquals(Wifi.OTHER, state.wifi)
        watch.reached = true
        advance(1000)
        assertEquals(Wifi.READY, state.wifi)
        connect()
        assertEquals(Wifi.OTHER, state.wifi)
    }

    @Test
    fun aCodeNeedsAnAddressAndGoesAwayWithTheScreen() {
        open()
        val seen = mutableListOf<Pairing>()
        val job = Access.pairing().onEach { seen.add(it) }.launchIn(scope)
        main.idle()
        assertNull(watch.code)
        watch.expires = 0
        connect()
        assertEquals(Pairing(code = "KD7F-M2QX-9RTA-5HJK"), seen.last())
        watch.expires = Long.MAX_VALUE
        advance(999)
        assertEquals("KD7F-M2QX-9RTA-5HJK", watch.code)
        advance(1)
        assertEquals(Pairing(code = "KD7F-M2QX-9RTA-ABCD"), seen.last())
        job.cancel()
        main.idle()
        assertNull(watch.code)
    }

    @Test
    fun losingTheAddressWithdrawsTheCode() {
        open()
        connect()
        val seen = mutableListOf<Pairing>()
        Access.pairing().onEach { seen.add(it) }.launchIn(scope)
        main.idle()
        assertNotNull(watch.code)
        callbacks.single().onLost(network)
        main.idle()
        assertNull(watch.code)
        assertEquals(Pairing(), seen.last())
        connect()
        assertNotNull(seen.last().code)
        Access.close()
        main.idle()
        assertNull(watch.code)
    }

    @Test
    fun aNewMachinePairs() {
        open()
        connect()
        val seen = mutableListOf<Pairing>()
        Access.pairing().onEach { seen.add(it) }.launchIn(scope)
        main.idle()
        assertFalse(state.paired)
        watch.paired = 123L
        advance(5000)
        assertTrue(state.paired)
        assertEquals(listOf(Pairing(code = "KD7F-M2QX-9RTA-5HJK"), Pairing(machine = "Desktop")), seen)
    }

    @Test
    fun aMachinePairsAgainWithTheSameIdAndName() {
        watch.paired = 123L
        open()
        assertTrue(state.paired)
        connect()
        val seen = mutableListOf<Pairing>()
        Access.pairing().onEach { seen.add(it) }.launchIn(scope)
        advance(1000)
        assertNotNull(seen.single().code)
        watch.paired = 124L
        advance(1000)
        assertEquals(Pairing(machine = "Desktop"), seen.last())
    }
}
