package dev.mygo

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.ContentResolver
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.CancellationSignal
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.os.OperationCanceledException
import android.os.storage.StorageManager
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.OpenableColumns
import android.provider.Settings
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.ArrayDeque
import java.util.Locale

private const val maxBooks = 200
private const val maxEntries = 10_000
private const val maxDepth = 24
private const val maxBookBytes = 128L * 1024 * 1024
private const val maxStagedBytes = 512L * 1024 * 1024
private const val stagePrefix = "libreshelf-book-import-"
private val folderFormats = setOf("fb2", "epub", "mobi", "azw3", "kf8", "cbr", "cbz", "zip")
private val manualFormats = folderFormats + setOf("azw", "prc", "txt", "pdf")

class LibreShelfBookImportPlugin : MyGoPlugin {
    private val main = Handler(Looper.getMainLooper())
    private var active: ImportJob? = null

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val id = args.optString("id")
        if (!Regex("[A-Z2-7]{26,64}").matches(id)) {
            reply.failure(PluginFailure("Request", "Не удалось подготовить импорт"))
            return
        }
        val stage = File(PluginHost.context.cacheDir, stagePrefix + id)
        when (method) {
            "pick" -> pick(stage, args.optBoolean("folder"), reply)
            "shared" -> shared(stage, args.optBoolean("downloads"), reply)
            "cancel" -> {
                val job = active?.takeIf { it.stage == stage }
                if (job == null) Thread { stage.deleteRecursively() }.start()
                else {
                    job.abandoned = true
                    Thread { job.signal.cancel() }.start()
                }
                reply.success(null)
            }
            else -> reply.failure(PluginFailure("NoMethod", "Неизвестный запрос импорта"))
        }
    }

    private fun pick(stage: File, folder: Boolean, reply: PluginReply, initialUri: Uri? = null) {
        if (active != null) {
            reply.failure(PluginFailure("Busy", "Сначала завершите текущий выбор книг"))
            return
        }
        if (PluginHost.activity == null) {
            reply.failure(PluginFailure("Unavailable", "Откройте LibreShelf для выбора книг"))
            return
        }
        val job = ImportJob(stage)
        active = job
        val intent = if (folder) Intent(Intent.ACTION_OPEN_DOCUMENT_TREE) else Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            type = "*/*"
            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
        }
        intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        if (initialUri != null) intent.putExtra(DocumentsContract.EXTRA_INITIAL_URI, initialUri)
        try {
            PluginHost.startForResult(intent) { result, data ->
                if (result != Activity.RESULT_OK || data == null) {
                    active = null
                    reply.success(PickedBooks().payload(false))
                } else Thread { stageSelection(job, data, folder, reply) }.start()
            }
        } catch (_: Exception) {
            active = null
            reply.failure(PluginFailure("Picker", "Устройство не смогло открыть выбор книг"))
        }
    }

    @Suppress("DEPRECATION")
    private fun shared(stage: File, downloadsOnly: Boolean, reply: PluginReply) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) {
            val location = if (downloadsOnly) "primary:${Environment.DIRECTORY_DOWNLOADS}" else "primary:"
            pick(stage, true, reply, DocumentsContract.buildDocumentUri("com.android.externalstorage.documents", location))
            return
        }
        if (active != null) {
            reply.failure(PluginFailure("Busy", "Сначала завершите текущий выбор книг"))
            return
        }
        if (PluginHost.activity == null) {
            reply.failure(PluginFailure("Unavailable", "Откройте LibreShelf для выбора книг"))
            return
        }
        val context = PluginHost.context
        val complete = {
            if (Environment.isExternalStorageManager()) {
                val root = if (downloadsOnly) Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS)
                    else context.getSystemService(StorageManager::class.java)?.primaryStorageVolume?.directory
                        ?: Environment.getExternalStorageDirectory()
                reply.success(JSONObject().put("selected", true).put("sharedRoot", root.absolutePath))
            } else {
                reply.failure(PluginFailure("PermissionDenied", "Разрешите доступ ко всем файлам в настройках Android или выберите отдельную папку"))
            }
        }
        if (Environment.isExternalStorageManager()) {
            complete()
            return
        }
        val job = ImportJob(stage)
        active = job
        val onReturn: (Int, Intent?) -> Unit = { _, _ ->
            active = null
            if (job.abandoned) reply.failure(PluginFailure("Cancelled", "Импорт отменён"))
            else complete()
        }
        try {
            try {
                val packageUri = Uri.fromParts("package", context.packageName, null)
                PluginHost.startForResult(Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION, packageUri), onReturn)
            } catch (_: ActivityNotFoundException) {
                PluginHost.startForResult(Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION), onReturn)
            }
        } catch (_: Exception) {
            active = null
            reply.failure(PluginFailure("Settings", "Не удалось открыть настройки доступа. Откройте настройки LibreShelf в Android или выберите отдельную папку"))
        }
    }

    private fun stageSelection(job: ImportJob, data: Intent, folder: Boolean, reply: PluginReply) {
        var payload: JSONObject? = null
        var failure: PluginFailure? = null
        try {
            job.signal.throwIfCanceled()
            val resolver = PluginHost.context.contentResolver
            val books = PickedBooks()
            val candidates = if (folder) folderBooks(resolver, data.data, job.signal, books)
                else chosenBooks(resolver, data, job.signal, books)
            if (candidates.isNotEmpty()) {
                if (!job.stage.mkdir()) throw IOException()
                stageBooks(resolver, job, candidates, books)
            }
            job.signal.throwIfCanceled()
            payload = books.payload(true, job.stage)
        } catch (_: OperationCanceledException) {
            failure = PluginFailure("Cancelled", "Импорт отменён")
        } catch (_: Exception) {
            failure = PluginFailure("Read", "Не удалось прочитать выбранные файлы. Проверьте доступ и свободное место")
        } finally {
            if (failure != null) job.stage.deleteRecursively()
        }
        main.post {
            active = null
            if (job.abandoned || job.signal.isCanceled) {
                Thread { job.stage.deleteRecursively() }.start()
                reply.failure(PluginFailure("Cancelled", "Импорт отменён"))
            } else failure?.let(reply::failure) ?: reply.success(payload)
        }
    }
}

private class ImportJob(val stage: File, val signal: CancellationSignal = CancellationSignal(), var abandoned: Boolean = false)

private class PickedBooks(val files: JSONArray = JSONArray(), var skipped: Int = 0, var limited: Boolean = false) {
    fun payload(selected: Boolean, stage: File? = null) = JSONObject().put("files", files).put("skipped", skipped)
        .put("limited", limited).put("selected", selected).apply { stage?.let { put("stage", it.absolutePath) } }
}

private data class Candidate(val uri: Uri, val name: String, val size: Long)

private fun chosenBooks(resolver: ContentResolver, data: Intent, signal: CancellationSignal, books: PickedBooks): List<Candidate> {
    val uris = linkedSetOf<Uri>()
    val clips = data.clipData
    if (clips == null) data.data?.let { uris.add(it) }
    else {
        for (i in 0 until minOf(clips.itemCount, maxBooks)) clips.getItemAt(i).uri?.let { uris.add(it) }
        if (clips.itemCount > maxBooks) {
            books.skipped += clips.itemCount - maxBooks
            books.limited = true
        }
    }
    return uris.mapNotNull { uri ->
        signal.throwIfCanceled()
        try {
            require(uri.scheme == ContentResolver.SCHEME_CONTENT)
            val candidate = resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null, signal)?.use {
                if (!it.moveToFirst()) null else safeName(it.getString(it.getColumnIndexOrThrow(OpenableColumns.DISPLAY_NAME)), manualFormats)?.let { name ->
                    val size = it.getColumnIndex(OpenableColumns.SIZE)
                    Candidate(uri, name, if (size < 0 || it.isNull(size)) -1 else it.getLong(size))
                }
            }
            if (candidate == null) books.skipped++
            candidate
        } catch (cancelled: OperationCanceledException) {
            throw cancelled
        } catch (_: Exception) {
            books.skipped++
            null
        }
    }
}

private fun folderBooks(resolver: ContentResolver, tree: Uri?, signal: CancellationSignal, books: PickedBooks): List<Candidate> {
    require(tree?.scheme == ContentResolver.SCHEME_CONTENT && DocumentsContract.isTreeUri(tree))
    val root = DocumentsContract.getTreeDocumentId(tree)
    val directories = ArrayDeque<Pair<String, Int>>()
    val visited = hashSetOf(root)
    directories.add(root to 0)
    val columns = arrayOf(Document.COLUMN_DOCUMENT_ID, Document.COLUMN_MIME_TYPE, Document.COLUMN_DISPLAY_NAME, Document.COLUMN_SIZE)
    val files = ArrayList<Candidate>()
    var entries = 0
    while (directories.isNotEmpty() && entries < maxEntries && files.size < maxBooks) {
        signal.throwIfCanceled()
        val (directory, depth) = directories.removeFirst()
        val children = DocumentsContract.buildChildDocumentsUriUsingTree(tree, directory)
        val result = try {
            resolver.query(children, columns, null, null, null, signal)
        } catch (cancelled: OperationCanceledException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        if (result == null) {
            if (depth == 0) throw IOException()
            books.skipped++
            continue
        }
        result.use { cursor ->
            val childId = cursor.getColumnIndexOrThrow(Document.COLUMN_DOCUMENT_ID)
            val childType = cursor.getColumnIndexOrThrow(Document.COLUMN_MIME_TYPE)
            val childName = cursor.getColumnIndexOrThrow(Document.COLUMN_DISPLAY_NAME)
            val childSize = cursor.getColumnIndex(Document.COLUMN_SIZE)
            while (cursor.moveToNext()) {
                signal.throwIfCanceled()
                if (entries >= maxEntries || files.size >= maxBooks) {
                    books.limited = true
                    break
                }
                entries++
                val id = cursor.getString(childId) ?: continue
                if (!visited.add(id)) continue
                if (cursor.getString(childType) == Document.MIME_TYPE_DIR) {
                    if (depth < maxDepth) directories.add(id to depth + 1)
                    else books.limited = true
                } else {
                    val name = safeName(cursor.getString(childName), folderFormats) ?: continue
                    val uri = DocumentsContract.buildDocumentUriUsingTree(tree, id)
                    files.add(Candidate(uri, name, if (childSize < 0 || cursor.isNull(childSize)) -1 else cursor.getLong(childSize)))
                }
            }
        }
    }
    if (directories.isNotEmpty()) books.limited = true
    return files
}

private fun safeName(raw: String?, formats: Set<String>): String? {
    val basename = raw?.substringAfterLast('/')?.substringAfterLast('\\')?.trim() ?: return null
    val extension = basename.substringAfterLast('.', "")
    if (basename.length <= extension.length + 1 || extension.lowercase(Locale.ROOT) !in formats) return null
    val stem = basename.substringBeforeLast('.').take(60).map { char ->
        if (char.isISOControl() || char in ":*?\"<>|") '_' else char
    }.joinToString("")
    return "$stem.$extension"
}

private fun stageBooks(resolver: ContentResolver, job: ImportJob, candidates: List<Candidate>, books: PickedBooks) {
    var remaining = maxStagedBytes
    val buffer = ByteArray(64 * 1024)
    for ((index, candidate) in candidates.withIndex()) {
        job.signal.throwIfCanceled()
        val limit = minOf(remaining, maxBookBytes)
        if (limit == 0L || candidate.size > limit) {
            books.limited = true
            books.skipped++
            continue
        }
        val file = File(job.stage, "$index-${candidate.name}")
        var written = 0L
        try {
            val asset = resolver.openAssetFileDescriptor(candidate.uri, "r", job.signal) ?: throw IOException()
            asset.use {
                it.createInputStream().use { input ->
                    file.outputStream().use { output ->
                        while (true) {
                            job.signal.throwIfCanceled()
                            val length = input.read(buffer)
                            if (length < 0) break
                            if (length == 0 || length > limit - written) {
                                books.limited = books.limited || length > limit - written
                                throw IOException()
                            }
                            output.write(buffer, 0, length)
                            written += length
                        }
                    }
                }
            }
            if (written == 0L) throw IOException()
            remaining -= written
            books.files.put(JSONObject().put("path", file.absolutePath).put("name", candidate.name))
        } catch (cancelled: OperationCanceledException) {
            throw cancelled
        } catch (_: Exception) {
            file.delete()
            remaining -= written
            books.skipped++
        }
    }
}
