package io.github.yaw0110.otmedia

import android.Manifest
import android.app.Activity
import android.graphics.Bitmap
import android.os.Build
import android.webkit.WebView
import app.tauri.PermissionState
import app.tauri.annotation.Command
import app.tauri.annotation.InvokeArg
import app.tauri.annotation.Permission
import app.tauri.annotation.PermissionCallback
import app.tauri.annotation.TauriPlugin
import app.tauri.plugin.Invoke
import app.tauri.plugin.JSObject
import app.tauri.plugin.Plugin
import java.util.concurrent.Executors

@InvokeArg
class UpdateArgs {
    var title: String = ""
    var artist: String = ""
    var album: String? = null
    var artworkUrl: String? = null
    var playing: Boolean = false
    var positionMs: Long = 0
    var durationMs: Long = 0
}

internal object MediaBridge {
    @Volatile
    var plugin: MediaPlugin? = null

    var snapshot: UpdateArgs? = null
    var artwork: Bitmap? = null
    var artworkUrl: String? = null
    var artToken: Int = 0

    /** True only after a transient focus loss paused an actually-playing stream. */
    var pausedByFocus: Boolean = false

    /** Headset-unplug pauses must not auto-resume when focus comes back. */
    var suppressResumeUntil: Long = 0

    val artPool = Executors.newSingleThreadExecutor { runnable ->
        Thread(runnable, "ot-art").apply { isDaemon = true }
    }

    fun emit(action: String, positionMs: Long?) {
        val target = plugin ?: return
        val payload = JSObject()
        payload.put("action", action)
        if (positionMs != null) payload.put("positionMs", positionMs)
        target.trigger("action", payload)
    }
}

@TauriPlugin(
    permissions = [
        Permission(strings = [Manifest.permission.POST_NOTIFICATIONS], alias = "postNotifications"),
    ],
)
class MediaPlugin(private val activity: Activity) : Plugin(activity) {
    private var askedNotifications = false

    override fun load(webView: WebView) {
        super.load(webView)
        MediaBridge.plugin = this
    }

    @Command
    fun update(invoke: Invoke) {
        val args = invoke.parseArgs(UpdateArgs::class.java)
        MediaBridge.snapshot = args
        try {
            MediaPlaybackService.sync(activity.applicationContext, args.playing)
        } catch (err: Exception) {
            android.util.Log.w("OtMedia", "service sync failed", err)
        }
        if (askNotifications(invoke)) return
        invoke.resolve()
    }

    @Command
    fun stop(invoke: Invoke) {
        MediaBridge.snapshot = null
        MediaBridge.pausedByFocus = false
        MediaBridge.artwork = null
        MediaBridge.artworkUrl = null
        try {
            MediaPlaybackService.requestStop(activity.applicationContext)
        } catch (err: Exception) {
            android.util.Log.w("OtMedia", "service stop failed", err)
        }
        invoke.resolve()
    }

    private fun askNotifications(invoke: Invoke): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU || askedNotifications) return false
        if (getPermissionState("postNotifications") == PermissionState.GRANTED) return false
        askedNotifications = true
        requestPermissionForAlias("postNotifications", invoke, "onPostNotifications")
        return true
    }

    @PermissionCallback
    private fun onPostNotifications(invoke: Invoke) {
        invoke.resolve()
    }
}
