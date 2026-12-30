package one.jiri.easyfile

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.net.wifi.WifiManager
import android.os.PowerManager
import android.widget.Toast
import kotlin.concurrent.thread

class FileService : Service() {
    companion object {
        private const val CHANNEL = "files"
        private const val STOP = "one.jiri.easyfile.STOP"
        private const val ID = 1
        private var service: FileService? = null
        private var starting = false
        private var latest: Progress? = null

        private fun saved(context: Context) = context.getSharedPreferences("service", MODE_PRIVATE)

        fun update(context: Context, state: Progress) {
            MainActivity.answer(state.listening)
            if (latest == state && service != null) return
            if (latest?.active != state.active) saved(context).edit().putBoolean("active", state.active).apply()
            latest = state
            service?.let { it.show(state); return }
            if (!state.active || starting) return
            try {
                // Android 11 refuses a restricted app in the background without an exception.
                starting = context.startForegroundService(Intent(context, FileService::class.java)) != null
            } catch (_: IllegalStateException) {
                // Android may defer a new foreground service until the app resumes.
            }
        }

        /** Goes on where a restarted phone or an updated app left off. */
        fun restore(context: Context) {
            if (saved(context).getBoolean("active", false)) {
                context.startForegroundService(Intent(context, FileService::class.java))
            }
        }

        fun resume(context: Context) {
            if (service != null) MainActivity.askNotifications()
            latest?.let { update(context, it) }
        }
    }

    private val cpu by lazy {
        getSystemService(PowerManager::class.java)
            .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "EasyFile:transfer")
    }
    private val wifi by lazy {
        applicationContext.getSystemService(WifiManager::class.java)
            ?.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "EasyFile:transfer")
    }

    override fun onBind(intent: Intent?) = null

    override fun onCreate() {
        super.onCreate()
        service = this
        starting = false
        val channel = NotificationChannel(CHANNEL, getString(R.string.channel), NotificationManager.IMPORTANCE_LOW)
        getSystemService(NotificationManager::class.java).createNotificationChannel(channel)
        startForeground(ID, notification(latest))
        MainActivity.askNotifications()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (service != this) {
            service = this
            starting = false
            startForeground(ID, notification(latest))
        }
        latest?.let { show(it) }
        if (latest == null || intent?.action == STOP) {
            thread(name = "EasyFile service") {
                val ok = runCatching {
                    Backend.ensure(applicationContext)
                    intent?.action != STOP || Backend.stop()
                }.getOrDefault(false)
                if (!ok) mainExecutor.execute {
                    Toast.makeText(this, R.string.service_error, Toast.LENGTH_LONG).show()
                    if (latest == null) stopSelf(startId)
                }
            }
        }
        return START_STICKY
    }

    private fun show(state: Progress) {
        if (!state.active) {
            locks(false)
            service = null
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            return
        }
        locks(state.moving)
        getSystemService(NotificationManager::class.java).notify(ID, notification(state))
    }

    override fun onDestroy() {
        if (service == this) service = null
        locks(false)
        super.onDestroy()
    }

    private fun locks(hold: Boolean) {
        if (hold) {
            if (!cpu.isHeld) cpu.acquire()
            wifi?.let { if (!it.isHeld) it.acquire() }
        } else {
            if (cpu.isHeld) cpu.release()
            wifi?.let { if (it.isHeld) it.release() }
        }
    }

    private fun notification(state: Progress?): Notification {
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val stop = PendingIntent.getService(this, 0, Intent(this, FileService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)
        val title = when {
            state == null -> "EasyFile"
            state.count == 0 -> getString(R.string.listening)
            state.count > 1 -> getString(R.string.jobs, state.count)
            else -> getString(when (state.kind) {
                "move" -> R.string.moving
                "trash" -> R.string.trash
                "delete" -> R.string.deleting
                "pack" -> R.string.packing
                "sync" -> R.string.syncing
                "unpack" -> R.string.unpacking
                else -> R.string.copying
            })
        }
        val note = Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.ic_transfer)
            .setContentTitle(title).setContentIntent(open).setOngoing(true).setOnlyAlertOnce(true)
            .addAction(Notification.Action.Builder(null, getString(R.string.stop), stop).build())
        if (state != null && state.count > 0) {
            val text = mutableListOf<String>()
            if (state.count == 1) {
                when (state.state) {
                    "scanning" -> text.add(getString(R.string.scanning))
                    "paused" -> text.add(getString(R.string.paused))
                    "waiting" -> text.add(getString(R.string.waiting))
                    "asking" -> text.add(getString(R.string.asking))
                }
            }
            state.percent?.let {
                note.setProgress(100, it, false)
                text.add("$it %")
            }
            if (state.listening) text.add(getString(R.string.listening))
            note.setContentText(text.joinToString(" · "))
        }
        return note.build()
    }
}
