package one.jiri.easyfile

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.content.pm.PackageInstaller.InstallConstraints
import android.content.pm.PackageInstaller.SessionParams
import androidx.core.app.NotificationCompat
import java.io.File

internal fun Context.commit(apk: Apk, automatic: Boolean) {
    val installer = packageManager.packageInstaller
    val params = SessionParams(SessionParams.MODE_FULL_INSTALL).apply {
        setAppPackageName(apk.name)
        setRequireUserAction(SessionParams.USER_ACTION_NOT_REQUIRED)
    }
    val file = File(apk.offer.path)
    val id = installer.createSession(params)
    try {
        val result = Intent(this, InstallResult::class.java).putExtra(Offers.PATH, file.path)
            .putExtra("automatic", automatic).putExtra("session", id)
            .putExtra("app", apk.offer.app).putExtra("version", apk.offer.version)
        val receiver = PendingIntent.getBroadcast(this, id, result, PendingIntent.FLAG_MUTABLE).intentSender
        installer.openSession(id).use { session ->
            session.openWrite("base.apk", 0, file.length()).use { out ->
                file.inputStream().use { it.copyTo(out) }
                session.fsync(out)
            }
            if (!automatic) return session.commit(receiver)
        }
        val constraints = InstallConstraints.Builder().setAppNotForegroundRequired()
            .setAppNotInteractingRequired().build()
        saved.edit().putInt(file.path, id).commit()
        installer.commitSessionAfterInstallConstraintsAreMet(id, receiver, constraints, 86_400_000L)
    } catch (e: Exception) {
        if (automatic) saved.edit().remove(file.path).apply()
        installer.discard(id)
        throw e
    }
}

internal fun PackageInstaller.discard(id: Int) {
    try {
        abandonSession(id)
    } catch (_: SecurityException) {
        // Android may already have removed the session.
    }
}

class InstallResult : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.getIntExtra(PackageInstaller.EXTRA_STATUS, 0) == PackageInstaller.STATUS_PENDING_USER_ACTION &&
            !intent.getBooleanExtra("automatic", false)) {
            intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)?.let {
                context.startActivity(it.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
            }
        }
        val pending = goAsync()
        Offers.result(context.applicationContext, intent).invokeOnCompletion { pending.finish() }
    }
}

private const val CHANNEL = "received_apps"

private fun Context.notification(app: String) = NotificationCompat.Builder(this, CHANNEL)
    .setSmallIcon(R.drawable.ic_transfer)
    .setContentTitle(app)
    .setContentIntent(PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE))
    .setOnlyAlertOnce(true)

internal fun Context.updated(app: String, version: String) {
    val note = notification(app).setContentText(getString(R.string.updated, version)).setSilent(true)
        .setTimeoutAfter(600_000).build()
    getSystemService(NotificationManager::class.java).notify(app, 3, note)
}

internal fun Context.notifyOffers(previous: List<String>, offers: List<Offer>) {
    val manager = getSystemService(NotificationManager::class.java)
    manager.createNotificationChannel(
        NotificationChannel(CHANNEL, getString(R.string.received_apps), NotificationManager.IMPORTANCE_DEFAULT)
    )
    for (path in previous - offers.map { it.path }.toSet()) manager.cancel(path, 2)
    for (offer in offers) {
        val versions = offer.installed?.let { getString(R.string.versions, it, offer.version) } ?: offer.version
        val reason = when (offer.obstacle) {
            Obstacle.PHONE -> R.string.obstacle_phone
            Obstacle.OLDER -> R.string.obstacle_older
            Obstacle.SIGNATURE -> R.string.obstacle_signature
            Obstacle.PERMISSION -> R.string.obstacle_permission
            Obstacle.UNREADABLE -> R.string.obstacle_unreadable
            null -> if (offer.installed == null) R.string.new_app else R.string.same_signature
        }
        val detail = offer.failure?.let { getString(R.string.install_failed, it) } ?: getString(reason)
        val text = if (versions.isEmpty()) detail else "$versions · $detail"
        val note = notification(offer.app).setContentText(text).setStyle(NotificationCompat.BigTextStyle().bigText(text))
        if (offer.obstacle == null && !offer.installing) {
            val tap = Intent(this, MainActivity::class.java).setAction(Offers.INSTALL)
                .setIdentifier(offer.path).putExtra(Offers.PATH, offer.path)
            note.addAction(0, getString(R.string.install), PendingIntent.getActivity(this, 0, tap, PendingIntent.FLAG_IMMUTABLE))
        }
        manager.notify(offer.path, 2, note.build())
    }
}
