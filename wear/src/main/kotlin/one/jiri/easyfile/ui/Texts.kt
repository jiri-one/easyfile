package one.jiri.easyfile.ui

import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.TextAutoSize
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import androidx.wear.compose.material3.LocalContentColor
import androidx.wear.compose.material3.MaterialTheme
import androidx.wear.compose.material3.Text

/** Room for the curved clock at the top, which grows with the font. */
@Composable
fun clockHeight() = with(LocalDensity.current) { MaterialTheme.typography.arcMedium.lineHeight.toDp() } + 4.dp

/** The always-on display must stay mostly black, so its letters are only outlined. */
@Composable
fun OutlineText(text: String, style: TextStyle) {
    val stroke = with(LocalDensity.current) { Stroke(1.dp.toPx()) }
    Text(text, style = style.copy(drawStyle = stroke), textAlign = TextAlign.Center)
}

/** Shrinks down to 12 dp before it would be cut off by the round screen. */
@Composable
fun FitText(
    text: String,
    style: TextStyle,
    modifier: Modifier = Modifier,
    color: Color = LocalContentColor.current,
    lines: Int = 1,
    // An ellipsis keeps the font from shrinking to a lower height.
    overflow: TextOverflow = TextOverflow.Clip,
) {
    val smallest = with(LocalDensity.current) { 12.dp.toSp() }
    // A fixed line height would hide that a larger font no longer fits.
    val lineHeight = (style.lineHeight.value / style.fontSize.value).em
    BasicText(
        text,
        modifier,
        style = style.copy(color = color, lineHeight = lineHeight, textAlign = TextAlign.Center),
        maxLines = lines,
        overflow = overflow,
        autoSize = TextAutoSize.StepBased(minFontSize = smallest, maxFontSize = style.fontSize, stepSize = 1.sp),
    )
}
