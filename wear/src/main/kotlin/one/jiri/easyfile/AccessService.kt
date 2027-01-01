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
import android.os.Handler
import android.os.PowerManager
import android.os.SystemClock.elapsedRealtime
import android.os.VibrationEffect
import android.os.VibratorManager
import androidx.core.app.NotificationCompat
import androidx.wear.ongoing.OngoingActivity
import androidx.wear.ongoing.Status
import androidx.wear.tiles.TileService
import java.net.Inet4Address
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject

private const val CLOSE = "one.jiri.easyfile.CLOSE"
private const val CHANNEL = "access"

class AccessService : Service() {
    private val scope = CoroutineScope(Dispatchers.Main.immediate)
    private val connectivity by lazy { getSystemService(ConnectivityManager::class.java) }
    private val awake by lazy {
        getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "EasyFile:access")
    }
    private val multicast by lazy {
        applicationContext.getSystemService(WifiManager::class.java).createMulticastLock("EasyFile:access")
    }
    private val preferences by lazy { getSharedPreferences("access", MODE_PRIVATE) }
    private var last: String? = null
    private var here: String? = null
    private var waitingSince = elapsedRealtime()
    private var warned = false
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
        scope.launch {
            val error = runCatching {
                awake.acquire()
                multicast.acquire()
                Access.ready(applicationContext)
                do {
                    serve(end)
                } while (until > elapsedRealtime())
            }.exceptionOrNull()
            if (multicast.isHeld) multicast.release()
            if (awake.isHeld) awake.release()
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

    private suspend fun serve(first: Long) {
        var shown: Long? = first
        var requested = false
        try {
            if (until <= elapsedRealtime()) return
            withContext(backend.io) {
                last = preferences.getString("last", null)
                val settings = JSONObject(backend.call("GET", "/v1/settings"))
                backend.call("PUT", "/v1/settings", settings.put("listen", true))
            }
            val request = NetworkRequest.Builder().addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
                .removeCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET).build()
            connectivity.requestNetwork(request, wifi, Handler(mainLooper))
            requested = true
            while (true) {
                checkWifi()
                val end = until
                val left = end - elapsedRealtime()
                if (left <= 0 && !backend.moving) return
                val timer = end.takeIf { left > 0 }
                if (timer != shown) {
                    shown = timer
                    show(timer)
                }
                withTimeoutOrNull(if (left in 1..999) left else 1000) {
                    Access.state.first { it.until != end }
                }
            }
        } finally {
            withContext(NonCancellable + backend.io) {
                try {
                    while (!backend.stop()) delay(1000)
                    backend.network(null)
                } finally {
                    if (requested) connectivity.unregisterNetworkCallback(wifi)
                }
            }
        }
    }

    private val wifi = object : ConnectivityManager.NetworkCallback() {
        private var current: Network? = null

        override fun onLinkPropertiesChanged(network: Network, properties: LinkProperties) {
            val ip = properties.linkAddresses.firstOrNull { it.address is Inet4Address } ?: return
            current = network
            val gateway = properties.routes.firstOrNull { it.isDefaultRoute && it.gateway is Inet4Address }?.gateway
            scope.launch {
                withContext(backend.io) { backend.network(properties) }
                if (current != network || until == 0L) return@launch
                here = "${gateway?.hostAddress}/${IpPrefix(ip.address, ip.prefixLength)}"
                Access.wifi(if (last == null || last == here) Wifi.READY else Wifi.OTHER, ip.address.hostAddress)
            }
        }

        override fun onLost(network: Network) {
            if (network != current) return
            current = null
            here = null
            if (Access.state.value.address != null) {
                waitingSince = elapsedRealtime()
                Access.wifi(Wifi.STARTING)
            }
            scope.launch(backend.io) { backend.network(null) }
        }
    }

    private fun checkWifi() {
        if (here != null && backend.reached && here != last) {
            last = here
            preferences.edit().putString("last", last).apply()
            Access.wifi(Wifi.READY, Access.state.value.address)
        }
        if (here == null && elapsedRealtime() - waitingSince >= 10_000) {
            Access.wifi(Wifi.MISSING)
            if (!warned) {
                warned = true
                getSystemService(VibratorManager::class.java).defaultVibrator.vibrate(
                    VibrationEffect.createWaveform(longArrayOf(0, 80, 120, 80), -1)
                )
            }
        }
    }

    private fun updateTile() = TileService.getUpdater(applicationContext).requestUpdate(AccessTile::class.java)

    private fun show(end: Long?) {
        val word = getString(if (end == null) R.string.closing else R.string.access_open)
        val stop = Intent(this, AccessService::class.java).setAction(CLOSE)
        val notification = NotificationCompat.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_transfer)
            .setContentTitle(getString(R.string.app_name))
            .setContentText(word)
            .setContentIntent(PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE))
            .addAction(0, getString(R.string.close), PendingIntent.getService(this, 0, stop, PendingIntent.FLAG_IMMUTABLE))
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setOngoing(true)
            .setSilent(true)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
        val status = Status.Builder().addPart("access", Status.TextPart(word))
        if (end != null) status.addPart("time", Status.TimerPart(end))
        OngoingActivity.Builder(this, 1, notification).setStatus(status.build()).build().apply(this)
        startForeground(1, notification.build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        updateTile()
    }
}
