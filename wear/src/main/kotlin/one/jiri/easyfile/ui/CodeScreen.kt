package one.jiri.easyfile.ui

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.keepScreenOn
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.wear.compose.material3.MaterialTheme
import one.jiri.easyfile.AccessState
import one.jiri.easyfile.Pairing
import one.jiri.easyfile.R

@Composable
fun CodeScreen(access: AccessState, pairing: Pairing) {
    ActionScreen(null, {}) {
        when {
            pairing.machine != null -> {
                FitText(stringResource(R.string.paired), MaterialTheme.typography.titleMedium, color = Muted)
                FitText(pairing.machine, MaterialTheme.typography.displaySmall, Modifier.fillMaxWidth(0.9f))
            }
            pairing.code != null -> {
                FitText(access.address.orEmpty(), MaterialTheme.typography.titleLarge, Modifier.fillMaxWidth(0.8f))
                FitText(
                    pairing.code.split('-').chunked(2).joinToString("\n") { it.joinToString(" ") },
                    MaterialTheme.typography.numeralMedium.copy(letterSpacing = 0.04.em),
                    Modifier.fillMaxWidth(0.9f).padding(vertical = 6.dp).keepScreenOn(),
                    lines = 2,
                )
                FitText(stringResource(R.string.code_valid), MaterialTheme.typography.bodyMedium, color = Muted)
            }
            else -> {
                FitText(stringResource(R.string.pairing_code), MaterialTheme.typography.titleMedium, color = Muted)
                Network(access)
            }
        }
    }
}
