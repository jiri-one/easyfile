package one.jiri.easyfile

import android.content.Context
import android.os.Looper
import android.os.SystemClock.elapsedRealtime
import android.widget.FrameLayout
import androidx.wear.protolayout.DeviceParametersBuilders.DeviceParameters
import androidx.wear.protolayout.DeviceParametersBuilders.SCREEN_SHAPE_ROUND
import androidx.wear.protolayout.LayoutElementBuilders.Layout
import androidx.wear.protolayout.ProtoLayoutScope
import androidx.wear.protolayout.StateBuilders.State
import androidx.wear.protolayout.material3.materialScopeWithResources
import androidx.wear.tiles.renderer.TileRenderer
import org.robolectric.Shadows.shadowOf

fun device(size: Int, fontScale: Float): DeviceParameters =
    DeviceParameters.Builder()
        .setScreenWidthDp(size)
        .setScreenHeightDp(size)
        .setScreenDensity(2f)
        .setScreenShape(SCREEN_SHAPE_ROUND)
        .setFontScale(fontScale)
        .build()

fun tileView(context: Context, seconds: Int?, size: Int, fontScale: Float, onLoad: (State) -> Unit = {}): FrameLayout {
    val scope = ProtoLayoutScope()
    val layout =
        materialScopeWithResources(context, scope, device(size, fontScale), allowDynamicTheme = false, TileColors) {
            tileLayout(seconds?.let { elapsedRealtime() + it * 1000 })
        }
    return FrameLayout(context).also {
        TileRenderer(context, Runnable::run, onLoad)
            .inflateAsync(Layout.fromLayoutElement(layout), scope.collectResources(), it)
        shadowOf(Looper.getMainLooper()).idle()
    }
}
