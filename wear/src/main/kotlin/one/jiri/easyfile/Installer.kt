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
        0,
        Intent(this, InstallEvents::class.java).setAction(if (quiet) QUIET else null).setIdentifier(path),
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
        // An alert would cover the button of the same offer on the screen.
        val note = notification(offer.app, text, quiet = !isNews(offer) || isOnScreen()).setContentIntent(openApp(offer.path))
        if (offer.obstacle == null && !offer.installing) {
            note.addAction(0, getString(offer.action), openApp(offer.path, Offers.INSTALL))
        }
        manager.notify(offer.path, OFFER, note.build())
    }
}

private fun isOnScreen(): Boolean {
    val process = RunningAppProcessInfo()
    ActivityManager.getMyMemoryState(process)
    return process.importance == RunningAppProcessInfo.IMPORTANCE_FOREGROUND
}

internal fun Context.notifyUpdated(name: String) {
    val info = packageManager.getPackageInfo(name, 0)
    val app = info.applicationInfo!!.loadLabel(packageManager).toString()
    val note = notification(app, getString(R.string.updated, info.version()), quiet = true)
        .setContentIntent(openApp())
        .setTimeoutAfter(600_000)
    getSystemService(NotificationManager::class.java).notify(name, UPDATED, note.build())
}

private fun Context.notification(title: String, text: String, quiet: Boolean): NotificationCompat.Builder {
    // Wear OS 6 alerts even for a silent notification unless its channel is unimportant.
    val channel =
        if (quiet) NotificationChannel("quiet_apps", getString(R.string.quiet_apps), NotificationManager.IMPORTANCE_LOW)
        else NotificationChannel("received_apps", getString(R.string.received_apps), NotificationManager.IMPORTANCE_DEFAULT)
    getSystemService(NotificationManager::class.java).createNotificationChannel(channel)
    return NotificationCompat.Builder(this, channel.id)
        .setSmallIcon(R.drawable.ic_transfer)
        .setContentTitle(title)
        .setContentText(text)
        .setStyle(NotificationCompat.BigTextStyle().bigText(text))
}
