package one.jiri.easyfile

import android.app.PendingIntent
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.wear.protolayout.ActionBuilders.launchAction
import androidx.wear.protolayout.LayoutElementBuilders.LayoutElement
import androidx.wear.protolayout.ModifiersBuilders.Clickable
import androidx.wear.protolayout.ProtoLayoutScope
import androidx.wear.protolayout.TimelineBuilders.Timeline
import androidx.wear.protolayout.expression.DynamicBuilders.DynamicInstant
import androidx.wear.protolayout.expression.DynamicBuilders.DynamicInt32.IntFormatter
import androidx.wear.protolayout.expression.DynamicBuilders.DynamicString
import androidx.wear.protolayout.material3.ColorScheme
import androidx.wear.protolayout.material3.MaterialScope
import androidx.wear.protolayout.material3.Typography
import androidx.wear.protolayout.material3.primaryLayout
import androidx.wear.protolayout.material3.text
import androidx.wear.protolayout.material3.textEdgeButton
import androidx.wear.protolayout.modifiers.clickable
import androidx.wear.protolayout.modifiers.loadAction
import androidx.wear.protolayout.types.argb
import androidx.wear.protolayout.types.asLayoutConstraint
import androidx.wear.protolayout.types.asLayoutString
import androidx.wear.protolayout.types.layoutString
import androidx.wear.tiles.Material3TileService
import androidx.wear.tiles.RequestBuilders.TileRequest
import androidx.wear.tiles.TileBuilders.Tile
import androidx.wear.tiles.tile
import java.time.Instant
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull
import one.jiri.easyfile.ui.Outline

private const val CLOSE = "close"
private val White = Color.White.toArgb().argb

val TileColors =
    ColorScheme(
        primary = White,
        onPrimary = Color.Black.toArgb().argb,
        onSurface = White,
        outline = Outline.toArgb().argb,
    )

class AccessTile : Material3TileService(allowDynamicTheme = false, defaultColorScheme = TileColors) {
    override suspend fun MaterialScope.tileResponse(requestParams: TileRequest): Tile {
        if (requestParams.currentState.lastClickableId == CLOSE) {
            Access.close()
            withTimeoutOrNull(1000) { Access.state.first { it.until == null } }
        }
        val layout = tileLayout(Access.state.value.until, requestParams.scope.open(context))
        // Without a version the library sends nothing to Wear OS 6.
        return tile(Timeline.fromLayoutElement(layout), resourcesVersion = "1")
    }
}

/** Only this app can start the component, so nobody else opens the access. */
fun ProtoLayoutScope.open(context: Context): Clickable {
    val intent = Intent().setClassName(context, "${context.packageName}.Open")
    return clickable(
        PendingIntent.getActivity(context, 0, intent, PendingIntent.FLAG_IMMUTABLE),
        id = "open",
        fallbackAction = launchAction(ComponentName(context, MainActivity::class.java)),
    )
}

fun MaterialScope.tileLayout(until: Long?, open: Clickable): LayoutElement {
    val seconds = until?.let { secondsUntil(it) }
    return primaryLayout(
        titleSlot = { text(context.getString(R.string.app_name).layoutString, color = colorScheme.onSurface) },
        mainSlot = {
            when (seconds) {
                null -> line(R.string.access_closed)
                0 -> line(R.string.closing)
                else -> countdown(seconds)
            }
        },
        bottomSlot =
            when (seconds) {
                null -> ({ textEdgeButton(open) { text(context.getString(R.string.open).layoutString) } })
                0 -> null
                else -> ({ textEdgeButton(clickable(loadAction(), CLOSE)) { text(context.getString(R.string.close).layoutString) } })
            },
    )
}

private fun MaterialScope.line(id: Int) =
    text(context.getString(id).layoutString, typography = Typography.TITLE_LARGE, color = colorScheme.onSurface, maxLines = 2)

private fun MaterialScope.countdown(seconds: Int): LayoutElement {
    val left = DynamicInstant.platformTimeWithSecondsPrecision()
        .durationUntil(DynamicInstant.withSecondsPrecision(Instant.now().plusSeconds(seconds.toLong())))
    val twoDigits = IntFormatter.Builder().setMinIntegerDigits(2).build()
    val text = left.toIntMinutes().format().concat(DynamicString.constant(":")).concat(left.secondsPart.format(twoDigits))
    return text(
        text.asLayoutString(clock(seconds), "00:00".asLayoutConstraint()),
        typography = Typography.NUMERAL_LARGE,
        color = colorScheme.onSurface,
    )
}
