package one.jiri.easyfile

import android.content.ContentProvider
import android.content.ContentValues
import android.database.MatrixCursor
import android.net.Uri
import android.os.Handler
import android.os.HandlerThread
import android.os.ParcelFileDescriptor
import android.os.ProxyFileDescriptorCallback
import android.os.storage.StorageManager
import android.provider.OpenableColumns
import android.system.ErrnoException
import android.system.OsConstants
import java.io.FileNotFoundException
import org.json.JSONObject

class RemoteProvider : ContentProvider() {
    override fun onCreate() = true

    private fun open(uri: Uri): Long {
        val parts = uri.pathSegments
        if (parts.size != 2) throw FileNotFoundException()
        Backend.ensure(requireContext())
        val file = JSONObject().put("fs", parts[0]).put("path", parts[1])
        val handle = Backend.open(file.toString().encodeToByteArray())
        if (handle == 0L) throw FileNotFoundException()
        return handle
    }

    override fun getType(uri: Uri) = mime(uri.lastPathSegment.orEmpty())

    override fun query(uri: Uri, projection: Array<out String>?, selection: String?,
                       selectionArgs: Array<out String>?, sortOrder: String?): MatrixCursor {
        val columns = projection ?: arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
        val cursor = MatrixCursor(columns, 1)
        val row = cursor.newRow()
        for (column in columns) {
            row.add(when (column) {
                OpenableColumns.DISPLAY_NAME -> uri.lastPathSegment?.substringAfterLast('/')
                OpenableColumns.SIZE -> {
                    val handle = open(uri)
                    try { Backend.size(handle) } finally { Backend.release(handle) }
                }
                else -> null
            })
        }
        return cursor
    }

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        if (mode != "r") throw FileNotFoundException("Read only")
        val handle = open(uri)
        val thread = HandlerThread("EasyFile reader").apply { start() }
        val callback = object : ProxyFileDescriptorCallback() {
            override fun onGetSize() = Backend.size(handle)

            override fun onRead(offset: Long, size: Int, data: ByteArray): Int {
                val n = Backend.read(handle, offset, size, data)
                if (n < 0) throw ErrnoException("read", OsConstants.EIO)
                return n
            }

            override fun onRelease() {
                Backend.release(handle)
                thread.quitSafely()
            }
        }
        try {
            return requireContext().getSystemService(StorageManager::class.java)
                .openProxyFileDescriptor(ParcelFileDescriptor.MODE_READ_ONLY, callback, Handler(thread.looper))
        } catch (e: Exception) {
            callback.onRelease()
            throw e
        }
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri = throw UnsupportedOperationException()
    override fun update(uri: Uri, values: ContentValues?, selection: String?,
                        selectionArgs: Array<out String>?): Int = throw UnsupportedOperationException()
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int =
        throw UnsupportedOperationException()
}
