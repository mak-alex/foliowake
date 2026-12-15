package dev.mygo

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.util.Log
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.session.DefaultMediaNotificationProvider
import androidx.media3.session.MediaSession
import androidx.media3.session.MediaSessionService
import org.json.JSONObject
import java.io.File

private const val PLUGIN = "libreshelfNarration"
private const val START = "org.libreshelf.android.NARRATION_START"
private const val CHANNEL = "libreshelfNarrationPlayback"
private const val NOTIFICATION = 1309

private fun String.tr(ru: String, en: String, kk: String): String = when (this) {
    "en" -> en
    "kk" -> kk
    else -> ru
}

@OptIn(UnstableApi::class)
class LibreShelfNarrationPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val language = args.optString("ui_language")
        try {
            val id = args.getString("id")
            require(id.isNotBlank() && id.length <= 80)
            if (method == "start") {
                val start = NarrationStart(id, args.getString("title"), args.optString("author"), speed(args), language, reply)
                LibreShelfNarrationService.requestStart(start)
                return
            }
            val service = LibreShelfNarrationService.current
            if (service == null || service.id != id) {
                if (method == "stop") {
                    LibreShelfNarrationService.cancelStart(id)
                    reply.success(null)
                    return
                }
                reply.failure(PluginFailure("NoPlayback", language.tr("Сеанс озвучивания завершён", "The narration session has ended", "Дыбыстау сеансы аяқталды")))
                return
            }
            reply.success(when (method) {
                "append" -> service.append(args.getInt("seq"), args.getString("path"))
                "play" -> service.play(true)
                "pause" -> service.play(false)
                "speed" -> service.changeSpeed(speed(args))
                "finish" -> service.finish()
                "stop" -> service.stop()
                else -> throw PluginFailure("NoMethod", language.tr("Неизвестная операция проигрывателя", "Unknown playback command", "Ойнатқыш пәрмені белгісіз"))
            })
        } catch (failure: PluginFailure) {
            reply.failure(failure)
        } catch (_: Exception) {
            reply.failure(PluginFailure("Playback", language.tr("Не удалось выполнить команду проигрывателя", "Could not run the playback command", "Ойнатқыш пәрменін орындау мүмкін болмады")))
        }
    }

    private fun speed(args: JSONObject): Float = args.optDouble("speed", 1.0).toFloat().also {
        require(it in 0.5f..3f)
    }
}

internal data class NarrationStart(
    val id: String, val title: String, val author: String, val speed: Float, val language: String, val reply: PluginReply,
    var cancelled: Boolean = false,
)

@OptIn(UnstableApi::class)
class LibreShelfNarrationService : MediaSessionService(), Player.Listener {
    companion object {
        internal var current: LibreShelfNarrationService? = null
            private set
        private var pending: NarrationStart? = null

        internal fun requestStart(start: NarrationStart) {
            val scheduled = pending
            pending = start
            if (scheduled != null) {
                if (!scheduled.cancelled) scheduled.reply.failure(PluginFailure("Replaced", scheduled.language.tr("Запуск озвучивания заменён", "The narration start was replaced", "Дыбыстауды бастау сұрауы ауыстырылды")))
                return
            }
            val context = PluginHost.context
            try {
                CrashDiagnostics.markNarration(NarrationPhase.START)
                context.startForegroundService(Intent(context, LibreShelfNarrationService::class.java).setAction(START))
            } catch (failure: Exception) {
                CrashDiagnostics.markNarration(NarrationPhase.FAILED)
                pending = null
                throw failure
            }
        }

        internal fun cancelStart(id: String) {
            val start = pending ?: return
            if (start.id == id && !start.cancelled) {
                CrashDiagnostics.markNarration(NarrationPhase.STOP)
                start.cancelled = true
                start.reply.failure(PluginFailure("Stopped", start.language.tr("Запуск озвучивания отменён", "Narration start was cancelled", "Дыбыстауды бастау тоқтатылды")))
            }
        }
    }

    internal var id = ""
        private set
    private lateinit var player: ExoPlayer
    private lateinit var session: MediaSession
    private lateinit var wake: PowerManager.WakeLock
    private var metadata = MediaMetadata.EMPTY
    private var lastAppended = 0
    private var finalClip = false
    private var error = ""
    private var reported = ""
    private var revision = 0L
    private var audibleSeq = 0
    private var starting = false
    private var language = ""

    private fun localizeChannel(language: String?) {
        val manager = getSystemService(NotificationManager::class.java)
        val existing = manager.getNotificationChannel(CHANNEL)
        if (language == null && existing != null) return
        val name = language.orEmpty().tr("Озвучивание книг", "Book narration", "Кітаптарды дыбыстау")
        if (existing?.name == name) return
        val channel = existing ?: NotificationChannel(CHANNEL, name, NotificationManager.IMPORTANCE_LOW)
        channel.name = name
        manager.createNotificationChannel(channel)
    }

    override fun onCreate() {
        super.onCreate()
        localizeChannel(pending?.language)
        val provider = DefaultMediaNotificationProvider.Builder(this)
            .setChannelId(CHANNEL).setNotificationId(NOTIFICATION).build()
        setMediaNotificationProvider(provider)
        player = ExoPlayer.Builder(this).build()
        val attributes = AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_SPEECH).build()
        player.setAudioAttributes(attributes, true)
        player.setHandleAudioBecomingNoisy(true)
        player.setWakeMode(C.WAKE_MODE_LOCAL)
        player.addListener(this)
        val builder = MediaSession.Builder(this, player)
        appIntent()?.let { builder.setSessionActivity(it) }
        session = builder.build()
        addSession(session)
        wake = getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "LibreShelf:narration")
        wake.setReferenceCounted(false)
        current = this
    }

    override fun onGetSession(controllerInfo: MediaSession.ControllerInfo): MediaSession = session

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // Media3 starts the service again without an action before updating its foreground notification.
        // Stop may clear playback before that start is delivered, but Android still expects promotion.
        val stoppedMediaStart = intent?.action == null && intent?.component?.className == javaClass.name &&
            id.isEmpty() && pending == null
        if (intent?.action != START && !stoppedMediaStart) return super.onStartCommand(intent, flags, startId)
        val start = pending?.takeUnless { it.cancelled }
        pending = null
        starting = true
        val notificationLanguage = start?.language ?: language
        try {
            if (start != null) localizeChannel(notificationLanguage)
            // Android требует перевести службу на передний план даже после отмены ожидающего запуска.
            val notification = Notification.Builder(this, CHANNEL).setSmallIcon(android.R.drawable.ic_media_play)
                .setContentTitle(start?.title ?: metadata.title ?: "LibreShelf")
                .setContentText(notificationLanguage.tr("Подготовка озвучивания", "Preparing narration", "Дыбыстау дайындалып жатыр"))
                .setCategory(Notification.CATEGORY_TRANSPORT).setOngoing(true).setContentIntent(appIntent()).build()
            if (Build.VERSION.SDK_INT >= 29) {
                startForeground(NOTIFICATION, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK)
            } else {
                startForeground(NOTIFICATION, notification)
            }
            if (start == null) {
                if (id.isEmpty()) {
                    stopForeground(STOP_FOREGROUND_REMOVE)
                    stopSelf(startId)
                }
                return START_NOT_STICKY
            }
            id = ""
            player.stop()
            player.clearMediaItems()
            id = start.id
            language = start.language
            metadata = MediaMetadata.Builder().setTitle(start.title).setArtist(start.author).build()
            lastAppended = 0
            finalClip = false
            error = ""
            reported = ""
            revision = 0
            audibleSeq = 0
            player.setPlaybackSpeed(start.speed)
            player.playWhenReady = true
            start.reply.success(publish())
        } catch (failure: Exception) {
            CrashDiagnostics.markNarration(NarrationPhase.FAILED)
            Log.w("LibreShelfNarration", "Ошибка запуска озвучивания: ${failure.javaClass.simpleName}")
            start?.reply?.failure(PluginFailure("StartPlayback", notificationLanguage.tr("Не удалось запустить фоновое озвучивание", "Could not start background narration", "Фондық дыбыстауды бастау мүмкін болмады")))
            stopSelf(startId)
        } finally {
            starting = false
        }
        return START_NOT_STICKY
    }

    override fun onUpdateNotification(session: MediaSession, startInForegroundRequired: Boolean) {
        // До прихода первого фрагмента и при временном опустошении очереди сохраняется текущая нотификация.
        if (starting || pending != null) return
        val state = player.playbackState
        if (id.isNotEmpty() && !complete() && error.isEmpty() &&
            (lastAppended == 0 || player.playWhenReady && (state == Player.STATE_IDLE || state == Player.STATE_ENDED))) return
        super.onUpdateNotification(session, startInForegroundRequired)
    }

    internal fun append(seq: Int, path: String): JSONObject {
        require(seq > 0)
        if (!finalClip && seq == lastAppended) return publish()
        require(!finalClip && seq == lastAppended + 1 && player.mediaItemCount < 4)
        val file = File(path).canonicalFile
        require(file.path.startsWith(filesDir.canonicalPath + File.separator) && file.isFile &&
            file.extension.lowercase() in setOf("wav", "ogg", "opus"))
        val empty = player.mediaItemCount == 0
        val underrun = player.playbackState == Player.STATE_ENDED
        player.addMediaItem(MediaItem.Builder().setMediaId(seq.toString()).setUri(Uri.fromFile(file)).setMediaMetadata(metadata).build())
        lastAppended = seq
        if (underrun) player.seekToDefaultPosition(player.mediaItemCount - 1)
        if (empty || player.playbackState == Player.STATE_IDLE) player.prepare()
        return publish()
    }

    internal fun play(enabled: Boolean): JSONObject {
        player.playWhenReady = enabled
        return publish()
    }

    internal fun changeSpeed(speed: Float): JSONObject {
        player.setPlaybackSpeed(speed)
        return publish()
    }

    internal fun finish(): JSONObject {
        finalClip = true
        return publish()
    }

    internal fun stop(): JSONObject {
        CrashDiagnostics.markNarration(NarrationPhase.STOP)
        val status = publish(snapshot().put("wanted", false).put("playing", false).put("loading", false), false)
        id = ""
        player.stop()
        if (wake.isHeld) wake.release()
        if (pending == null) {
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
        }
        return status
    }

    override fun onEvents(player: Player, events: Player.Events) {
        if (id.isEmpty()) return
        if (player.isPlaying && player.currentMediaItemIndex > 0) {
            player.removeMediaItems(0, player.currentMediaItemIndex)
        }
        publish()
    }

    override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
        if (id.isNotEmpty() && !starting) {
            CrashDiagnostics.markNarration(if (playWhenReady) NarrationPhase.PLAY else NarrationPhase.PAUSE)
        }
    }

    override fun onIsPlayingChanged(isPlaying: Boolean) {
        if (id.isNotEmpty() && isPlaying) CrashDiagnostics.markNarration(NarrationPhase.PLAY)
    }

    override fun onPlayerError(failure: PlaybackException) {
        CrashDiagnostics.markNarration(NarrationPhase.FAILED)
        Log.w("LibreShelfNarration", "Ошибка проигрывателя: ${failure.errorCodeName}")
        error = language.tr("Не удалось воспроизвести фрагмент озвучивания", "Could not play this narration segment", "Дыбыстау үзіндісін ойнату мүмкін болмады")
        publish()
    }

    override fun onDestroy() {
        if (current === this) current = null
        if (wake.isHeld) wake.release()
        if (id.isNotEmpty() && error.isEmpty() && !complete()) {
            error = language.tr("Фоновое озвучивание остановлено", "Background narration stopped", "Фондық дыбыстау тоқтатылды")
            publish()
        }
        id = ""
        removeSession(session)
        player.removeListener(this)
        player.release()
        session.release()
        super.onDestroy()
    }

    private fun complete(): Boolean = finalClip && (lastAppended == 0 || player.playbackState == Player.STATE_ENDED)

    private fun snapshot(): JSONObject {
        val finished = complete()
        val wanted = player.playWhenReady && !finished && error.isEmpty()
        val seq = player.currentMediaItem?.mediaId?.toIntOrNull() ?: 0
        val playing = wanted && player.isPlaying
        if (playing && seq > audibleSeq) audibleSeq = seq
        return JSONObject().put("id", id).put("seq", seq).put("audible_seq", audibleSeq)
            .put("wanted", wanted).put("playing", playing)
            .put("loading", wanted && (player.playbackState != Player.STATE_READY || !player.isPlaying))
            .put("finished", finished).put("error", error)
    }

    private fun publish(status: JSONObject = snapshot(), emit: Boolean = true): JSONObject {
        // Между дорожками ExoPlayer может временно освободить блокировку процессора.
        if (status.getBoolean("loading") && !wake.isHeld) wake.acquire(90_000L)
        if (!status.getBoolean("loading") && wake.isHeld) wake.release()
        val encoded = status.toString()
        val changed = encoded != reported
        if (changed) {
            reported = encoded
            revision++
        }
        status.put("revision", revision)
        if (emit && changed && id.isNotEmpty()) PluginHost.emit(PLUGIN, "state", status)
        return status
    }

    private fun appIntent(): PendingIntent? = packageManager.getLaunchIntentForPackage(packageName)?.let {
        it.addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        PendingIntent.getActivity(this, 0, it, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }
}
