package one.jiri.easyfile.ui

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.wear.compose.material3.MaterialTheme
import one.jiri.easyfile.Obstacle
import one.jiri.easyfile.Offer
import one.jiri.easyfile.R

@Composable
fun OfferScreen(offer: Offer, onInstall: () -> Unit, onAllow: () -> Unit) {
    val action = when {
        offer.obstacle == Obstacle.PERMISSION -> R.string.allow
        offer.obstacle != null -> null
        offer.installing -> R.string.installing
        offer.installed == null -> R.string.install
        else -> R.string.update
    }
    val resources = LocalResources.current
    ActionScreen(
        action?.let { stringResource(it) },
        if (offer.obstacle == null) onInstall else onAllow,
        enabled = !offer.installing,
    ) {
        FitText(offer.app, MaterialTheme.typography.displaySmall, Modifier.fillMaxWidth(0.84f), overflow = TextOverflow.Ellipsis)
        offer.versions(resources)?.let { FitText(it, MaterialTheme.typography.titleMedium, Modifier.fillMaxWidth(0.84f)) }
        FitText(
            offer.note(resources),
            MaterialTheme.typography.bodyMedium,
            Modifier.fillMaxWidth(0.84f).padding(top = 2.dp),
            Muted,
            lines = 4,
        )
    }
}
