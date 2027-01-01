package one.jiri.easyfile

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.IpPrefix
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.wifi.WifiManager
import android.os.PowerManager
import android.os.SystemClock.elapsedRealtime
import android.os.VibrationEffect
import android.os.VibratorManager
import androidx.core.app.NotificationCompat
import androidx.core.content.edit
import androidx.wear.ongoing.OngoingActivity
import androidx.wear.ongoing.Status
import androidx.wear.tiles.TileService
import java.net.Inet4Address
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.cancel
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

private const val CLOSE = "one.jiri.easyfile.CLOSE"
private const val CHANNEL = "access"

class AccessService : Service() {
    private val scope = CoroutineScope(Dispatchers.Main.immediate)
    private var shown: Long? = null
    private val until get() = Access.state.value.until ?: 0L

    override fun onBind(intent: Intent) = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == CLOSE) Access.close()
        return START_NOT_STICKY
    }

    override fun onCreate() {
        super.onCreate()
        val end = Access.state.value.until ?: return stopSelf()
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, getString(R.string.access_open), NotificationManager.IMPORTANCE_LOW)
        )
        show(end)
        val awake = getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "EasyFile:access")
        val multicast = applicationContext.getSystemService(WifiManager::class.java).createMulticastLock("EasyFile:access")
        scope.launch {
            awake.acquire()
            multicast.acquire()
            val error = runCatching {
                Access.ready(applicationContext)
                while (until > elapsedRealtime()) serve()
            }.exceptionOrNull()
            multicast.release()
            awake.release()
            Access.ended(error)
            updateTile()
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
        }
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    private suspend fun serve() = coroutineScope {
        val wifi = launch { followWifi() }
        try {
            withContext(backend.io) { backend.open() }
            while (true) {
                val end = until
                val left = end - elapsedRealtime()
                if (left <= 0 && !withContext(backend.io) { backend.traffic.moving }) break
                val timer = end.takeIf { left > 0 }
                if (timer != shown) show(timer)
                withTimeoutOrNull(if (left in 1..999) left else 1000) {
                    Access.state.first { it.until != end }
                }
            }
        } finally {
            withContext(NonCancellable + backend.io) {
                wifi.cancelAndJoin()
                backend.stop()
                backend.network(null)
            }
        }
    }

    private suspend fun followWifi() {
        val saved = getSharedPreferences("access", MODE_PRIVATE)
        var warned = false
        links().collectLatest { link ->
            withContext(backend.io) { backend.network(link) }
            if (link == null) {
                Access.wifi(Wifi.STARTING)
                delay(10_000)
                Access.wifi(Wifi.MISSING)
                if (!warned) {
                    warned = true
                    getSystemService(VibratorManager::class.java).defaultVibrator.vibrate(
                        VibrationEffect.createWaveform(longArrayOf(0, 80, 120, 80), -1)
                    )
                }
                return@collectLatest
            }
            val ip = link.linkAddresses.first { it.address is Inet4Address }
            val address = ip.address.hostAddress
            val gateway = link.routes.firstOrNull { it.isDefaultRoute && it.gateway is Inet4Address }?.gateway
            val here = "${gateway?.hostAddress}/${IpPrefix(ip.address, ip.prefixLength)}"
            val last = saved.getString("last", null)
            Access.wifi(if (last == null || last == here) Wifi.READY else Wifi.OTHER, address)
            while (!withContext(backend.io) { backend.traffic.reached }) delay(1000)
            saved.edit { putString("last", here) }
            Access.wifi(Wifi.READY, address)
        }
    }

    private fun links() = callbackFlow<LinkProperties?> {
        var current: Network? = null
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onLinkPropertiesChanged(network: Network, properties: LinkProperties) {
                if (properties.linkAddresses.none { it.address is Inet4Address }) return
                current = network
                trySend(properties)
            }

            override fun onLost(network: Network) {
                if (network == current) trySend(null)
            }
        }
        send(null)
        val connectivity = getSystemService(ConnectivityManager::class.java)
        connectivity.requestNetwork(
            NetworkRequest.Builder().addTransportType(NetworkCapabilities.TRANSPORT_WIFI).build(),
            callback,
        )
        awaitClose { connectivity.unregisterNetworkCallback(callback) }
    }

    private fun updateTile() = TileService.getUpdater(applicationContext).requestUpdate(AccessTile::class.java)

    private fun show(end: Long?) {
        shown = end
        val word = getString(if (end == null) R.string.closing else R.string.access_open)
        val stop = Intent(this, AccessService::class.java).setAction(CLOSE)
        val notification = NotificationCompat.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_transfer)
            .setContentTitle(getString(R.string.app_name))
            .setContentText(word)
            .setContentIntent(openApp())
            .addAction(0, getString(R.string.close), PendingIntent.getService(this, 0, stop, PendingIntent.FLAG_IMMUTABLE))
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setOngoing(true)
            .setSilent(true)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
        val status = Status.Builder()
        // First, because the system cuts off the end.
        if (end != null) status.addPart("time", Status.TimerPart(end))
        status.addPart("access", Status.TextPart(word))
        OngoingActivity.Builder(this, 1, notification).setStatus(status.build()).build().apply(this)
        startForeground(1, notification.build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        updateTile()
    }
}
