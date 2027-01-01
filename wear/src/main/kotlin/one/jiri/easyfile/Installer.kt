package one.jiri.easyfile

import android.app.ActivityManager
import android.app.ActivityManager.RunningAppProcessInfo
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller.InstallConstraints
import android.content.pm.PackageInstaller.SessionParams
import androidx.core.app.NotificationCompat
import java.io.File

internal const val QUIET = "quiet"
private const val CHANNEL = "received_apps"
private const val OFFER = 2
private const val UPDATED = 3
private const val DAY = 86_400_000L

/** PackageInstaller's own commitSessionAfterInstallConstraintsAreMet forgets the update when our process ends. */
internal fun Context.waitUntilUnused(apk: Apk) {
    val constraints = InstallConstraints.Builder().setAppNotForegroundRequired().build()
    packageManager.packageInstaller.waitForInstallConstraints(listOf(apk.name), constraints, events(apk.offer.path, quiet = true), DAY)
}

internal fun Context.commit(apk: Apk, quiet: Boolean) {
    val installer = packageManager.packageInstaller
    val params = SessionParams(SessionParams.MODE_FULL_INSTALL)
    params.setAppPackageName(apk.name)
    params.setRequireUserAction(SessionParams.USER_ACTION_NOT_REQUIRED)
    installer.openSession(installer.createSession(params)).use { session ->
        try {
            val file = File(apk.offer.path)
            session.openWrite("base.apk", 0, file.length()).use { out ->
                file.inputStream().use { it.copyTo(out) }
                session.fsync(out)
            }
            session.commit(events(apk.offer.path, quiet))
        } catch (e: Exception) {
            session.abandon()
            throw e
        }
    }
}

private fun Context.events(path: String, quiet: Boolean) =
    PendingIntent.getBroadcast(
        this,
        if (quiet) 1 else 0,
        Intent(this, InstallEvents::class.java).setIdentifier(path).putExtra(Offers.PATH, path).putExtra(QUIET, quiet),
        PendingIntent.FLAG_MUTABLE,
    ).intentSender

class InstallEvents : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val pending = goAsync()
        Offers.event(context, intent).invokeOnCompletion { pending.finish() }
    }
}

/** Only news bring up a notification that the user has swiped away. */
internal fun Context.notifyOffers(offers: List<Offer>, isNews: (Offer) -> Boolean) {
    val manager = getSystemService(NotificationManager::class.java)
    val shown = manager.activeNotifications.filter { it.id == OFFER }.map { it.tag }
    for (path in shown - offers.map { it.path }.toSet()) manager.cancel(path, OFFER)
    for (offer in offers) {
        if (!isNews(offer) && offer.path !in shown) continue
        val text = listOfNotNull(offer.versions(resources), offer.note(resources)).joinToString(" · ")
        val note = notification(offer.app, text).setContentIntent(openOffer(offer)).setSilent(isOnScreen())
        if (offer.obstacle == null && !offer.installing) {
            val word = if (offer.installed == null) R.string.install else R.string.update
            note.addAction(0, getString(word), openOffer(offer, Offers.INSTALL))
        }
        manager.notify(offer.path, OFFER, note.build())
    }
}

/** The sign of a new notification would cover the button of the same offer. */
private fun isOnScreen(): Boolean {
    val process = RunningAppProcessInfo()
    ActivityManager.getMyMemoryState(process)
    return process.importance == RunningAppProcessInfo.IMPORTANCE_FOREGROUND
}

internal fun Context.notifyUpdated(name: String) {
    val info = packageManager.getPackageInfo(name, 0)
    val app = info.applicationInfo!!.loadLabel(packageManager).toString()
    val note = notification(app, getString(R.string.updated, info.version()))
        .setContentIntent(PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE))
        .setSilent(true)
        .setTimeoutAfter(600_000)
    getSystemService(NotificationManager::class.java).notify(name, UPDATED, note.build())
}

private fun Context.openOffer(offer: Offer, action: String? = null) =
    PendingIntent.getActivity(
        this,
        0,
        Intent(this, MainActivity::class.java).setAction(action).setIdentifier(offer.path).putExtra(Offers.PATH, offer.path),
        PendingIntent.FLAG_IMMUTABLE,
    )

private fun Context.notification(title: String, text: String): NotificationCompat.Builder {
    getSystemService(NotificationManager::class.java).createNotificationChannel(
        NotificationChannel(CHANNEL, getString(R.string.received_apps), NotificationManager.IMPORTANCE_DEFAULT)
    )
    return NotificationCompat.Builder(this, CHANNEL)
        .setSmallIcon(R.drawable.ic_transfer)
        .setContentTitle(title)
        .setContentText(text)
        .setStyle(NotificationCompat.BigTextStyle().bigText(text))
        .setOnlyAlertOnce(true)
}
