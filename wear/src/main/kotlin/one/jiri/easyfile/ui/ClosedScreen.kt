package one.jiri.easyfile.ui

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.wear.compose.material3.ButtonDefaults
import androidx.wear.compose.material3.CompactButton
import androidx.wear.compose.material3.MaterialTheme
import one.jiri.easyfile.AccessState
import one.jiri.easyfile.R

@Composable
fun ClosedScreen(access: AccessState, onOpen: () -> Unit, onPair: () -> Unit) {
    val note = when {
        access.error != null -> stringResource(R.string.open_failed, access.error)
        !access.paired -> stringResource(R.string.nothing_paired)
        else -> null
    }
    ActionScreen(stringResource(if (access.paired) R.string.open else R.string.pair), onOpen) {
        FitText(
            stringResource(R.string.access_closed),
            MaterialTheme.typography.titleLarge,
            Modifier.fillMaxWidth(0.84f),
        )
        if (note != null) {
            FitText(note, MaterialTheme.typography.bodyMedium, Modifier.fillMaxWidth(0.84f), Muted, lines = 3)
        } else {
            CompactButton(
                onPair,
                Modifier.padding(top = 8.dp),
                colors = ButtonDefaults.outlinedButtonColors(),
                border = ButtonDefaults.outlinedButtonBorder(enabled = true),
            ) {
                FitText(stringResource(R.string.pairing_code), MaterialTheme.typography.labelMedium)
            }
        }
    }
}
