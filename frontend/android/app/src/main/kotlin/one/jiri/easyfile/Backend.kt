package one.jiri.easyfile

import android.content.Context
import android.media.MediaScannerConnection
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.os.storage.StorageManager
import android.os.storage.StorageVolume
import android.provider.Settings
import java.io.File
import java.net.NetworkInterface
import java.util.concurrent.CountDownLatch
import kotlin.concurrent.thread
import org.json.JSONArray
import org.json.JSONObject

data class Progress(val listening: Boolean, val moving: Boolean, val count: Int,
                    val kind: String, val state: String, val percent: Int?) {
    val active get() = listening || count > 0

    companion object {
        fun parse(bytes: ByteArray): Progress {
            val value = JSONObject(bytes.decodeToString())
            val total = value.getLong("Total")
            return Progress(
                value.getBoolean("Listening"), value.getBoolean("Moving"), value.getInt("Count"),
                value.getString("Kind"), value.getString("State"),
                if (total > 0) (100.0 * value.getLong("Done") / total).toInt().coerceIn(0, 100) else null,
            )
        }
    }
}

object Backend {
    init { System.loadLibrary("easyfile") }

    @JvmStatic private external fun start(options: ByteArray): ByteArray
    @JvmStatic private external fun networks(interfaces: ByteArray)
    @JvmStatic private external fun storage(roots: ByteArray)
    @JvmStatic private external fun next(): ByteArray
    @JvmStatic private external fun media(): ByteArray
    @JvmStatic external fun stop(): Boolean
    @JvmStatic external fun open(file: ByteArray): Long
    @JvmStatic external fun size(handle: Long): Long
    @JvmStatic external fun read(handle: Long, offset: Long, count: Int, buffer: ByteArray): Int
    @JvmStatic external fun release(handle: Long)

    private var socket: String? = null

    @Synchronized
    fun ensure(context: Context): String {
        socket?.let { return it }
        val app = context.applicationContext
        val volumes = app.getSystemService(StorageManager::class.java)
        // The host name of every phone is "localhost".
        val name = Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME) ?: Build.MODEL
        val options = JSONObject().put("Name", name).put("Dir", app.filesDir.path)
            .put("Storage", roots(volumes))
        val error = start(options.toString().encodeToByteArray()).decodeToString()
        check(error.isEmpty()) { error }
        val path = File(app.filesDir, "backend.sock").path
        socket = path
        val main = Handler(Looper.getMainLooper())
        thread(name = "EasyFile state", isDaemon = true) {
            while (true) {
                val state = Progress.parse(next())
                main.post { FileService.update(app, state) }
            }
        }
        thread(name = "EasyFile media", isDaemon = true) {
            while (true) {
                val paths = JSONArray(media().decodeToString())
                val scanned = CountDownLatch(paths.length())
                MediaScannerConnection.scanFile(app, Array(paths.length()) { paths.getString(it) }, null) { _, _ ->
                    scanned.countDown()
                }
                scanned.await()
            }
        }
        // Nobody can reach a phone over its mobile data.
        val reachable = NetworkRequest.Builder().clearCapabilities()
            .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
            .addTransportType(NetworkCapabilities.TRANSPORT_ETHERNET)
            .addTransportType(NetworkCapabilities.TRANSPORT_VPN).build()
        app.getSystemService(ConnectivityManager::class.java).registerNetworkCallback(reachable, Links())
        volumes.registerStorageVolumeCallback(app.mainExecutor, object : StorageManager.StorageVolumeCallback() {
            override fun onStateChanged(volume: StorageVolume) =
                storage(roots(volumes).toString().encodeToByteArray())
        })
        return path
    }

    private fun roots(manager: StorageManager): JSONArray {
        if (BuildConfig.STORAGE_ROOT.isNotEmpty()) return JSONArray().put(BuildConfig.STORAGE_ROOT)
        val mounted = listOf(Environment.MEDIA_MOUNTED, Environment.MEDIA_MOUNTED_READ_ONLY)
        val roots = linkedSetOf(Environment.getExternalStorageDirectory().path)
        manager.storageVolumes.filter { it.state in mounted }.mapNotNullTo(roots) { it.directory?.path }
        return JSONArray(roots)
    }

    private class Links : ConnectivityManager.NetworkCallback() {
        private val entries = mutableMapOf<Network, JSONObject>()

        private fun report() = networks(JSONArray(entries.values).toString().encodeToByteArray())

        override fun onLinkPropertiesChanged(network: Network, properties: LinkProperties) {
            val name = properties.interfaceName ?: return
            // The interface of a VPN can disappear in the meantime.
            val (index, tunnel) = runCatching {
                NetworkInterface.getByName(name)?.let { it.index to it.isPointToPoint }
            }.getOrNull() ?: (0 to false)
            val addresses = properties.linkAddresses.mapNotNull { it.address.hostAddress?.substringBefore('%') }
            entries[network] = JSONObject().put("Name", name).put("Index", index).put("Tunnel", tunnel)
                .put("Addresses", JSONArray(addresses))
            report()
        }

        override fun onLost(network: Network) {
            entries.remove(network)
            report()
        }
    }
}
