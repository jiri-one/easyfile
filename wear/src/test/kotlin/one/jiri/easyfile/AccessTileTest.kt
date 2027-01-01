package one.jiri.easyfile

import android.app.PendingIntent
import android.content.Intent
import android.os.Looper
import androidx.core.view.descendants
import androidx.wear.protolayout.StateBuilders.State
import androidx.wear.protolayout.TimelineBuilders.TimelineEntry
import androidx.wear.tiles.RequestBuilders.TileRequest
import androidx.wear.tiles.TileBuilders.Tile
import androidx.wear.tiles.TileService
import java.time.Duration
import java.util.concurrent.Future
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf

@RunWith(RobolectricTestRunner::class)
class AccessTileTest {
    private val app = RuntimeEnvironment.getApplication()
    private val service = Robolectric.buildService(AccessTile::class.java).create().get()

    @After
    fun tearDown() = Access.ended()

    private fun tile(state: State = State.Builder().build()): List<TimelineEntry> {
        val request = TileRequest.Builder().setDeviceConfiguration(device(227, 1f)).setCurrentState(state).build()
        val ask = TileService::class.java.getDeclaredMethod("onTileRequest", TileRequest::class.java).apply { isAccessible = true }
        val answer = ask.invoke(service, request) as Future<*>
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofSeconds(1))
        return (answer.get() as Tile).tileTimeline!!.timelineEntries
    }

    private fun TimelineEntry.says(text: Int) = app.getString(text) in layout.toString()

    @Test
    fun theClosedTileOpensThroughTheComponentOfThisApp() {
        val closed = tile().single()
        assertNull(closed.validity)
        assertTrue(closed.says(R.string.access_closed))
        val open = Intent().setClassName(app, OPEN)
        assertNotNull(PendingIntent.getActivity(app, 0, open, PendingIntent.FLAG_NO_CREATE or PendingIntent.FLAG_IMMUTABLE))
    }

    @Test
    fun theOpenTileClosesOnTimeWithoutAnUpdate() {
        Access.open(app)
        val end = System.currentTimeMillis() + 600_000
        val (open, closed) = tile()
        assertEquals(end.toDouble(), open.validity!!.endMillis.toDouble(), 5000.0)
        assertTrue(open.says(R.string.close))
        assertNull(closed.validity)
        assertTrue(closed.says(R.string.access_closed))
    }

    @Test
    fun closeOnTheTileClosesTheAccess() {
        Access.open(app)
        var pressed: State? = null
        tileView(app, 600, 227, 1f) { pressed = it }.descendants.single { it.hasOnClickListeners() }.performClick()
        assertTrue(tile(pressed!!).single().says(R.string.closing))
    }
}
