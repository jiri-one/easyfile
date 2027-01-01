package one.jiri.easyfile

import android.app.ActivityManager
import android.app.ActivityManager.RunningAppProcessInfo
import android.app.Notification
import android.app.NotificationManager
import android.content.Intent
import android.content.IntentSender
import android.content.pm.ApplicationInfo
import android.content.pm.FeatureInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageInstaller.InstallConstraints
import android.content.pm.PackageInstaller.InstallConstraintsResult
import android.content.pm.PackageInstaller.Session
import android.content.pm.PackageManager
import android.content.pm.Signature
import android.content.pm.SigningInfo
import android.os.Looper
import android.os.Process
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.io.OutputStream
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.Implementation
import org.robolectric.annotation.Implements
import org.robolectric.shadow.api.Shadow
import org.robolectric.shadows.ShadowPackageInstaller

@Implements(PackageInstaller::class)
class WatchInstaller : ShadowPackageInstaller() {
    val waiting = mutableListOf<Pair<String, IntentSender>>()

    @Implementation
    fun waitForInstallConstraints(names: List<String>, constraints: InstallConstraints, callback: IntentSender, ms: Long) {
        assertTrue(constraints.isAppNotForegroundRequired)
        // Any traffic in the last ten minutes counts as interacting, so EasyFile itself would wait for hours.
        assertFalse(constraints.isAppNotInteractingRequired)
        waiting += names.single() to callback
    }
}

private var full = false

@Implements(Session::class)
class WatchSession : ShadowPackageInstaller.ShadowSession() {
    val bytes = ByteArrayOutputStream()
    lateinit var receiver: IntentSender

    @Implementation
    override fun openWrite(name: String, offset: Long, length: Long): OutputStream =
        if (full) throw IOException("No space") else bytes

    @Implementation
    override fun commit(statusReceiver: IntentSender) {
        receiver = statusReceiver
    }
}

@RunWith(RobolectricTestRunner::class)
@Config(shadows = [WatchInstaller::class, WatchSession::class])
class OffersTest {
    private val app = RuntimeEnvironment.getApplication()
    private val main = shadowOf(Looper.getMainLooper())
    private val packages = shadowOf(app.packageManager)
    private val installer = app.packageManager.packageInstaller
    private val waiting = (shadowOf(installer) as WatchInstaller).waiting
    private val sessions get() = installer.mySessions
    private val session get() = Shadow.extract<WatchSession>(installer.openSession(sessions.last().sessionId))
    private val manager = app.getSystemService(NotificationManager::class.java)
    private val notes get() = manager.activeNotifications.map { it.notification }
    private val offers get() = Offers.list.value
    private val offer get() = offers.single()
    private val file = File(app.filesDir, "timer.apk")
    private val installed = File(app.filesDir, "base.apk")
    private val name = "example.timer"

    @Before
    fun setUp() {
        packages.setCanRequestPackageInstalls(true)
        file.writeText("new")
        installed.writeText("old")
        full = false
    }

    @After
    fun tearDown() {
        app.filesDir.deleteRecursively()
        refresh()
    }

    private fun finishWork() {
        main.idle()
        runBlocking(Offers.io) {}
        main.idle()
    }

    private fun info(version: Long, key: String = "12", watch: Boolean = true) = PackageInfo().apply {
        packageName = name
        longVersionCode = version
        versionName = "$version.0"
        applicationInfo = ApplicationInfo().also {
            it.packageName = name
            it.nonLocalizedLabel = "Timer"
            it.sourceDir = installed.path
        }
        signingInfo = SigningInfo().also { shadowOf(it).setSignatures(arrayOf(Signature(key))) }
        if (watch) reqFeatures = arrayOf(FeatureInfo().apply {
            name = PackageManager.FEATURE_WATCH
            flags = FeatureInfo.FLAG_REQUIRED
        })
    }

    private fun old(version: Long = 1, ours: Boolean = false) {
        packages.installPackage(info(version))
        val installer = if (ours) app.packageName else "example.store"
        packages.setInstallSourceInfo(name, installer, installer)
    }

    private fun receive(apk: PackageInfo? = info(2), path: File = file) {
        if (apk != null) packages.setPackageArchiveInfo(path.path, apk)
        Offers.arrived(app, listOf(path.path))
        finishWork()
    }

    private fun refresh() {
        Offers.refresh(app)
        finishWork()
    }

    private fun install(path: File = file) {
        Offers.install(app, path.path)
        finishWork()
    }

    private fun send(receiver: IntentSender, extras: Intent) {
        receiver.sendIntent(app, 0, extras, null, null)
        finishWork()
    }

    private fun appIsNotInUse(satisfied: Boolean = true, answer: IntentSender = waiting.last().second) {
        val result = InstallConstraintsResult::class.java.getConstructor(Boolean::class.java).newInstance(satisfied)
        send(answer, Intent().putExtra(PackageInstaller.EXTRA_INSTALL_CONSTRAINTS_RESULT, result))
    }

    private fun status(value: Int, message: String? = null) =
        send(
            session.receiver,
            Intent().putExtra(PackageInstaller.EXTRA_STATUS, value)
                .putExtra(PackageInstaller.EXTRA_STATUS_MESSAGE, message)
                .putExtra(PackageInstaller.EXTRA_PACKAGE_NAME, name)
                .putExtra(Intent.EXTRA_INTENT, Intent("example.confirm")),
        )

    private fun Notification.text() = extras.getString(Notification.EXTRA_TEXT)!!

    private fun Notification.tap() = shadowOf(contentIntent).savedIntent

    @Test
    fun theWorstObstacleIsShownAndNothingCanBeInstalled() {
        old(3)
        packages.setCanRequestPackageInstalls(false)
        fun blocked(obstacle: Obstacle) {
            assertEquals(obstacle, offer.obstacle)
            assertTrue(notes.single().text().endsWith(app.getString(obstacle.text)))
            assertTrue(notes.single().actions.isNullOrEmpty())
            install()
            assertTrue(sessions.isEmpty())
        }
        receive(null)
        blocked(Obstacle.UNREADABLE)
        receive(info(2, key = "34", watch = false))
        blocked(Obstacle.PHONE)
        receive(info(2, key = "34"))
        blocked(Obstacle.SIGNATURE)
        receive()
        blocked(Obstacle.OLDER)
        receive(info(4))
        blocked(Obstacle.PERMISSION)
        packages.setCanRequestPackageInstalls(true)
        refresh()
        assertNull(offer.obstacle)
        assertEquals(1, notes.single().actions.size)
    }

    @Test
    fun aNewAppIsOfferedUntilItIsReallyInstalled() {
        receive()
        assertEquals(Offer(file.path, "Timer", "2.0"), offer)
        assertEquals("Timer", notes.single().extras.getString(Notification.EXTRA_TITLE))
        assertEquals(file.path, notes.single().tap().identifier)
        val action = shadowOf(notes.single().actions.single().actionIntent).savedIntent
        assertEquals(Offers.INSTALL, action.action)
        assertEquals(file.path, action.identifier)
        install()
        assertTrue(offer.installing)
        install()
        assertEquals(1, sessions.size)
        assertArrayEquals(file.readBytes(), session.bytes.toByteArray())
        status(PackageInstaller.STATUS_PENDING_USER_ACTION)
        assertEquals("example.confirm", shadowOf(app).nextStartedActivity.action)
        assertFalse(offer.installing)
        old(2, ours = true)
        file.copyTo(installed, overwrite = true)
        status(PackageInstaller.STATUS_SUCCESS)
        assertTrue(offers.isEmpty())
        assertTrue(notes.isEmpty())
    }

    @Test
    fun anAppInstalledFromElsewhereHasToAsk() {
        old()
        receive()
        assertTrue(waiting.isEmpty())
        assertEquals("1.0 → 2.0 · ${app.getString(R.string.same_signature)}", notes.single().text())
        install()
        status(PackageInstaller.STATUS_FAILURE, "Something else")
        assertEquals("Something else", offer.failure)
        assertFalse(offer.installing)
        assertEquals(1, notes.single().actions.size)
    }

    @Test
    fun onlyARealFailureIsExplained() {
        receive()
        install()
        status(PackageInstaller.STATUS_FAILURE_ABORTED, "INSTALL_FAILED_ABORTED: User rejected permissions")
        assertNull(offer.failure)
        install()
        status(PackageInstaller.STATUS_FAILURE_INCOMPATIBLE, "INSTALL_FAILED_NO_MATCHING_ABIS: Failed to extract")
        assertEquals(app.getString(R.string.incompatible), offer.failure)
        install()
        assertNull(offer.failure)
    }

    @Test
    fun ourOwnAppIsUpdatedByItselfOnceItIsNotInUse() {
        old(ours = true)
        receive()
        refresh()
        assertEquals(name, waiting.single().first)
        assertTrue(offers.isEmpty())
        assertTrue(notes.isEmpty())
        assertTrue(sessions.isEmpty())
        appIsNotInUse()
        assertTrue(offers.isEmpty())
        assertArrayEquals(file.readBytes(), session.bytes.toByteArray())
        old(2, ours = true)
        file.copyTo(installed, overwrite = true)
        status(PackageInstaller.STATUS_SUCCESS)
        assertTrue(offers.isEmpty())
        assertEquals(app.getString(R.string.updated, "2.0"), notes.single().text())
        assertEquals(600_000L, notes.single().timeoutAfter)
    }

    @Test
    fun anUpdateThatAndroidWantsToConfirmBecomesAnOffer() {
        old(ours = true)
        receive()
        appIsNotInUse()
        status(PackageInstaller.STATUS_PENDING_USER_ACTION)
        assertNull(shadowOf(app).nextStartedActivity)
        assertNull(offer.failure)
        assertEquals(1, notes.single().actions.size)
        refresh()
        assertEquals(1, waiting.size)
        appIsNotInUse()
        assertEquals(1, sessions.size)
        install()
        status(PackageInstaller.STATUS_PENDING_USER_ACTION)
        assertEquals("example.confirm", shadowOf(app).nextStartedActivity.action)
        receive()
        assertEquals(2, waiting.size)
        assertTrue(offers.isEmpty())
    }

    @Test
    fun onlyTheNewestBuildThatCanBeInstalledIsOffered() {
        old()
        receive()
        receive(info(4, key = "34"), File(app.filesDir, "foreign.apk").apply { writeText("foreign") })
        assertEquals(listOf("4.0", "2.0"), offers.map { it.version })
        receive(info(3), File(app.filesDir, "timer-3.apk").apply { writeText("newer") })
        assertEquals(listOf("3.0", "4.0"), offers.map { it.version })
        assertEquals(2, notes.size)
    }

    @Test
    fun aBuildForPhonesDoesNotHideTheOneForTheWatch() {
        receive()
        receive(info(3, watch = false), File(app.filesDir, "phone.apk").apply { writeText("phone") })
        assertEquals("2.0", offer.version)
    }

    @Test
    fun onlyTheNewerOfTwoWaitingBuildsIsInstalled() {
        val newer = File(app.filesDir, "timer-3.apk").apply { writeText("newer") }
        old(ours = true)
        receive()
        receive(info(3), newer)
        for ((_, answer) in waiting.toList()) appIsNotInUse(answer = answer)
        assertEquals(1, sessions.size)
        assertArrayEquals(newer.readBytes(), session.bytes.toByteArray())
    }

    @Test
    fun aQuietUpdateThatDoesNotFitBecomesAnOffer() {
        old(ours = true)
        receive()
        full = true
        appIsNotInUse()
        assertEquals("No space", offer.failure)
        assertEquals(1, notes.size)
        assertTrue(sessions.isEmpty())
    }

    @Test
    fun permissionGivenInTheSettingsUnlocksTheOffer() {
        backend = Watch()
        val activity = Robolectric.buildActivity(MainActivity::class.java).create().start().resume()
        packages.setCanRequestPackageInstalls(false)
        receive()
        assertEquals(Obstacle.PERMISSION, offer.obstacle)
        packages.setCanRequestPackageInstalls(true)
        activity.pause().resume()
        finishWork()
        assertNull(offer.obstacle)
        backend = Backend
    }

    @Test
    fun anAppInUseForTheWholeDayIsOffered() {
        old(ours = true)
        receive()
        appIsNotInUse(satisfied = false)
        assertTrue(sessions.isEmpty())
        assertNull(offer.obstacle)
        assertEquals(1, notes.size)
    }

    @Test
    fun aNewProcessWaitsAgain() {
        old(ours = true)
        receive()
        val attempts = Offers::class.java.getDeclaredField("attempts").apply { isAccessible = true }.get(Offers)
        (attempts as MutableMap<*, *>).clear()
        refresh()
        assertEquals(2, waiting.size)
        assertTrue(offers.isEmpty())
    }

    @Test
    fun swipedAwayOffersComeBackOnlyWhenAsked() {
        val second = File(app.filesDir, "second.APK").apply { writeText("another") }
        receive()
        receive(path = second)
        assertEquals(listOf(second.path, file.path), offers.map { it.path })
        Offers.dismiss(app, offers.first())
        assertEquals(file.path, offer.path)
        finishWork()
        refresh()
        assertEquals(file.path, offer.path)
        assertEquals(2, notes.size)
        Offers.show(app, file.path)
        finishWork()
        assertEquals(listOf(file.path, second.path), offers.map { it.path })
        Offers.dismiss(app, offers.last())
        receive(path = second)
        assertEquals(listOf(second.path, file.path), offers.map { it.path })
    }

    @Test
    fun onlyNewsAwayFromTheScreenAlert() {
        fun importance() = manager.getNotificationChannel(notes.single().channelId).importance
        fun onScreen(importance: Int) {
            val process = RunningAppProcessInfo(app.packageName, Process.myPid(), null).also { it.importance = importance }
            shadowOf(app.getSystemService(ActivityManager::class.java)).setProcesses(listOf(process))
        }
        onScreen(RunningAppProcessInfo.IMPORTANCE_TOP_SLEEPING)
        receive()
        assertEquals(NotificationManager.IMPORTANCE_DEFAULT, importance())
        refresh()
        assertEquals(NotificationManager.IMPORTANCE_LOW, importance())
        receive()
        assertEquals(NotificationManager.IMPORTANCE_DEFAULT, importance())
        onScreen(RunningAppProcessInfo.IMPORTANCE_FOREGROUND)
        receive()
        assertEquals(NotificationManager.IMPORTANCE_LOW, importance())
    }

    @Test
    fun aSwipedAwayNotificationComesBackOnlyWithNews() {
        receive()
        manager.cancelAll()
        refresh()
        assertTrue(notes.isEmpty())
        receive()
        assertEquals(1, notes.size)
    }

    @Test
    fun anOfferEndsWithItsFileOrWhenItCanNeverBeInstalled() {
        receive()
        Offers.arrived(app, listOf(File(app.filesDir, "gone.apk").path, file.path + ".txt"))
        finishWork()
        assertEquals(file.path, offer.path)
        file.delete()
        Offers.arrived(app, listOf(file.path))
        finishWork()
        assertTrue(offers.isEmpty())
        assertTrue(notes.isEmpty())
        file.writeText("new")
        old(3)
        receive()
        Offers.dismiss(app, offer)
        finishWork()
        refresh()
        assertTrue(offers.isEmpty())
        assertTrue(notes.isEmpty())
        assertTrue(file.exists())
    }

    @Test
    fun anAppInAReceivedFolderIsOffered() {
        val folder = File(app.filesDir, "apps")
        val inside = File(folder, "new/timer.APK").apply { parentFile!!.mkdirs() }
        file.copyTo(inside)
        packages.setPackageArchiveInfo(inside.path, info(2))
        Offers.arrived(app, listOf(folder.path))
        finishWork()
        assertEquals(inside.path, offer.path)
    }

    @Test
    fun onlyAReceivedFileCanBeInstalled() {
        packages.setPackageArchiveInfo(file.path, info(2))
        install()
        assertTrue(sessions.isEmpty())
    }
}
