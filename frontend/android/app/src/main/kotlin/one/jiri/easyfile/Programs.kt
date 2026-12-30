package one.jiri.easyfile

import android.content.ClipData
import android.content.ClipboardManager
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.MediaScannerConnection
import android.net.Uri
import android.os.PersistableBundle
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import java.io.File
import java.util.UUID

fun mime(path: String): String = MimeTypeMap.getSingleton()
    .getMimeTypeFromExtension(path.substringAfterLast('.', "").lowercase())
    ?: "application/octet-stream"

fun fileTypes(): Map<String, String> {
    val extensions = "txt log md html css js csv json xml yaml kt java c h cpp py go sh " +
        "png jpeg jpg gif bmp webp svg avif tiff heif heic pdf epub doc docx odt xls xlsx ods ppt pptx " +
        "mp3 ogg flac wav m4a aac mp4 mkv webm mov avi zip tar gz bz2 xz rar 7z apk"
    return extensions.split(' ').associateWith { mime("file.$it") }
}

class Programs(private val context: Context) {
    private val manager = context.packageManager
    private val defaults = context.getSharedPreferences("programs", Context.MODE_PRIVATE)
    private val clipboard = context.getSystemService(ClipboardManager::class.java)
    private var copyId: String? = null
    private val edited = mutableSetOf<String>()

    private fun uri(file: Map<String, String>): Uri {
        val fs = file.getValue("fs")
        val path = file.getValue("path")
        if (fs == "local") {
            return FileProvider.getUriForFile(context, "${context.packageName}.local", File(path))
        }
        return Uri.Builder().scheme("content").authority("${context.packageName}.remote")
            .appendPath(fs).appendPath(path).build()
    }

    fun list(type: String?): List<Map<String, String>> {
        val uri = Uri.parse("content://${context.packageName}.local/")
        val view = Intent(Intent.ACTION_VIEW).setDataAndType(uri, type ?: "*/*")
        val preferred = type?.let { defaults.getString(it, null) } ?:
            manager.resolveActivity(view, PackageManager.MATCH_DEFAULT_ONLY)?.activityInfo?.let {
                ComponentName(it.packageName, it.name).flattenToString()
            }
        return manager.queryIntentActivities(view, PackageManager.MATCH_DEFAULT_ONLY)
            .filter { it.activityInfo.exported && it.activityInfo.packageName != context.packageName }
            .map {
                val id = ComponentName(it.activityInfo.packageName, it.activityInfo.name).flattenToString()
                mapOf("id" to id, "name" to it.loadLabel(manager).toString())
            }.distinctBy { it["id"] }.sortedByDescending { it["id"] == preferred }
    }

    fun remember(type: String, id: String) {
        defaults.edit().putString(type, id).apply()
    }

    fun open(files: List<Map<String, String>>, program: String?, edit: Boolean) {
        for (file in files) {
            val type = mime(file.getValue("path"))
            val id = program ?: defaults.getString(type, null)
            val view = Intent(Intent.ACTION_VIEW).setDataAndType(uri(file), type)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            if (id != null) {
                view.component = ComponentName.unflattenFromString(id)
                if (edit && view.component != null && file["fs"] == "local") {
                    view.addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
                    edited += file.getValue("path")
                }
            }
            context.startActivity(view)
        }
    }

    /** Android does not notice what an editor saves through the provider of this app. */
    fun scan() {
        if (edited.isNotEmpty()) MediaScannerConnection.scanFile(context, edited.toTypedArray(), null, null)
    }

    fun copy(files: List<Map<String, String>>) {
        val items = files.map(::uri)
        if (items.isEmpty()) return
        val clip = ClipData.newRawUri("EasyFile", items.first())
        for (item in items.drop(1)) clip.addItem(ClipData.Item(item))
        val id = UUID.randomUUID().toString()
        clip.description.extras = PersistableBundle().apply { putString("one.jiri.easyfile.copy", id) }
        clipboard.setPrimaryClip(clip)
        copyId = id
    }

    fun paste(): Map<String, Any>? {
        val clip = clipboard.primaryClip ?: return null
        if (copyId != null && clip.description.extras?.getString("one.jiri.easyfile.copy") == copyId) {
            return mapOf("owned" to true)
        }
        copyId = null
        val paths = (0 until clip.itemCount).mapNotNull {
            clip.getItemAt(it).uri?.takeIf { uri -> uri.scheme == "file" }?.path
        }
        return if (paths.isEmpty()) null else mapOf("paths" to paths, "cut" to false)
    }
}
