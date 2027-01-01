package one.jiri.easyfile

import android.content.Context
import android.content.Intent
import android.content.pm.FeatureInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import java.io.File
import java.io.IOException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import org.json.JSONArray

enum class Obstacle { PERMISSION, SIGNATURE, OLDER, PHONE, UNREADABLE }

data class Offer(
    val path: String,
    val app: String,
    val version: String = "",
    val installed: String? = null,
    val obstacle: Obstacle? = null,
    val installing: Boolean = false,
    val failure: String? = null,
)

object Offers {
    const val INSTALL = "one.jiri.easyfile.INSTALL"
    const val PATH = "path"

    private val mutable = MutableStateFlow(emptyList<Offer>())
    val list: StateFlow<List<Offer>> = mutable.asStateFlow()
    internal val io = Dispatchers.IO.limitedParallelism(1)
    private val worker = CoroutineScope(io)
    private val copying = mutableSetOf<String>()
    private val failures = mutableMapOf<String, String>()

    fun refresh(context: Context) = scan(context)
    fun install(context: Context, path: String) = scan(context, tap = path)
    fun forget(context: Context, path: String) = scan(context, forget = path)

    internal fun arrived(app: Context, paths: List<String>) {
        val apks = paths.filter { it.endsWith(".apk", ignoreCase = true) }
        if (apks.isNotEmpty()) scan(app, apks)
    }

    private fun scan(context: Context, arrived: List<String> = emptyList(), forget: String? = null, tap: String? = null) {
        val app = context.applicationContext
        worker.launch { app.refreshOffers(arrived, forget, tap) }
    }

    internal fun result(app: Context, intent: Intent) = worker.launch {
        val path = intent.getStringExtra(PATH) ?: return@launch
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        val automatic = intent.getBooleanExtra("automatic", false)
        val id = intent.getIntExtra("session", -1)
        if (automatic) {
            if (app.saved.getInt(path, -1) != id) return@launch
            app.saved.edit().remove(path).apply()
            if (status == PackageInstaller.STATUS_SUCCESS) {
                app.updated(intent.getStringExtra("app")!!, intent.getStringExtra("version")!!)
            } else {
                app.packageManager.packageInstaller.discard(id)
            }
        } else {
            copying.remove(path)
        }
        if (status > PackageInstaller.STATUS_SUCCESS) {
            failures[path] = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE) ?: app.getString(R.string.install_error)
        }
        app.refreshOffers()
    }

    private fun Context.refreshOffers(arrived: List<String> = emptyList(), forget: String? = null, tap: String? = null) {
        val raw = JSONArray(saved.getString("paths", "[]"))
        val previous = List(raw.length(), raw::getString)
        val newest = arrived.sortedByDescending { File(it).lastModified() }
        val apks = (newest + previous).distinct().filter { it != forget }.mapNotNull { readApk(File(it)) }
        val paths = apks.map { it.offer.path }
        if (paths != previous) saved.edit().putString("paths", JSONArray(paths).toString()).commit()
        failures.keys.retainAll(paths)
        failures.keys.removeAll(arrived.toSet())
        val sessions = packageManager.packageInstaller.mySessions.associate { it.sessionId to it.appPackageName }
        val offers = apks.mapNotNull { apk ->
            val offer = apk.offer
            val path = offer.path
            val automatic = apk.ours && path in arrived
            if (sessions[saved.getInt(path, -1)] == apk.name) return@mapNotNull null
            if ((automatic || path == tap) && offer.obstacle == null && path !in copying) {
                failures.remove(path)
                if (!automatic) {
                    copying.add(path)
                    val busy = offer.copy(installing = true)
                    mutable.value = if (list.value.isEmpty()) listOf(busy)
                        else list.value.map { if (it.path == path) busy else it }
                }
                try {
                    commit(apk, automatic)
                    if (automatic) return@mapNotNull null
                } catch (e: Exception) {
                    copying.remove(path)
                    failures[path] = e.message ?: getString(R.string.install_error)
                }
            }
            offer.copy(installing = path in copying, failure = failures[path])
        }
        notifyOffers(previous, offers)
        mutable.value = offers
    }
}

internal data class Apk(val offer: Offer, val name: String = "", val ours: Boolean = false)

internal val Context.saved get() = getSharedPreferences("apps", Context.MODE_PRIVATE)

private fun PackageInfo.needsWatch() = reqFeatures?.any {
    it.name == PackageManager.FEATURE_WATCH && it.flags and FeatureInfo.FLAG_REQUIRED != 0
} == true

private fun PackageInfo.signers() = signingInfo?.apkContentsSigners?.toSet().orEmpty()
private fun PackageInfo.version() = versionName ?: longVersionCode.toString()

private fun Context.readApk(file: File): Apk? {
    if (!file.isFile) return null
    val flags = PackageManager.GET_SIGNING_CERTIFICATES or PackageManager.GET_CONFIGURATIONS
    val next = packageManager.getPackageArchiveInfo(file.path, flags)
        ?: return Apk(Offer(file.path, file.name, obstacle = Obstacle.UNREADABLE))
    val old = try {
        packageManager.getPackageInfo(next.packageName, flags)
    } catch (_: PackageManager.NameNotFoundException) {
        null
    }
    if (old?.applicationInfo?.sourceDir?.let { file.matches(File(it)) } == true) return null
    val obstacle = when {
        old != null && old.needsWatch() && !next.needsWatch() -> Obstacle.PHONE
        old != null && (old.signers().isEmpty() || old.signers() != next.signers()) -> Obstacle.SIGNATURE
        old != null && next.longVersionCode < old.longVersionCode -> Obstacle.OLDER
        !packageManager.canRequestPackageInstalls() -> Obstacle.PERMISSION
        else -> null
    }
    val label = next.applicationInfo?.apply {
        sourceDir = file.path
        publicSourceDir = file.path
    }?.loadLabel(packageManager)?.toString() ?: next.packageName
    val ours = old != null && runCatching {
        packageManager.getInstallSourceInfo(next.packageName).installingPackageName == packageName
    }.getOrDefault(false)
    return Apk(Offer(file.path, label, next.version(), old?.version(), obstacle), next.packageName, ours)
}

private fun File.matches(installed: File): Boolean {
    if (length() != installed.length()) return false
    try {
        inputStream().use { a ->
            installed.inputStream().use { b ->
                do {
                    val part = a.readNBytes(65536)
                    if (!part.contentEquals(b.readNBytes(65536))) return false
                } while (part.isNotEmpty())
            }
        }
        return true
    } catch (_: IOException) {
        return false
    }
}
