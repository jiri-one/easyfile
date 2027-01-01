package one.jiri.easyfile

import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageInstaller.InstallConstraintsResult
import android.content.res.Resources
import androidx.core.content.edit
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import org.json.JSONArray

enum class Obstacle(val text: Int) {
    PERMISSION(R.string.obstacle_permission),
    SIGNATURE(R.string.obstacle_signature),
    OLDER(R.string.obstacle_older),
    PHONE(R.string.obstacle_phone),
    UNREADABLE(R.string.obstacle_unreadable),
}

data class Offer(
    val path: String,
    val app: String,
    val version: String? = null,
    val installed: String? = null,
    val obstacle: Obstacle? = null,
    val installing: Boolean = false,
    val failure: String? = null,
) {
    val action get() = if (installed == null) R.string.install else R.string.update

    fun versions(resources: Resources) =
        if (installed == null) version else resources.getString(R.string.versions, installed, version)

    fun note(resources: Resources) =
        when {
            obstacle != null -> resources.getString(obstacle.text)
            failure != null -> resources.getString(R.string.install_failed, failure)
            installed == null -> resources.getString(R.string.new_app)
            else -> resources.getString(R.string.same_signature)
        }
}

object Offers {
    const val INSTALL = "one.jiri.easyfile.INSTALL"

    private class Attempt(val archive: PackageInfo?) {
        var news = false
        var waiting = false
        var installing = false
        var dismissed = false
        var failure: String? = null
    }

    private val mutable = MutableStateFlow(emptyList<Offer>())
    val list: StateFlow<List<Offer>> = mutable.asStateFlow()

    internal val io = Dispatchers.IO.limitedParallelism(1)
    private val scope = CoroutineScope(io)
    private val attempts = mutableMapOf<String, Attempt>()

    fun refresh(context: Context) {
        change(context) {}
    }

    fun show(context: Context, path: String?) {
        change(context) {
            attempts.values.forEach { it.dismissed = false }
            paths = paths.sortedByDescending { it == path }
        }
    }

    fun dismiss(context: Context, offer: Offer) {
        mutable.update { it - offer }
        change(context) {
            if (offer.obstacle == null || offer.obstacle == Obstacle.PERMISSION) attempt(offer.path).dismissed = true
            else paths -= offer.path
        }
    }

    fun install(context: Context, path: String) {
        change(context) { start(path, quiet = false) }
    }

    internal fun arrived(context: Context, files: List<String>) {
        // A new folder is reported without the files in it.
        val apks = files.flatMap { File(it).walk() }
            .filter { it.isFile && it.extension.equals("apk", ignoreCase = true) }.map { it.path }
        change(context) {
            attempts.keys.removeAll(apks)
            apks.forEach { attempt(it).news = true }
            refused -= apks
            paths = (apks + paths).distinct()
        }
    }

    internal fun event(context: Context, intent: Intent) = change(context) {
        val path = intent.identifier!!
        val unused = intent.getParcelableExtra(PackageInstaller.EXTRA_INSTALL_CONSTRAINTS_RESULT, InstallConstraintsResult::class.java)
        when (unused?.areAllConstraintsSatisfied()) {
            null -> ended(path, intent)
            true -> start(path, quiet = true)
            false -> refuse(path)
        }
    }

    /** Android reads the whole file to check its signature, so the result is kept. */
    private fun Context.attempt(path: String) =
        attempts.getOrPut(path) { Attempt(packageManager.getPackageArchiveInfo(path, APK_FLAGS)) }

    private fun change(context: Context, block: Context.() -> Unit): Job {
        val app = context.applicationContext
        return scope.launch {
            app.block()
            app.update()
        }
    }

    private fun Context.update() {
        val received = paths.mapNotNull { readApk(File(it), attempt(it).archive) }
        val apks = received.filterNot { old -> received.any { it.replaces(old) } }
        paths = apks.map { it.offer.path }
        attempts.keys.retainAll(paths)
        val offers = apks.filterNot { waits(it) }.map {
            val attempt = attempt(it.offer.path)
            it.offer.copy(installing = attempt.installing, failure = attempt.failure)
        }
        notifyOffers(offers) { attempt(it.path).news }
        attempts.values.forEach { it.news = false }
        mutable.value = offers.filterNot { attempt(it.path).dismissed }
    }

    /** An app that EasyFile installed is updated without asking, as soon as the update does not interrupt it. */
    private fun Context.waits(apk: Apk): Boolean {
        val path = apk.offer.path
        if (!apk.ours || apk.offer.obstacle != null || path in refused) return false
        val attempt = attempt(path)
        if (!attempt.waiting) {
            attempt.waiting = true
            waitUntilUnused(apk)
        }
        return true
    }

    private fun Context.start(path: String, quiet: Boolean) {
        // Android can answer twice, because a new process waits again.
        if (path !in paths || quiet && path in refused) return
        val attempt = attempt(path)
        val apk = readApk(File(path), attempt.archive)
        if (apk == null || apk.offer.obstacle != null || attempt.installing) return
        attempt.installing = true
        attempt.failure = null
        update()
        try {
            commit(apk, quiet)
        } catch (e: Exception) {
            attempt.installing = false
            attempt.failure = e.message
            if (quiet) refuse(path)
        }
    }

    private fun Context.ended(path: String, intent: Intent) {
        val attempt = attempt(path)
        val quiet = intent.action == QUIET
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        val message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE)
        attempt.installing = false
        attempt.failure = when (status) {
            PackageInstaller.STATUS_SUCCESS, PackageInstaller.STATUS_PENDING_USER_ACTION -> null
            PackageInstaller.STATUS_FAILURE_INCOMPATIBLE -> getString(R.string.incompatible)
            PackageInstaller.STATUS_FAILURE_STORAGE -> getString(R.string.no_space)
            PackageInstaller.STATUS_FAILURE_ABORTED if message?.contains("User rejected") == true -> null
            else -> message ?: "$status"
        }
        if (status == PackageInstaller.STATUS_SUCCESS) {
            if (quiet) notifyUpdated(intent.getStringExtra(PackageInstaller.EXTRA_PACKAGE_NAME)!!)
        } else if (quiet) {
            refuse(path)
        } else if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            val question = intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)!!
            startActivity(question.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        }
    }

    private fun Context.refuse(path: String) {
        refused += path
        attempt(path).news = true
    }
}

private val Context.saved get() = getSharedPreferences("apps", Context.MODE_PRIVATE)

private var Context.paths: List<String>
    get() = JSONArray(saved.getString("paths", "[]")).let { List(it.length(), it::getString) }
    set(value) = saved.edit {
        putString("paths", JSONArray(value).toString())
        putStringSet("refused", refused intersect value.toSet())
    }

private var Context.refused: Set<String>
    get() = saved.getStringSet("refused", emptySet())!!
    set(value) = saved.edit { putStringSet("refused", value) }
