package one.jiri.easyfile

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.ui.res.stringResource
import androidx.wear.compose.material3.AppScaffold
import one.jiri.easyfile.ui.ActionScreen
import one.jiri.easyfile.ui.WatchTheme

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            WatchTheme {
                AppScaffold { ActionScreen(stringResource(R.string.open), { Access.open(this@MainActivity) }) {} }
            }
        }
    }
}
