package one.jiri.easyfile

import android.app.Notification
import android.app.NotificationManager
import android.content.Intent
import android.content.IntentSender
import android.content.pm.ApplicationInfo
import android.content.pm.FeatureInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageInstaller.InstallConstraints
import android.content.pm.PackageInstaller.Session
import android.content.pm.PackageManager
import android.content.pm.Signature
import android.content.pm.SigningInfo
import android.os.Looper
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.OutputStream
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.Implementation
import org.robolectric.annotation.Implements
import org.robolectric.shadow.api.Shadow
import org.robolectric.shadows.ShadowPackageInstaller

@Implements(PackageInstaller::class)
class WatchInstaller : ShadowPackageInstaller() {
    var constraints: InstallConstraints? = null
    var timeout = 0L

    @Implementation
    fun commitSessionAfterInstallConstraintsAreMet(id: Int, result: IntentSender, required: InstallConstraints, ms: Long) {
        constraints = required
        timeout = ms
        openSession(id).commit(result)
    }
}

@Implements(Session::class)
class WatchSession : ShadowPackageInstaller.ShadowSession() {
    val bytes = ByteArrayOutputStream()
    lateinit var receiver: IntentSender

    @Implementation
    override fun openWrite(name: String, offset: Long, length: Long): OutputStream = bytes

    @Implementation
    override fun commit(statusReceiver: IntentSender) {
        receiver = statusReceiver
    }
}

@RunWith(RobolectricTestRunner::class)
@Config(shadows = [WatchInstaller::class, WatchSession::class])
class OffersTest {
    private val app = RuntimeEnvironment.getApplication()
    private val main = shadowOf(Looper.getMainLooper())
    private val packages = shadowOf(app.packageManager)
    private val installer = app.packageManager.packageInstaller
    private val watch get() = shadowOf(installer) as WatchInstaller
    private val session get() = Shadow.extract<WatchSession>(installer.openSession(installer.mySessions.single().sessionId))
    private val manager = app.getSystemService(NotificationManager::class.java)
    private val notes get() = manager.activeNotifications.map { it.notification }
    private val offers get() = Offers.list.value
    private val file = File(app.filesDir, "timer.apk")
    private val installed = File(app.filesDir, "base.apk")
    private val name = "example.timer"

    @Before
    fun setUp() {
        packages.setCanRequestPackageInstalls(true)
        file.writeText("new")
        installed.writeText("old")
    }

    private fun finishWork() {
        main.idle()
        runBlocking(Offers.io) {}
        main.idle()
    }

    private fun info(version: Long, key: String = "12", watch: Boolean = true) = PackageInfo().apply {
        packageName = name
        longVersionCode = version
        versionName = "$version.0"
        applicationInfo = ApplicationInfo().also {
            it.packageName = name
            it.nonLocalizedLabel = "Timer"
            it.sourceDir = installed.path
        }
        signingInfo = SigningInfo().also { shadowOf(it).setSignatures(arrayOf(Signature(key))) }
        if (watch) reqFeatures = arrayOf(FeatureInfo().apply {
            name = PackageManager.FEATURE_WATCH
            flags = FeatureInfo.FLAG_REQUIRED
        })
    }

    private fun old(version: Long = 1, ours: Boolean = false) {
        packages.installPackage(info(version))
        if (ours) packages.setInstallSourceInfo(name, app.packageName, app.packageName)
    }

    private fun receive(apk: PackageInfo = info(2), path: File = file) {
        packages.setPackageArchiveInfo(path.path, apk)
        Offers.arrived(app, listOf(path.path))
        finishWork()
    }

    private fun refresh() {
        Offers.refresh(app)
        finishWork()
    }

    private fun install() {
        Offers.install(app, file.path)
        finishWork()
    }

    private fun status(value: Int, message: String? = null) {
        val update = Intent().putExtra(PackageInstaller.EXTRA_STATUS, value)
            .putExtra(PackageInstaller.EXTRA_STATUS_MESSAGE, message)
            .putExtra(Intent.EXTRA_INTENT, Intent("example.confirm"))
        session.receiver.sendIntent(app, 0, update, null, null)
        finishWork()
    }

    @Test
    fun obstaclesInPriorityOrderBlockBothButtonsAndAutomaticUpdates() {
        old(3, ours = true)
        packages.setCanRequestPackageInstalls(false)
        fun blocked(reason: Obstacle) {
            assertEquals(reason, offers.single().obstacle)
            assertTrue(notes.single().actions.isNullOrEmpty())
            install()
            assertTrue(installer.mySessions.isEmpty())
        }
        Offers.arrived(app, listOf(file.path))
        finishWork()
        blocked(Obstacle.UNREADABLE)
        receive(info(2, key = "34", watch = false))
        blocked(Obstacle.PHONE)
        receive(info(2, key = "34"))
        blocked(Obstacle.SIGNATURE)
        receive()
        blocked(Obstacle.OLDER)
        receive(info(4))
        blocked(Obstacle.PERMISSION)
        packages.setCanRequestPackageInstalls(true)
        refresh()
        assertNull(offers.single().obstacle)
        assertEquals(1, notes.single().actions.size)
    }

    @Test
    fun firstInstallKeepsTheOfferUntilTheSameBytesAreInstalled() {
        receive()
        assertEquals(Offer(file.path, "Timer", "2.0"), offers.single())
        val note = notes.single()
        assertEquals("Timer", note.extras.getString(Notification.EXTRA_TITLE))
        assertEquals(NotificationManager.IMPORTANCE_DEFAULT, manager.getNotificationChannel(note.channelId).importance)
        assertEquals(MainActivity::class.java.name, shadowOf(note.contentIntent).savedIntent.component!!.className)
        val tap = shadowOf(note.actions.single().actionIntent).savedIntent
        assertEquals(MainActivity::class.java.name, tap.component!!.className)
        assertEquals(Offers.INSTALL, tap.action)
        assertEquals(file.path, tap.getStringExtra(Offers.PATH))
        install()
        assertTrue(offers.single().installing)
        assertArrayEquals(file.readBytes(), session.bytes.toByteArray())
        assertNull(watch.constraints)
        status(PackageInstaller.STATUS_PENDING_USER_ACTION)
        assertEquals("example.confirm", shadowOf(app).nextStartedActivity.action)
        assertFalse(offers.single().installing)
        refresh()
        assertEquals(1, offers.size)
        old(2)
        status(PackageInstaller.STATUS_SUCCESS)
        assertEquals("2.0", offers.single().installed)
        file.copyTo(installed, overwrite = true)
        refresh()
        assertTrue(offers.isEmpty())
        assertTrue(notes.isEmpty())
    }

    @Test
    fun onlyOurOwnUpdatesCanInstallAutomatically() {
        old()
        receive()
        assertTrue(installer.mySessions.isEmpty())
        val text = notes.single().extras.getString(Notification.EXTRA_TEXT)!!
        assertTrue(text.contains(app.getString(R.string.versions, "1.0", "2.0")))
        assertTrue(text.contains(app.getString(R.string.same_signature)))
        install()
        assertNull(watch.constraints)
        status(PackageInstaller.STATUS_FAILURE, "No space")
        assertEquals("No space", offers.single().failure)
        assertFalse(offers.single().installing)
        assertEquals(1, notes.single().actions.size)
    }

    @Test
    fun silentUpdateWaitsForIdleAndStaysHiddenWhilePending() {
        old(ours = true)
        receive()
        assertTrue(offers.toString(), offers.isEmpty())
        assertTrue(notes.isEmpty())
        assertEquals(name, installer.mySessions.single().appPackageName)
        assertTrue(watch.constraints!!.isAppNotForegroundRequired)
        assertTrue(watch.constraints!!.isAppNotInteractingRequired)
        assertEquals(86_400_000L, watch.timeout)
        refresh()
        assertTrue(offers.isEmpty())
        file.copyTo(installed, overwrite = true)
        status(PackageInstaller.STATUS_SUCCESS)
        assertTrue(offers.isEmpty())
        assertEquals(app.getString(R.string.updated, "2.0"), notes.single().extras.getString(Notification.EXTRA_TEXT))
        assertEquals(600_000L, notes.single().timeoutAfter)
        assertEquals(Notification.GROUP_ALERT_SUMMARY, notes.single().groupAlertBehavior)
    }

    @Test
    fun silentUpdateNeedingConfirmationTurnsIntoAnOfferWithoutOpeningAnActivity() {
        old(ours = true)
        receive()
        status(PackageInstaller.STATUS_PENDING_USER_ACTION)
        assertNull(shadowOf(app).nextStartedActivity)
        assertTrue(installer.mySessions.isEmpty())
        assertFalse(offers.single().installing)
        assertNull(offers.single().obstacle)
        assertEquals(1, notes.single().actions.size)
        refresh()
        assertTrue(installer.mySessions.isEmpty())
        install()
        status(PackageInstaller.STATUS_PENDING_USER_ACTION)
        assertEquals("example.confirm", shadowOf(app).nextStartedActivity.action)
    }

    @Test
    fun aTimedOutUpdateCanBeInstalledByHand() {
        old(ours = true)
        receive()
        status(PackageInstaller.STATUS_FAILURE_TIMEOUT, "Timed out")
        assertEquals("Timed out", offers.single().failure)
        refresh()
        assertTrue(installer.mySessions.isEmpty())
        assertEquals(1, notes.single().actions.size)
    }

    @Test
    fun aVanishedSessionDoesNotHideTheUpdateForever() {
        old(ours = true)
        receive()
        installer.abandonSession(installer.mySessions.single().sessionId)
        refresh()
        assertEquals(file.path, offers.single().path)
        assertEquals(1, notes.size)
    }

    @Test
    fun newestFirstWithoutDuplicatesAndMissingOrForgottenFilesAreRemoved() {
        val second = File(app.filesDir, "second.APK").apply { writeText("another") }
        val other = File(app.filesDir, "unused").apply { writeText("ignored") }
        receive()
        receive(path = second)
        Offers.arrived(app, listOf(second.path, other.path, File(app.filesDir, "gone.apk").path))
        finishWork()
        assertEquals(listOf(second.path, file.path), offers.map { it.path })
        assertEquals(2, notes.size)
        assertEquals(setOf(second.path, file.path), notes.map {
            shadowOf(it.actions.single().actionIntent).savedIntent.getStringExtra(Offers.PATH)
        }.toSet())
        second.delete()
        refresh()
        assertEquals(file.path, offers.single().path)
        assertEquals(1, notes.size)
        Offers.forget(app, file.path)
        finishWork()
        refresh()
        assertTrue(file.exists())
        assertTrue(offers.isEmpty())
        assertTrue(notes.isEmpty())
        install()
        assertTrue(installer.mySessions.isEmpty())
    }

    @Test
    fun oneBatchShowsNewerFilesFirstEvenWhenTheLibraryListsThemLast() {
        val second = File(app.filesDir, "newer.apk").apply { writeText("another") }
        file.setLastModified(second.lastModified() - 10_000)
        packages.setPackageArchiveInfo(file.path, info(1))
        packages.setPackageArchiveInfo(second.path, info(2))
        Offers.arrived(app, listOf(file.path, second.path))
        finishWork()
        assertEquals(listOf(second.path, file.path), offers.map { it.path })
    }

    @Test
    fun savedPathsAreEnoughToRebuildAnEmptyList() {
        receive()
        val saved = app.saved.all
        Offers.forget(app, file.path)
        finishWork()
        assertTrue(offers.isEmpty())
        app.saved.edit().apply { saved.forEach { (key, value) -> putString(key, value as String) } }.commit()
        refresh()
        assertEquals(file.path, offers.single().path)
        assertEquals(1, notes.size)
    }
}
