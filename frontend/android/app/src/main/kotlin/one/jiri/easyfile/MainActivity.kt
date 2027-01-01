package one.jiri.easyfile

import android.Manifest
import android.app.ActivityManager
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Color
import android.net.Uri
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.provider.Settings
import android.view.KeyEvent
import android.view.View
import android.view.WindowInsets
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.util.concurrent.Executors

class MainActivity : FlutterActivity() {
    companion object {
        private var visible: MainActivity? = null

        fun askNotifications() {
            visible?.askNotifications()
        }

        /** Many phones drop the questions of paired machines that look for them unless an app wants them. */
        fun answer(listening: Boolean) {
            visible?.multicast?.run { if (listening) acquire() else release() }
        }
    }

    private val programs by lazy { Programs(this) }
    private val worker = Executors.newSingleThreadExecutor()
    private val multicast by lazy {
        applicationContext.getSystemService(WifiManager::class.java)?.createMulticastLock("EasyFile")
            ?.apply { setReferenceCounted(false) }
    }
    private lateinit var host: MethodChannel

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.setDecorFitsSystemWindows(false)
        paintBars(resources.configuration)
        val content = findViewById<View>(android.R.id.content)
        content.setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets.inset(bars.left, bars.top, bars.right, bars.bottom)
        }
        content.requestApplyInsets()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        paintBars(newConfig)
    }

    private fun paintBars(config: Configuration) = findViewById<View>(android.R.id.content)
        .setBackgroundColor(if (config.isNightModeActive) Color.BLACK else Color.WHITE)

    override fun onResume() {
        super.onResume()
        visible = this
        FileService.resume(applicationContext)
        programs.scan()
    }

    override fun onPause() {
        visible = null
        multicast?.release()
        super.onPause()
    }

    /** The page buttons of the BOOX Leaf2 send volume keys. */
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val page = when (event.keyCode) {
            KeyEvent.KEYCODE_VOLUME_UP -> KeyEvent.KEYCODE_PAGE_UP
            KeyEvent.KEYCODE_VOLUME_DOWN -> KeyEvent.KEYCODE_PAGE_DOWN
            else -> null
        }
        if (page == null || Build.MODEL != "Leaf2") return super.dispatchKeyEvent(event)
        return super.dispatchKeyEvent(event.run {
            KeyEvent(downTime, eventTime, action, page, repeatCount, metaState, deviceId, 0, flags, source)
        })
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        // Android focuses no view in a window opened by touch, so the first key would be lost.
        if (hasFocus && currentFocus == null) findViewById<View>(FLUTTER_VIEW_ID)?.requestFocus()
    }

    private fun askNotifications() {
        if (Build.VERSION.SDK_INT < 33 ||
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) return
        val state = getPreferences(MODE_PRIVATE)
        if (state.getBoolean("asked", false)) return
        state.edit().putBoolean("asked", true).apply()
        requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
    }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        host = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "easyfile/host")
        host.setMethodCallHandler { call, result ->
            fun perform(action: () -> Any?) {
                try {
                    result.success(action())
                } catch (e: Exception) {
                    result.error(call.method, e.message, null)
                }
            }
            fun files() = call.argument<List<Map<String, String>>>("files")!!
            when (call.method) {
                "configFolder" -> result.success(File(filesDir, "config").path)
                "types" -> result.success(fileTypes())
                "backgroundRestricted" -> perform {
                    getSystemService(ActivityManager::class.java).isBackgroundRestricted
                }
                "openAppSettings" -> perform {
                    startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:$packageName")))
                    null
                }
                "hasStorageAccess" -> result.success(Environment.isExternalStorageManager())
                "requestStorageAccess" -> perform {
                    startActivity(Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION, Uri.parse("package:$packageName")))
                    null
                }
                "startBackend" -> worker.execute { perform { Backend.ensure(applicationContext) } }
                "programs" -> worker.execute { perform { programs.list(call.arguments as String?) } }
                "setDefault" -> perform {
                    programs.remember(call.argument<String>("mime")!!, call.argument<String>("id")!!)
                    null
                }
                "open" -> perform {
                    programs.open(files(), call.argument("id"), call.argument<Boolean>("edit") == true)
                    null
                }
                "copy" -> perform { programs.copy(files()); null }
                "paste" -> perform { programs.paste() }
                "closeWindow" -> { result.success(null); finish() }
                else -> result.notImplemented()
            }
        }
    }

    override fun cleanUpFlutterEngine(flutterEngine: FlutterEngine) {
        host.setMethodCallHandler(null)
        worker.shutdown()
        super.cleanUpFlutterEngine(flutterEngine)
    }
}
