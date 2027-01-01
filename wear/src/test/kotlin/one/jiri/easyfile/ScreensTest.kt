package one.jiri.easyfile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.viewinterop.AndroidView
import androidx.wear.compose.material3.AppScaffold
import androidx.wear.compose.material3.TimeSource
import androidx.wear.compose.material3.TimeText
import com.github.takahirom.roborazzi.RoborazziOptions
import com.github.takahirom.roborazzi.captureRoboImage
import kotlin.math.hypot
import one.jiri.easyfile.ui.AmbientScreen
import one.jiri.easyfile.ui.ClosedScreen
import one.jiri.easyfile.ui.CodeScreen
import one.jiri.easyfile.ui.OfferScreen
import one.jiri.easyfile.ui.OpenScreen
import one.jiri.easyfile.ui.WatchTheme
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.ExternalResource
import org.junit.runner.RunWith
import org.robolectric.ParameterizedRobolectricTestRunner
import org.robolectric.ParameterizedRobolectricTestRunner.Parameters
import org.robolectric.RuntimeEnvironment

private const val CODE = "KD7F-M2QX-9RTA-5HJK"

@RunWith(ParameterizedRobolectricTestRunner::class)
class ScreensTest(private val language: String, private val size: Int, private val fontScale: Float) {
    @get:Rule(order = 0)
    val device =
        object : ExternalResource() {
            override fun before() {
                RuntimeEnvironment.setQualifiers("$language-w${size}dp-h${size}dp-round-watch-xhdpi")
                RuntimeEnvironment.setFontScale(fontScale)
            }
        }

    @get:Rule(order = 1)
    val compose = createComposeRule()

    @Test fun closed() = check("closed") { Closed(AccessState()) }

    @Test fun closedWithoutMachines() = check("closed_unpaired") { Closed(AccessState(paired = false)) }

    @Test
    fun closedAfterError() = check("closed_error") { Closed(AccessState(error = "listen tcp :13279: address in use")) }

    @Test fun dimmedClosed() = check("closed_ambient", ambient = true) { Closed(AccessState()) }

    @Test fun open() = check("open") { Open(Wifi.READY, "192.168.0.50") }

    @Test fun openOnAnotherNetwork() = check("open_other") { Open(Wifi.OTHER, "192.168.100.150", 4352) }

    @Test fun openBeforeWifi() = check("open_starting") { Open(Wifi.STARTING) }

    @Test fun openWithoutWifi() = check("open_missing") { Open(Wifi.MISSING) }

    @Test
    fun openWithTransfer() =
        check("open_transfer") { Open(Wifi.READY, "192.168.0.50", transfer = Transfer("EasyCalendar-1.12.apk", 7, 15)) }

    @Test
    fun closing() =
        check("open_closing") { Open(Wifi.READY, "192.168.0.50", 0, Transfer("EasyCalendar-1.12.apk", 13, 15)) }

    @Test
    fun dimmedOpen() =
        check("open_ambient", ambient = true) { AmbientScreen(if (language == "en") "10:45 PM" else "10:45") }

    @Test fun dimmedClosing() = check("open_ambient_closing", ambient = true) { AmbientScreen(null) }

    @Test
    fun code() = check("code") { CodeScreen(AccessState(0, Wifi.READY, "192.168.100.150"), Pairing(CODE)) }

    @Test fun codeBeforeWifi() = check("code_starting") { CodeScreen(AccessState(0), Pairing()) }

    @Test fun paired() = check("code_paired") { CodeScreen(AccessState(0), Pairing(CODE, "desktop-in-the-study")) }

    @Test fun newApp() = check("offer_new") { Offered(Offer("", "EasyDict", "1.4.0")) }

    @Test fun update() = check("offer_update") { Offered(Offer("", "EasyTimer", "1.12.10", "1.12.9")) }

    @Test fun installing() = check("offer_installing") { Offered(Offer("", "EasyDict", "1.4.0", installing = true)) }

    @Test
    fun failed() =
        check("offer_failed") { Offered(Offer("", "EasyDict", "1.4.0", failure = "INSTALL_FAILED_CONFLICTING_PROVIDER")) }

    @Test
    fun forbidden() =
        check("offer_permission") { Offered(Offer("", "Open Heat", "1.4.0", obstacle = Obstacle.PERMISSION)) }

    @Test
    fun otherSignature() =
        check("offer_signature") { Offered(Offer("", "EasyTimer", "1.13.0", "1.12.9", Obstacle.SIGNATURE)) }

    @Test
    fun older() = check("offer_older") { Offered(Offer("", "EasyTimer", "1.12.9", "1.13.0", Obstacle.OLDER)) }

    @Test
    fun forPhone() = check("offer_phone") { Offered(Offer("", "EasyTimer", "1.13.0", "1.13.0", Obstacle.PHONE)) }

    @Test
    fun unreadable() =
        check("offer_unreadable") { Offered(Offer("", "application-debug.apk", obstacle = Obstacle.UNREADABLE)) }

    @Test fun tileClosed() = checkTile("tile_closed", null)

    @Test fun tileOpen() = checkTile("tile_open", 572)

    @Test fun tileClosing() = checkTile("tile_closing", 0)

    @Composable private fun Closed(access: AccessState) = ClosedScreen(access, {}, {})

    @Composable
    private fun Open(wifi: Wifi, address: String? = null, seconds: Int = 572, transfer: Transfer? = null) =
        OpenScreen(AccessState(0, wifi, address), seconds, transfer, {}, {})

    @Composable private fun Offered(offer: Offer) = OfferScreen(offer, {}, {})

    private fun checkTile(name: String, seconds: Int?) {
        compose.setContent {
            AndroidView({ tileView(it, seconds, size, fontScale) }, Modifier.fillMaxSize().background(Color.Black))
        }
        if (language == "cs") snapshot(name)
    }

    private fun check(name: String, ambient: Boolean = false, screen: @Composable () -> Unit) {
        compose.setContent {
            WatchTheme(ambient) {
                AppScaffold(timeText = { TimeText(timeSource = FixedTime) }) { screen() }
            }
        }
        if (language == "cs") snapshot(name)
        assertNothingIsCut()
    }

    private fun snapshot(name: String) {
        val file = "${name}_$size${if (fontScale > 1) "_large" else ""}.png"
        compose.onRoot().captureRoboImage(
            // The watch shows this one when the user chooses a tile.
            if (file == "tile_closed_227.png") "src/main/res/drawable-nodpi/tile_preview.png" else "build/screenshots/$file",
            RoborazziOptions(recordOptions = RoborazziOptions.RecordOptions(applyDeviceCrop = true)),
        )
    }

    private fun assertNothingIsCut() {
        val radius = compose.onRoot().fetchSemanticsNode().size.width / 2f
        val texts =
            compose.onAllNodes(SemanticsMatcher.keyIsDefined(SemanticsActions.GetTextLayoutResult), useUnmergedTree = true)
                .fetchSemanticsNodes()
        assertTrue(texts.isNotEmpty())
        for (node in texts) {
            val layout = mutableListOf<TextLayoutResult>()
            node.config.getOrNull(SemanticsActions.GetTextLayoutResult)?.action?.invoke(layout)
            val text = layout.single()
            val label = "“${text.layoutInput.text}” in $language, $size dp, font $fontScale"
            assertFalse("$label does not fit", text.hasVisualOverflow)
            for (line in 0 until text.lineCount) {
                val bottom = node.positionInRoot.y + text.getLineBaseline(line)
                val top = bottom - 0.7f * (text.getLineBottom(line) - text.getLineTop(line))
                for (x in listOf(text.getLineLeft(line), text.getLineRight(line))) {
                    for (y in listOf(top, bottom)) {
                        val distance = hypot(node.positionInRoot.x + x - radius, y - radius)
                        assertTrue("$label leaves the round screen", distance <= radius)
                    }
                }
            }
        }
    }

    companion object {
        @JvmStatic
        @Parameters(name = "{0} {1} dp font {2}")
        fun devices() =
            listOf("en", "cs").flatMap { language ->
                listOf(192, 227).flatMap { size -> listOf(1f, 1.24f).map { arrayOf<Any>(language, size, it) } }
            }
    }
}

private object FixedTime : TimeSource {
    @Composable override fun currentTime() = "10:09"
}
