package one.jiri.easyfile

import android.content.Context
import android.net.LinkProperties
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.Build
import android.os.Environment
import android.provider.Settings
import androidx.annotation.Keep
import java.io.File
import java.io.IOException
import java.net.NetworkInterface
import kotlin.concurrent.thread
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import org.json.JSONArray
import org.json.JSONObject

internal var backend: Host = Backend

internal interface Host {
    val io: CoroutineDispatcher
    val moving: Boolean
    val reached: Boolean
    fun ensure(app: Context)
    fun call(method: String, path: String, body: JSONObject? = null): String
    fun network(link: LinkProperties?)
    fun current(): Transfer?
    fun stop(): Boolean
}

@Keep
internal object Backend : Host {
    @JvmStatic private external fun start(options: ByteArray): ByteArray
    @JvmStatic private external fun storage(roots: ByteArray)
    @JvmStatic private external fun networks(interfaces: ByteArray)
    @JvmStatic private external fun next(): ByteArray
    @JvmStatic private external fun transfer(): ByteArray
    @JvmStatic private external fun media(): ByteArray
    external override fun stop(): Boolean

    override val io = Dispatchers.IO.limitedParallelism(1)
    @Volatile override var moving = false
        private set
    @Volatile override var reached = false
        private set
    private var socket: LocalSocketAddress? = null

    override fun ensure(app: Context) {
        val root = if (Environment.isExternalStorageManager()) Environment.getExternalStorageDirectory()
            else checkNotNull(app.getExternalFilesDir(null))
        val roots = JSONArray().put(root.path)
        if (socket != null) return storage(roots.toString().encodeToByteArray())
        System.loadLibrary("easyfile")
        val name = Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME) ?: Build.MODEL
        val options = JSONObject().put("Name", name).put("Dir", app.filesDir.path)
            .put("Storage", roots).put("Closed", true)
        val error = start(options.toString().encodeToByteArray()).decodeToString()
        check(error.isEmpty()) { error }
        socket = LocalSocketAddress(File(app.filesDir, "backend.sock").path, LocalSocketAddress.Namespace.FILESYSTEM)
        thread(name = "EasyFile access", isDaemon = true) {
            while (true) {
                val progress = JSONObject(next().decodeToString())
                moving = progress.getBoolean("Moving")
                reached = progress.getBoolean("Reached")
            }
        }
        thread(name = "EasyFile apps", isDaemon = true) {
            while (true) {
                val paths = JSONArray(media().decodeToString())
                Offers.arrived(app, List(paths.length(), paths::getString))
            }
        }
    }

    override fun network(link: LinkProperties?) {
        val list = JSONArray()
        link?.interfaceName?.let { name ->
            val index = runCatching { NetworkInterface.getByName(name)?.index }.getOrNull() ?: 0
            val addresses = link.linkAddresses.mapNotNull { it.address.hostAddress?.substringBefore('%') }
            list.put(JSONObject().put("Name", name).put("Index", index)
                .put("Addresses", JSONArray(addresses)).put("Bound", true))
        }
        networks(list.toString().encodeToByteArray())
        reached = false
    }

    override fun current(): Transfer? {
        val file = JSONObject(transfer().decodeToString())
        val name = file.getString("Name").ifEmpty { return null }
        return Transfer(name, file.getLong("Done"), file.getLong("Total"))
    }

    override fun call(method: String, path: String, body: JSONObject?): String {
        val data = body?.toString().orEmpty().encodeToByteArray()
        val reply = LocalSocket().use {
            it.connect(socket)
            // HTTP/1.0 ends the reply by closing the socket.
            it.outputStream.write("$method $path HTTP/1.0\r\nContent-Length: ${data.size}\r\n\r\n".encodeToByteArray() + data)
            it.inputStream.readBytes().decodeToString()
        }
        val text = reply.substringAfter("\r\n\r\n")
        if (reply.substringAfter(' ').firstOrNull() != '2') {
            throw IOException(JSONObject(text).getJSONObject("error").getString("message"))
        }
        return text
    }
}
