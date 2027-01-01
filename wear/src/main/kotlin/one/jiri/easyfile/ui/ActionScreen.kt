package one.jiri.easyfile.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.wear.compose.material3.EdgeButton
import androidx.wear.compose.material3.MaterialTheme
import androidx.wear.compose.material3.ScreenScaffold

/** The scaffold's own edge button appears only at the end of a list, the main action must be visible at once. */
@Composable
fun ActionScreen(
    action: String?,
    onAction: () -> Unit,
    enabled: Boolean = true,
    content: @Composable ColumnScope.() -> Unit,
) {
    ScreenScaffold {
        Column(
            Modifier.fillMaxSize().padding(top = clockHeight(), bottom = if (action == null) clockHeight() else 0.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(Modifier.weight(1f), Arrangement.Center, Alignment.CenterHorizontally, content)
            if (action != null) {
                EdgeButton(onAction, enabled = enabled) { FitText(action, MaterialTheme.typography.labelMedium) }
            }
        }
    }
}
