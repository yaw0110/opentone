package io.github.yaw0110.opentone

import android.Manifest
import android.annotation.SuppressLint
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.media.MediaScannerConnection
import android.os.Build
import android.os.Bundle
import android.os.Looper
import android.webkit.JavascriptInterface
import android.webkit.WebView
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.core.view.WindowCompat
import java.lang.ref.WeakReference
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

class MainActivity : TauriActivity() {
  private var webView = WeakReference<WebView>(null)

  /**
   * The system back, after Fastctx: the page closes what lies over it first (a sheet, the
   * navigation drawer, the full-screen player; `__otBack` in platform.ts); with nothing open the
   * WebView goes back a page, and on the first page the app steps aside, playback going on.
   */
  private val back = object : OnBackPressedCallback(true) {
    override fun handleOnBackPressed() {
      val view = webView.get()
      if (view == null) {
        moveTaskToBack(true)
        return
      }
      view.evaluateJavascript("typeof __otBack === 'function' && __otBack()") { closed ->
        if (closed == "true") return@evaluateJavascript
        if (view.canGoBack()) view.goBack() else moveTaskToBack(true)
      }
    }
  }

  override fun onCreate(savedInstanceState: Bundle?) {
    instance = this
    enableEdgeToEdge()
    super.onCreate(savedInstanceState)
    armBack()
  }

  @SuppressLint("JavascriptInterface", "AddJavascriptInterface")
  override fun onWebViewCreate(webView: WebView) {
    this.webView = WeakReference(webView)
    webView.addJavascriptInterface(WindowBridge(), "OpenToneWindow")
    armBack()
  }

  /**
   * Night mode changed (the manifest keeps the activity through uiMode changes). The WebView does not
   * always pass this on to `prefers-color-scheme` (dark back to light was missed on Android 16), so
   * the page is told directly; its 跟随系统 theme listens (platform.ts onSystemDarkChange).
   */
  override fun onConfigurationChanged(newConfig: Configuration) {
    super.onConfigurationChanged(newConfig)
    val dark = isNight(newConfig)
    webView.get()?.evaluateJavascript("typeof __otSystemDark === 'function' && __otSystemDark($dark)", null)
  }

  private fun isNight(config: Configuration) =
    (config.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES

  /** Tauri's app plugin adds its own back callback after onCreate; ours goes last so it is asked first. */
  private fun armBack() {
    back.remove()
    onBackPressedDispatcher.addCallback(this, back)
  }

  /**
   * `OpenToneWindow` in the page (platform.ts paintSystemBars / onSystemBack). JavaScript calls
   * arrive on a binder thread; everything here moves to the UI thread.
   */
  private inner class WindowBridge {
    /** The theme's ground colour (#rrggbb) and whether it is light, so the bars' icons stay legible. */
    @JavascriptInterface
    fun paint(light: Boolean, background: String) {
      runOnUiThread {
        val colour = try { Color.parseColor(background.trim()) } catch (_: IllegalArgumentException) { null }
        if (colour != null) {
          window.setBackgroundDrawable(ColorDrawable(colour))
          webView.get()?.setBackgroundColor(colour)
        }
        val bars = WindowCompat.getInsetsController(window, window.decorView)
        bars.isAppearanceLightStatusBars = light
        bars.isAppearanceLightNavigationBars = light
      }
    }

    /** Whether the system is in night mode now (read by the page as it starts). */
    @JavascriptInterface
    fun systemDark(): Boolean = isNight(resources.configuration)

    /**
     * What the clipboard holds, without reading it: "" when it is not text, else the time it was put
     * there. Reading shows the system's 「已从剪贴板粘贴」, so the page reads a text once, when this
     * changes, and not on every return to the app (platform.ts readClipboardText). The system's own
     * classification is no help in narrowing it further: it does not take opentone:// for a link.
     */
    @JavascriptInterface
    fun clipboardStamp(): String {
      if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return ""
      return try {
        val desc = (getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).primaryClipDescription
          ?: return ""
        if (!desc.hasMimeType(ClipDescription.MIMETYPE_TEXT_PLAIN) && !desc.hasMimeType(ClipDescription.MIMETYPE_TEXT_HTML)) return ""
        desc.timestamp.toString()
      } catch (_: Throwable) {
        ""
      }
    }

    /** The page has registered its back handler; put ours last again. */
    @JavascriptInterface
    fun armBack() {
      runOnUiThread { this@MainActivity.armBack() }
    }
  }

  override fun onDestroy() {
    if (instance === this) instance = null
    super.onDestroy()
  }

  override fun onRequestPermissionsResult(
    requestCode: Int,
    permissions: Array<out String>,
    grantResults: IntArray,
  ) {
    super.onRequestPermissionsResult(requestCode, permissions, grantResults)
    if (requestCode == LEGACY_WRITE) {
      waiter?.countDown()
    }
  }

  companion object {
    private const val LEGACY_WRITE = 44028

    @JvmStatic
    var instance: MainActivity? = null

    private var waiter: CountDownLatch? = null

    /** 2 granted or not required, 3 denied, 1 dialog posted from the UI thread (cannot wait). */
    @JvmStatic
    fun beginLegacyRequest(): Int {
      val act = instance ?: return 3
      if (Build.VERSION.SDK_INT > 28) return 2
      val perm = Manifest.permission.WRITE_EXTERNAL_STORAGE
      if (act.checkSelfPermission(perm) == PackageManager.PERMISSION_GRANTED) return 2
      if (Looper.myLooper() == Looper.getMainLooper()) {
        act.requestPermissions(arrayOf(perm), LEGACY_WRITE)
        return 1
      }
      val latch = CountDownLatch(1)
      waiter = latch
      act.runOnUiThread { act.requestPermissions(arrayOf(perm), LEGACY_WRITE) }
      latch.await(60, TimeUnit.SECONDS)
      waiter = null
      return if (act.checkSelfPermission(perm) == PackageManager.PERMISSION_GRANTED) 2 else 3
    }

    @JvmStatic
    fun scanMedia(path: String) {
      val ctx = instance?.applicationContext ?: return
      if (path.isEmpty()) return
      MediaScannerConnection.scanFile(ctx, arrayOf(path), null, null)
    }
  }
}
