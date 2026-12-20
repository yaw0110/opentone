package io.github.yaw0110.otmedia

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.SystemClock
import android.support.v4.media.MediaMetadataCompat
import android.support.v4.media.session.MediaSessionCompat
import android.support.v4.media.session.PlaybackStateCompat
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import java.net.HttpURLConnection
import java.net.URL

class MediaPlaybackService : Service() {
    private lateinit var session: MediaSessionCompat
    private lateinit var audio: AudioManager
    private val main = Handler(Looper.getMainLooper())
    private var focusRequest: AudioFocusRequest? = null
    private var hasFocus = false
    /** WebView's audio element also requests GAIN. After we take it, the page resumes and we hand focus back. */
    private var yielded = false
    private var handoffUntil = 0L
    private var noisyOn = false
    private var inForeground = false
    private var released = false

    /**
     * Leaves the foreground once a pause has lasted [PAUSE_KEEP_FOREGROUND_MS]. Until then the
     * service stays a foreground service while paused (D-59): Android 17 mutes background audio of
     * an app whose media service was (re)started from the background, so a track change, a short
     * pause or a transient focus loss must not drop the foreground and start it again. A pause
     * from a transient focus loss (a call) waits for the focus to come back however long it takes.
     */
    private val leaveForeground = object : Runnable {
        override fun run() {
            if (!running || released || MediaBridge.snapshot?.playing == true) return
            if (MediaBridge.pausedByFocus) {
                main.postDelayed(this, PAUSE_KEEP_FOREGROUND_MS)
                return
            }
            publish(false)
        }
    }

    private val focusListener = AudioManager.OnAudioFocusChangeListener { change ->
        main.post { onFocus(change) }
    }

    private val noisy = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            if (intent?.action != AudioManager.ACTION_AUDIO_BECOMING_NOISY) return
            MediaBridge.suppressResumeUntil = SystemClock.uptimeMillis() + 1_500
            MediaBridge.pausedByFocus = false
            userPause()
        }
    }

    private val callback = object : MediaSessionCompat.Callback() {
        override fun onPlay() = userPlay()
        override fun onPause() = userPause()
        override fun onSkipToNext() = userSkip("next")
        override fun onSkipToPrevious() = userSkip("previous")
        override fun onSeekTo(pos: Long) {
            MediaBridge.emit("seek", pos)
        }
    }

    override fun onCreate() {
        super.onCreate()
        running = true
        audio = getSystemService(Context.AUDIO_SERVICE) as AudioManager
        createChannel()
        session = MediaSessionCompat(this, "OpenTone").apply {
            setCallback(callback)
            setSessionActivity(openApp())
            isActive = true
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                shutdown()
                return START_NOT_STICKY
            }
            ACTION_DISMISS -> {
                if (MediaBridge.snapshot?.playing != true) shutdown()
                return START_NOT_STICKY
            }
            ACTION_PLAY -> userPlay()
            ACTION_PAUSE -> userPause()
            ACTION_NEXT -> userSkip("next")
            ACTION_PREV -> userSkip("previous")
            else -> applySnapshot()
        }
        return START_NOT_STICKY
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onDestroy() {
        running = false
        main.removeCallbacks(leaveForeground)
        releaseSession()
        super.onDestroy()
    }

    private fun userPlay() {
        MediaBridge.pausedByFocus = false
        MediaBridge.snapshot?.playing = true
        MediaBridge.emit("play", null)
        applySnapshot()
    }

    private fun userPause() {
        MediaBridge.pausedByFocus = false
        MediaBridge.snapshot?.playing = false
        MediaBridge.emit("pause", null)
        applySnapshot()
    }

    private fun userSkip(action: String) {
        MediaBridge.pausedByFocus = false
        MediaBridge.emit(action, null)
    }

    private fun onFocus(change: Int) {
        when (change) {
            AudioManager.AUDIOFOCUS_GAIN -> {
                hasFocus = true
                if (!MediaBridge.pausedByFocus) return
                if (SystemClock.uptimeMillis() < MediaBridge.suppressResumeUntil) {
                    MediaBridge.pausedByFocus = false
                    return
                }
                MediaBridge.pausedByFocus = false
                MediaBridge.snapshot?.playing = true
                MediaBridge.emit("play", null)
                applySnapshot()
            }
            AudioManager.AUDIOFOCUS_LOSS_TRANSIENT -> {
                if (yieldToWebView()) return
                hasFocus = false
                if (MediaBridge.snapshot?.playing != true) return
                val resume = SystemClock.uptimeMillis() >= MediaBridge.suppressResumeUntil
                MediaBridge.pausedByFocus = resume
                MediaBridge.snapshot?.playing = false
                MediaBridge.emit("pause", null)
                applySnapshot()
            }
            AudioManager.AUDIOFOCUS_LOSS -> {
                if (yieldToWebView()) return
                hasFocus = false
                MediaBridge.pausedByFocus = false
                if (MediaBridge.snapshot?.playing != true) return
                MediaBridge.snapshot?.playing = false
                MediaBridge.emit("pause", null)
                applySnapshot()
            }
        }
    }

    private fun applySnapshot() {
        val args = MediaBridge.snapshot
        if (args == null) {
            shutdown()
            return
        }
        if (args.playing) {
            main.removeCallbacks(leaveForeground)
            MediaBridge.pausedByFocus = false
            requestFocus()
            ensureNoisy()
            if (!session.isActive) session.isActive = true
            loadArtwork(args.artworkUrl)
            publish(true)
        } else {
            yielded = false
            handoffUntil = 0
            if (!MediaBridge.pausedByFocus) abandonFocus()
            dropNoisy()
            loadArtwork(args.artworkUrl)
            // Still foreground: stay so (paused notification); leave later unless playback resumes.
            val keep = inForeground
            publish(keep)
            main.removeCallbacks(leaveForeground)
            if (keep) main.postDelayed(leaveForeground, PAUSE_KEEP_FOREGROUND_MS)
        }
    }

    private fun publish(foreground: Boolean) {
        val args = MediaBridge.snapshot ?: return
        val notification = buildNotification(args)
        try {
            if (foreground) {
                if (Build.VERSION.SDK_INT >= 34) {
                    startForeground(
                        NOTIF_ID,
                        notification,
                        ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK,
                    )
                } else {
                    startForeground(NOTIF_ID, notification)
                }
                inForeground = true
            } else {
                if (inForeground) {
                    stopForeground(Service.STOP_FOREGROUND_DETACH)
                    inForeground = false
                }
                notifier().notify(NOTIF_ID, notification)
            }
        } catch (err: Exception) {
            Log.e(TAG, "notification update failed", err)
            if (foreground && !inForeground) {
                val fallback = NotificationCompat.Builder(this, CHANNEL_ID)
                    .setSmallIcon(R.drawable.ic_ot_stat)
                    .setContentTitle("OpenTone")
                    .setOngoing(true)
                    .build()
                try {
                    if (Build.VERSION.SDK_INT >= 34) {
                        startForeground(
                            NOTIF_ID,
                            fallback,
                            ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK,
                        )
                    } else {
                        startForeground(NOTIF_ID, fallback)
                    }
                    inForeground = true
                } catch (again: Exception) {
                    Log.e(TAG, "startForeground failed", again)
                }
            }
        }
    }

    private fun buildNotification(args: UpdateArgs): Notification {
        val playing = args.playing
        val title = args.title.ifBlank { "OpenTone" }
        val artist = args.artist
        publishSession(args, title, artist)
        val playPause = if (playing) {
            NotificationCompat.Action(R.drawable.ic_ot_pause, "\u6682\u505c", pending(ACTION_PAUSE, 2))
        } else {
            NotificationCompat.Action(R.drawable.ic_ot_play, "\u64ad\u653e", pending(ACTION_PLAY, 2))
        }
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_ot_stat)
            .setContentTitle(title)
            .setContentText(artist)
            .setSubText(args.album?.takeIf { it.isNotBlank() })
            .setLargeIcon(MediaBridge.artwork)
            .setContentIntent(openApp())
            .setDeleteIntent(pending(ACTION_DISMISS, 5))
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .setOnlyAlertOnce(true)
            .setOngoing(playing)
            .setShowWhen(false)
            .setCategory(NotificationCompat.CATEGORY_TRANSPORT)
            .addAction(NotificationCompat.Action(R.drawable.ic_ot_prev, "\u4e0a\u4e00\u9996", pending(ACTION_PREV, 1)))
            .addAction(playPause)
            .addAction(NotificationCompat.Action(R.drawable.ic_ot_next, "\u4e0b\u4e00\u9996", pending(ACTION_NEXT, 3)))
            .setStyle(
                androidx.media.app.NotificationCompat.MediaStyle()
                    .setMediaSession(session.sessionToken)
                    .setShowActionsInCompactView(0, 1, 2),
            )
            .build()
    }

    private fun publishSession(args: UpdateArgs, title: String, artist: String) {
        val meta = MediaMetadataCompat.Builder()
            .putString(MediaMetadataCompat.METADATA_KEY_TITLE, title)
            .putString(MediaMetadataCompat.METADATA_KEY_ARTIST, artist)
            .putString(MediaMetadataCompat.METADATA_KEY_ALBUM, args.album ?: "")
            .putLong(MediaMetadataCompat.METADATA_KEY_DURATION, args.durationMs.coerceAtLeast(0))
        MediaBridge.artwork?.let {
            meta.putBitmap(MediaMetadataCompat.METADATA_KEY_ALBUM_ART, it)
            meta.putBitmap(MediaMetadataCompat.METADATA_KEY_ART, it)
        }
        session.setMetadata(meta.build())
        val state = if (args.playing) PlaybackStateCompat.STATE_PLAYING else PlaybackStateCompat.STATE_PAUSED
        val speed = if (args.playing) 1f else 0f
        val actions = PlaybackStateCompat.ACTION_PLAY or
            PlaybackStateCompat.ACTION_PAUSE or
            PlaybackStateCompat.ACTION_PLAY_PAUSE or
            PlaybackStateCompat.ACTION_SKIP_TO_NEXT or
            PlaybackStateCompat.ACTION_SKIP_TO_PREVIOUS or
            PlaybackStateCompat.ACTION_SEEK_TO
        session.setPlaybackState(
            PlaybackStateCompat.Builder()
                .setActions(actions)
                .setState(state, args.positionMs.coerceAtLeast(0), speed)
                .build(),
        )
    }

    private fun loadArtwork(url: String?) {
        val next = url?.takeIf { it.isNotBlank() }
        if (next == MediaBridge.artworkUrl) return
        MediaBridge.artworkUrl = next
        val token = ++MediaBridge.artToken
        MediaBridge.artwork = null
        if (next == null) return
        MediaBridge.artPool.execute {
            val bmp = fetchBitmap(next)
            main.post {
                if (token != MediaBridge.artToken) return@post
                if (bmp == null) return@post
                MediaBridge.artwork = bmp
                if (running && !released) publish(MediaBridge.snapshot?.playing == true)
            }
        }
    }

    /**
     * The HTML audio element (WebView, same uid) already holds AUDIOFOCUS_GAIN.
     * Requesting it here pauses that element. The page calls play() again, WebView
     * takes focus back, and the LOSS in [handoffUntil] is that handoff — not a call
     * or another app. Later losses still pause.
     */
    private fun yieldToWebView(): Boolean {
        if (SystemClock.uptimeMillis() >= handoffUntil) return false
        if (MediaBridge.snapshot?.playing != true) return false
        hasFocus = false
        yielded = true
        return true
    }

    private fun requestFocus() {
        if (hasFocus || yielded) return
        val result = if (Build.VERSION.SDK_INT >= 26) {
            val req = focusRequest ?: AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                .setOnAudioFocusChangeListener(focusListener, main)
                .setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_MEDIA)
                        .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                        .build(),
                )
                .build()
                .also { focusRequest = it }
            audio.requestAudioFocus(req)
        } else {
            @Suppress("DEPRECATION")
            audio.requestAudioFocus(focusListener, AudioManager.STREAM_MUSIC, AudioManager.AUDIOFOCUS_GAIN)
        }
        hasFocus = result == AudioManager.AUDIOFOCUS_REQUEST_GRANTED
        if (hasFocus) handoffUntil = SystemClock.uptimeMillis() + 2_000
    }

    private fun abandonFocus() {
        if (Build.VERSION.SDK_INT >= 26) {
            focusRequest?.let { audio.abandonAudioFocusRequest(it) }
        } else {
            @Suppress("DEPRECATION")
            audio.abandonAudioFocus(focusListener)
        }
        hasFocus = false
    }

    private fun ensureNoisy() {
        if (noisyOn) return
        val filter = IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY)
        ContextCompat.registerReceiver(this, noisy, filter, ContextCompat.RECEIVER_NOT_EXPORTED)
        noisyOn = true
    }

    private fun dropNoisy() {
        if (!noisyOn) return
        try {
            unregisterReceiver(noisy)
        } catch (_: IllegalArgumentException) {
        }
        noisyOn = false
    }

    private fun shutdown() {
        main.removeCallbacks(leaveForeground)
        yielded = false
        handoffUntil = 0
        abandonFocus()
        dropNoisy()
        MediaBridge.pausedByFocus = false
        if (inForeground) {
            stopForeground(Service.STOP_FOREGROUND_REMOVE)
            inForeground = false
        } else {
            notifier().cancel(NOTIF_ID)
        }
        releaseSession()
        stopSelf()
    }

    private fun releaseSession() {
        if (released || !this::session.isInitialized) return
        released = true
        session.isActive = false
        session.release()
    }

    private fun createChannel() {
        if (Build.VERSION.SDK_INT < 26) return
        val nm = getSystemService(NotificationManager::class.java)
        if (nm.getNotificationChannel(CHANNEL_ID) != null) return
        val channel = NotificationChannel(CHANNEL_ID, "\u64ad\u653e", NotificationManager.IMPORTANCE_LOW)
        channel.setSound(null, null)
        channel.lockscreenVisibility = Notification.VISIBILITY_PUBLIC
        nm.createNotificationChannel(channel)
    }

    private fun notifier(): NotificationManager =
        getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager

    private fun openApp(): PendingIntent {
        val launch = packageManager.getLaunchIntentForPackage(packageName)?.apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        } ?: Intent()
        return PendingIntent.getActivity(
            this,
            0,
            launch,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun pending(action: String, code: Int): PendingIntent {
        val intent = Intent(this, MediaPlaybackService::class.java).setAction(action)
        return PendingIntent.getService(
            this,
            code,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    companion object {
        private const val TAG = "OtMedia"
        private const val CHANNEL_ID = "opentone_playback"
        private const val NOTIF_ID = 4104
        private const val PAUSE_KEEP_FOREGROUND_MS = 10 * 60 * 1000L
        private const val ACTION_APPLY = "io.github.yaw0110.otmedia.APPLY"
        private const val ACTION_STOP = "io.github.yaw0110.otmedia.STOP"
        private const val ACTION_DISMISS = "io.github.yaw0110.otmedia.DISMISS"
        private const val ACTION_PLAY = "io.github.yaw0110.otmedia.PLAY"
        private const val ACTION_PAUSE = "io.github.yaw0110.otmedia.PAUSE"
        private const val ACTION_NEXT = "io.github.yaw0110.otmedia.NEXT"
        private const val ACTION_PREV = "io.github.yaw0110.otmedia.PREV"

        @Volatile
        var running = false

        fun sync(ctx: Context, playing: Boolean) {
            if (!running && !playing) return
            val intent = Intent(ctx, MediaPlaybackService::class.java).setAction(ACTION_APPLY)
            // startForegroundService from the background is rejected. Once the service
            // exists, startService is enough and onStartCommand calls startForeground.
            if (playing && !running) ContextCompat.startForegroundService(ctx, intent)
            else ctx.startService(intent)
        }

        fun requestStop(ctx: Context) {
            if (!running) return
            ctx.startService(Intent(ctx, MediaPlaybackService::class.java).setAction(ACTION_STOP))
        }
    }
}

private fun fetchBitmap(url: String): Bitmap? {
    return try {
        val conn = (URL(url).openConnection() as HttpURLConnection).apply {
            connectTimeout = 8_000
            readTimeout = 8_000
            instanceFollowRedirects = true
            setRequestProperty("User-Agent", "OpenTone")
        }
        conn.inputStream.use { input ->
            val raw = BitmapFactory.decodeStream(input) ?: return null
            val max = maxOf(raw.width, raw.height)
            if (max <= 512) raw
            else {
                val scale = 512f / max
                Bitmap.createScaledBitmap(
                    raw,
                    (raw.width * scale).toInt().coerceAtLeast(1),
                    (raw.height * scale).toInt().coerceAtLeast(1),
                    true,
                )
            }
        }
    } catch (_: Exception) {
        null
    }
}
