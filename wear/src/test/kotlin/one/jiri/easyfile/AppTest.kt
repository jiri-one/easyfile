package one.jiri.easyfile

import android.content.ComponentName
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.os.Bundle
import android.os.Looper
import android.os.SystemClock.elapsedRealtime
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.wear.compose.material3.AppScaffold
import java.time.Duration
import one.jiri.easyfile.ui.WatchTheme
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(qualifiers = "w227dp-h227dp-round-watch-xhdpi")
class AppTest {
    private val app = RuntimeEnvironment.getApplication()
    private val watch = Watch().also { backend = it }

    @get:Rule
    val compose = createAndroidComposeRule<ComponentActivity>()

    @After
    fun stop() {
        Access.ended()
        backend = Backend
    }

    private fun show(paired: Boolean, wrap: (Context) -> Context = { it }) {
        if (paired) watch.paired = 1
        Access.prepare(app)
        shadowOf(Looper.getMainLooper()).idle()
        compose.setContent {
            CompositionLocalProvider(LocalContext provides wrap(LocalContext.current)) {
                WatchTheme {
                    AppScaffold { App(ambient = false) }
                }
            }
        }
    }

    private fun tap(text: String) = compose.onNodeWithText(text).performClick()

    private fun assertShown(text: String) = compose.onNodeWithText(text, substring = true).assertIsDisplayed()

    private fun pass(seconds: Long) {
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(seconds))
        compose.mainClock.advanceTimeBy(seconds * 1000)
    }

    @Test
    fun aTapOpensAnotherAddsTimeAndClosingWaitsForTheTransfer() {
        show(paired = true)
        tap("Open")
        tap("10:00")
        tap("20:00")
        assertShown("30:00")
        tap("Close")
        assertShown("Closing after the transfer")
        Access.ended()
        assertShown("Access closed")
    }

    @Test
    fun onlyTheTileOpensByItself() {
        fun opens(intent: Intent, saved: Bundle? = null): Boolean {
            Access.ended()
            Robolectric.buildActivity(MainActivity::class.java, intent).create(saved)
            return Access.state.value.until != null
        }
        val tile = Intent().setClassName(app, OPEN)
        assertTrue(opens(tile))
        // Created again by the system, then started again from the recent apps.
        assertFalse(opens(tile, Bundle()))
        assertFalse(opens(Intent(tile).addFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY)))
        val activity = Robolectric.buildActivity(MainActivity::class.java, Intent(app, MainActivity::class.java)).create()
        assertNull(Access.state.value.until)
        activity.newIntent(tile)
        assertNotNull(Access.state.value.until)
    }

    @Test
    fun otherAppsCannotOpenTheAccessOrReportInstallations() {
        val packages = app.packageManager
        assertFalse(packages.getActivityInfo(ComponentName(app, OPEN), 0).exported)
        assertFalse(packages.getServiceInfo(ComponentName(app, AccessService::class.java), 0).exported)
        assertFalse(packages.getReceiverInfo(ComponentName(app, InstallEvents::class.java), 0).exported)
    }

    @Test
    fun withoutAMachineOpeningLeadsToTheCodeAndThenToTheCountdown() {
        show(paired = false)
        tap("Pair")
        assertShown("Turning on Wi-Fi")
        watch.listening = true
        Access.wifi(Wifi.READY, "192.0.2.2")
        assertShown("KD7F M2QX")
        watch.paired = 1
        pass(1)
        assertShown("Desktop")
        pass(3)
        assertShown("+10 min")
    }

    @Test
    fun leavingTheCodeWithoutAMachineCloses() {
        show(paired = false)
        tap("Pair")
        assertShown("Pairing code")
        compose.runOnUiThread { compose.activity.onBackPressedDispatcher.onBackPressed() }
        assertTrue(Access.state.value.until!! <= elapsedRealtime())
    }

    @Test
    fun leavingTheCodeOfAPairedWatchKeepsTheAccessOpen() {
        show(paired = true)
        tap("Pairing code")
        assertShown("Turning on Wi-Fi")
        compose.runOnUiThread { compose.activity.onBackPressedDispatcher.onBackPressed() }
        assertShown("+10 min")
    }

    @Test
    fun theCodeGoesAwayWhenTheAccessCloses() {
        show(paired = true)
        tap("Pairing code")
        assertShown("Turning on Wi-Fi")
        Access.ended()
        assertShown("Access closed")
        tap("Open")
        assertShown("+10 min")
    }

    @Test
    fun afterAFailedStartTheCodeDoesNotComeUninvited() {
        show(paired = true) {
            object : ContextWrapper(it) {
                override fun startForegroundService(service: Intent) = error("not allowed")
            }
        }
        tap("Pairing code")
        assertShown("not allowed")
        Access.open(app)
        assertShown("+10 min")
    }

    @Test
    fun aFailureIsShownAndOpeningCanBeRepeated() {
        show(paired = true)
        tap("Open")
        Access.ended(IllegalStateException("port in use"))
        assertShown("port in use")
        tap("Open")
        assertEquals(null, Access.state.value.error)
        assertShown("10:00")
    }
}
