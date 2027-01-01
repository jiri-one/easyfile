package one.jiri.easyfile.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.wear.compose.material3.LinearProgressIndicator
import androidx.wear.compose.material3.MaterialTheme
import androidx.wear.compose.material3.ScreenScaffold
import one.jiri.easyfile.AccessState
import one.jiri.easyfile.R
import one.jiri.easyfile.Transfer
import one.jiri.easyfile.Wifi
import one.jiri.easyfile.clock

@Composable
fun OpenScreen(access: AccessState, seconds: Int, transfer: Transfer?, onAdd: () -> Unit, onClose: () -> Unit) {
    val closing = seconds == 0
    ActionScreen(if (closing) null else stringResource(R.string.close), onClose) {
        Column(
            Modifier.weight(1f, fill = false).fillMaxWidth(0.72f)
                .clickable(onClickLabel = stringResource(R.string.add_time), onClick = onAdd),
            Arrangement.Center,
            Alignment.CenterHorizontally,
        ) {
            if (closing) {
                FitText(stringResource(R.string.closing), MaterialTheme.typography.titleLarge, lines = 2)
            } else {
                FitText(
                    clock(seconds),
                    // Without the spacing, digits of this size touch when the watch has bold text turned on.
                    MaterialTheme.typography.numeralExtraLarge.copy(letterSpacing = 0.03.em),
                    Modifier.weight(1f, fill = false),
                )
            }
            if (transfer == null || closing) {
                FitText(stringResource(R.string.add_time), MaterialTheme.typography.labelMedium, color = Muted)
            }
        }
        if (transfer == null) Network(access) else Progress(transfer)
    }
}

@Composable
fun Network(access: AccessState) {
    val problem = when (access.wifi) {
        Wifi.STARTING -> R.string.wifi_starting
        Wifi.MISSING -> R.string.wifi_missing
        Wifi.OTHER -> R.string.wifi_other
        Wifi.READY -> null
    }
    if (problem != null) {
        FitText(stringResource(problem), MaterialTheme.typography.titleMedium, Modifier.fillMaxWidth(0.84f).padding(top = 4.dp))
    }
    if (access.address != null) {
        FitText(access.address, MaterialTheme.typography.titleMedium, Modifier.fillMaxWidth(0.84f).padding(top = 4.dp))
    }
}

@Composable
private fun Progress(transfer: Transfer) {
    val done = if (transfer.total > 0) transfer.done.toFloat() / transfer.total else 0f
    FitText(
        transfer.name,
        MaterialTheme.typography.bodyMedium,
        Modifier.fillMaxWidth(0.84f),
        overflow = TextOverflow.MiddleEllipsis,
    )
    LinearProgressIndicator({ done }, Modifier.fillMaxWidth(0.7f).padding(vertical = 4.dp))
}

@Composable
fun AmbientScreen(until: String?) {
    ScreenScaffold {
        Column(Modifier.fillMaxSize().padding(horizontal = 16.dp), Arrangement.Center, Alignment.CenterHorizontally) {
            OutlineText(
                stringResource(if (until == null) R.string.closing else R.string.access_open_until),
                MaterialTheme.typography.titleMedium,
            )
            if (until != null) OutlineText(until, MaterialTheme.typography.displayMedium)
        }
    }
}
