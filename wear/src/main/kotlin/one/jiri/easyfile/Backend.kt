package one.jiri.easyfile

import android.content.Context
import android.net.LinkProperties
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.Build
import android.os.Environment
import android.provider.Settings
import android.system.Os
import java.io.File
import java.io.IOException
import kotlin.concurrent.thread
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import org.json.JSONArray
import org.json.JSONObject

internal var backend: Host = Backend

internal data class Traffic(val reached: Boolean = false, val moving: Boolean = false, val file: Transfer? = null)

internal interface Host {
    val io: CoroutineDispatcher
    val traffic: Traffic
    fun ensure(app: Context)
    fun call(method: String, path: String): String
    fun network(link: LinkProperties?)
    fun open()
    fun stop(): Boolean
}

internal object Backend : Host {
    @JvmStatic private external fun start(options: ByteArray): ByteArray
    @JvmStatic private external fun storage(roots: ByteArray)
    @JvmStatic private external fun networks(interfaces: ByteArray)
    @JvmStatic private external fun listen(): ByteArray
    @JvmStatic private external fun traffic(): ByteArray
    @JvmStatic private external fun media(): ByteArray
    external override fun stop(): Boolean

    override val io = Dispatchers.IO.limitedParallelism(1)
    private var socket: LocalSocketAddress? = null

    override fun ensure(app: Context) {
        val root = if (Environment.isExternalStorageManager()) Environment.getExternalStorageDirectory()
            else checkNotNull(app.getExternalFilesDir(null))
        val roots = JSONArray().put(root.path)
        if (socket != null) return storage(roots.toString().encodeToByteArray())
        System.loadLibrary("easyfile")
        val name = Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME) ?: Build.MODEL
        val options = JSONObject().put("Name", name).put("Dir", app.filesDir.path).put("Storage", roots)
        val error = start(options.toString().encodeToByteArray()).decodeToString()
        check(error.isEmpty()) { error }
        // A copy that a crash interrupted would go on with the access closed.
        stop()
        socket = LocalSocketAddress(File(app.filesDir, "backend.sock").path, LocalSocketAddress.Namespace.FILESYSTEM)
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
            val addresses = link.linkAddresses.mapNotNull { it.address.hostAddress?.substringBefore('%') }
            list.put(JSONObject().put("Name", name).put("Index", Os.if_nametoindex(name))
                .put("Addresses", JSONArray(addresses)).put("Bound", true))
        }
        networks(list.toString().encodeToByteArray())
    }

    override fun open() {
        val error = listen().decodeToString()
        check(error.isEmpty()) { error }
    }

    override val traffic: Traffic
        get() {
            if (socket == null) return Traffic()
            val now = JSONObject(traffic().decodeToString())
            val name = now.getString("Name")
            val file = if (name.isEmpty()) null else Transfer(name, now.getLong("Done"), now.getLong("Total"))
            return Traffic(now.getBoolean("Reached"), now.getBoolean("Moving"), file)
        }

    override fun call(method: String, path: String): String {
        val reply = LocalSocket().use {
            it.connect(socket)
            // HTTP/1.0 ends the reply by closing the socket.
            it.outputStream.write("$method $path HTTP/1.0\r\n\r\n".encodeToByteArray())
            it.inputStream.readBytes().decodeToString()
        }
        val text = reply.substringAfter("\r\n\r\n")
        if (reply.substringAfter(' ').firstOrNull() != '2') {
            throw IOException(JSONObject(text).getJSONObject("error").getString("message"))
        }
        return text
    }
}
