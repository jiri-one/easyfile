package one.jiri.easyfile

import android.Manifest.permission.POST_NOTIFICATIONS
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.os.SystemClock.elapsedRealtime
import android.provider.Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES
import android.text.format.DateFormat
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.core.net.toUri
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.wear.compose.foundation.AmbientMode
import androidx.wear.compose.foundation.rememberAmbientModeManager
import androidx.wear.compose.material3.AppScaffold
import java.util.Date
import kotlinx.coroutines.delay
import one.jiri.easyfile.ui.AmbientScreen
import one.jiri.easyfile.ui.ClosedScreen
import one.jiri.easyfile.ui.CodeScreen
import one.jiri.easyfile.ui.OfferScreen
import one.jiri.easyfile.ui.OpenScreen
import one.jiri.easyfile.ui.WatchTheme

internal const val OPEN = "one.jiri.easyfile.Open"

class MainActivity : ComponentActivity() {
    private val notifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) {}

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Access.prepare(this)
        if (savedInstanceState == null) {
            handle(intent)
            // Refused, the access still opens, it only has no sign on the watch face.
            notifications.launch(POST_NOTIFICATIONS)
        }
        setContent {
            // Leaving the composition while the screen is dimmed would keep touches turned off for good.
            val ambient = rememberAmbientModeManager().currentAmbientMode is AmbientMode.Ambient
            WatchTheme(ambient) {
                AppScaffold { App(ambient) }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    override fun onResume() {
        super.onResume()
        Offers.refresh(this)
    }

    private fun handle(intent: Intent) {
        if (intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0) return
        if (intent.component?.className == OPEN) return Access.open(this)
        val path = intent.identifier
        Offers.show(this, path)
        if (intent.action == Offers.INSTALL && path != null) Offers.install(this, path)
    }
}

internal fun Context.openApp(path: String? = null, action: String? = null) =
    PendingIntent.getActivity(
        this,
        0,
        Intent(this, MainActivity::class.java).setAction(action).setIdentifier(path),
        PendingIntent.FLAG_IMMUTABLE,
    )

@Composable
fun App(ambient: Boolean) {
    val context = LocalContext.current
    val access by Access.state.collectAsStateWithLifecycle()
    val offers by Offers.list.collectAsStateWithLifecycle()
    val offer = offers.firstOrNull()
    val until = access.until
    var pairing by remember { mutableStateOf(false) }
    LaunchedEffect(until == null, access.paired) { pairing = until != null && (pairing || !access.paired) }
    when {
        offer != null -> {
            BackHandler { Offers.dismiss(context, offer) }
            OfferScreen(
                offer,
                onInstall = { Offers.install(context, offer.path) },
                onAllow = {
                    context.startActivity(Intent(ACTION_MANAGE_UNKNOWN_APP_SOURCES, "package:${context.packageName}".toUri()))
                },
            )
        }
        until == null ->
            ClosedScreen(
                access,
                onOpen = { Access.open(context) },
                onPair = {
                    Access.open(context)
                    pairing = Access.state.value.until != null
                },
            )
        pairing -> {
            BackHandler { if (access.paired) pairing = false else Access.close() }
            Code(access) { pairing = false }
        }
        else -> Countdown(access, until, ambient)
    }
}

@Composable
private fun Code(access: AccessState, onDone: () -> Unit) {
    val pairing by remember { Access.pairing() }.collectAsStateWithLifecycle(Pairing())
    CodeScreen(access, pairing)
    if (pairing.machine != null) {
        LaunchedEffect(Unit) {
            delay(3000)
            onDone()
        }
    }
}

@Composable
private fun Countdown(access: AccessState, until: Long, ambient: Boolean) {
    val context = LocalContext.current
    val seconds by produceState(secondsUntil(until), until) {
        while (true) {
            value = secondsUntil(until)
            delay((until - elapsedRealtime()).mod(1000L) + 1)
        }
    }
    val transfer by remember { Access.transfer() }.collectAsStateWithLifecycle(null)
    if (ambient) {
        AmbientScreen(if (seconds > 0) clockTime(until) else null)
    } else {
        OpenScreen(access, seconds, transfer, onAdd = { Access.open(context) }, onClose = Access::close)
    }
}

@Composable
private fun clockTime(elapsedMs: Long): String {
    val context = LocalContext.current
    return remember(elapsedMs) {
        DateFormat.getTimeFormat(context).format(Date(System.currentTimeMillis() + elapsedMs - elapsedRealtime()))
    }
}
