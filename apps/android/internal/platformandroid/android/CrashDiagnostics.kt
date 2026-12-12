package dev.mygo

import android.annotation.TargetApi
import android.app.ActivityManager
import android.app.ApplicationExitInfo
import android.content.Context
import android.os.Build
import android.util.AtomicFile
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

internal enum class NarrationPhase(val label: String) {
    START("narration_start"),
    PLAY("narration_play"),
    PAUSE("narration_pause"),
    FAILED("narration_failed"),
    STOP("narration_stop"),
}

internal object CrashDiagnostics {
    private const val HISTORY_LIMIT = 8
    private val executor = ThreadPoolExecutor(1, 1, 0, TimeUnit.SECONDS, ArrayBlockingQueue(8))
    private var lastPhase: NarrationPhase? = null

    fun markNarration(phase: NarrationPhase) {
        if (Build.VERSION.SDK_INT < 30) return
        val context = PluginHost.context
        try {
            executor.execute {
                if (phase != lastPhase) {
                    try {
                        val manager = context.getSystemService(ActivityManager::class.java) ?: return@execute
                        manager.setProcessStateSummary(phase.label.toByteArray(Charsets.US_ASCII))
                        lastPhase = phase
                    } catch (_: RuntimeException) {
                        // Система ограничивает частоту обновления диагностической метки.
                    }
                }
            }
        } catch (_: RejectedExecutionException) {
            // Сбор диагностики не должен задерживать воспроизведение.
        }
    }

    fun history(context: Context, reply: PluginReply) = run(reply) {
        val supported = Build.VERSION.SDK_INT >= 30
        val events = if (supported) processExits(context).toMutableList() else mutableListOf()
        readRendererExit(context)?.let(events::add)
        events.sortByDescending { it.getLong("timestamp_ms") }
        val major = Build.VERSION.RELEASE.takeWhile { it in '0'..'9' }.take(3)
        val androidVersion = if (major.isEmpty()) "Android" else "Android $major"
        val version = context.packageManager.getPackageInfo(context.packageName, 0).versionName.orEmpty()
        JSONObject().put("supported", supported)
            .put("version", version)
            .put("os_version", "$androidVersion (API ${Build.VERSION.SDK_INT})")
            .put("events", JSONArray(events.take(HISTORY_LIMIT)))
    }

    fun recordRendererExit(context: Context, detail: String, reply: PluginReply) = run(reply) {
        val file = rendererFile(context)
        val output = file.startWrite()
        try {
            val event = rendererEvent(System.currentTimeMillis(), detail)
            output.write(event.toString().toByteArray(Charsets.UTF_8))
            file.finishWrite(output)
        } catch (failure: Exception) {
            file.failWrite(output)
            throw failure
        }
        null
    }

    @TargetApi(30)
    private fun processExits(context: Context): List<JSONObject> {
        val manager = context.getSystemService(ActivityManager::class.java) ?: return emptyList()
        return manager.getHistoricalProcessExitReasons(context.packageName, 0, 2 * HISTORY_LIMIT)
            .mapNotNull { exit ->
                if (exit.processName != context.applicationInfo.processName || exit.timestamp <= 0) return@mapNotNull null
                val reason = when (exit.reason) {
                    ApplicationExitInfo.REASON_CRASH -> "crash"
                    ApplicationExitInfo.REASON_CRASH_NATIVE -> "native_crash"
                    ApplicationExitInfo.REASON_ANR -> "anr"
                    ApplicationExitInfo.REASON_LOW_MEMORY -> "low_memory"
                    else -> return@mapNotNull null
                }
                val event = JSONObject().put("reason", reason).put("timestamp_ms", exit.timestamp)
                    .put("foreground", exit.importance == ActivityManager.RunningAppProcessInfo.IMPORTANCE_FOREGROUND)
                if (exit.rss > 0) event.put("rss_kib", exit.rss)
                val summary = exit.processStateSummary?.toString(Charsets.US_ASCII)
                val phase = NarrationPhase.entries.find { it.label == summary }
                if (phase != null) event.put("activity", phase.label)
                event
            }
    }

    private fun rendererFile(context: Context) =
        AtomicFile(File(context.noBackupFilesDir, "diagnostics-renderer.json"))

    private fun readRendererExit(context: Context): JSONObject? {
        return try {
            val saved = JSONObject(rendererFile(context).readFully().toString(Charsets.UTF_8))
            val timestamp = saved.optLong("timestamp_ms")
            if (timestamp > 0) rendererEvent(timestamp, saved.optString("detail")) else null
        } catch (_: IOException) {
            null
        } catch (_: org.json.JSONException) {
            null
        }
    }

    private fun rendererEvent(timestamp: Long, detail: String): JSONObject {
        val event = JSONObject().put("reason", "renderer_gone").put("timestamp_ms", timestamp)
        if (detail == "crashed" || detail == "killed") event.put("detail", detail)
        return event
    }

    private fun run(reply: PluginReply, action: () -> Any?) {
        try {
            executor.execute {
                val result = try {
                    action()
                } catch (_: Exception) {
                    reply.failure(PluginFailure("Diagnostics", "Не удалось получить данные диагностики"))
                    return@execute
                }
                reply.success(result)
            }
        } catch (_: RejectedExecutionException) {
            reply.failure(PluginFailure("Diagnostics", "Диагностика занята, повторите запрос"))
        }
    }
}
