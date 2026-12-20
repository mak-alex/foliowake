package dev.mygo

import android.content.ClipData
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.provider.OpenableColumns
import org.json.JSONObject
import java.io.File
import java.io.FileNotFoundException
import java.util.UUID

internal object BookSharing {
    private const val lifetime = 24 * 60 * 60 * 1000L
    private val tokenPattern = Regex("[0-9a-f-]{36}")
    private val profilePattern = Regex("local|[0-9a-f]{64}")
    private val originalPattern = Regex("[0-9a-f]{32}\\.(fb2|epub|mobi|azw|prc|azw3|kf8|txt|pdf|cbr|cbz)")
    private val archivePattern = Regex("book-[0-9]+\\.zip")
    private fun grants(context: Context) = File(context.cacheDir, "book-shares")
    private fun authority(context: Context) = context.packageName + ".book-share"

    fun share(args: JSONObject, reply: PluginReply) {
        val language = args.optString("ui_language")
        val activity = PluginHost.activity
            ?: return reply.failure(PluginFailure("Share", language.shareText("Откройте Foliowake, чтобы поделиться книгой", "Open Foliowake to share a book", "Кітаппен бөлісу үшін Foliowake қолданбасын ашыңыз")))
        Thread {
            try {
                val name = args.getString("name")
                val context = activity.applicationContext
                val original = original(context, args.getString("path"))
                val type = mime(original, name)
                val uri = grant(context, original, name)
                val send = Intent(Intent.ACTION_SEND).setType(type)
                    .putExtra(Intent.EXTRA_STREAM, uri)
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                    .apply { clipData = ClipData.newRawUri(name, uri) }
                activity.runOnUiThread {
                    try {
                        activity.startActivity(Intent.createChooser(send, language.shareText("Поделиться книгой", "Share book", "Кітаппен бөлісу")))
                        reply.success(null)
                    } catch (_: Exception) {
                        reply.failure(PluginFailure("Share", language.shareText("Не удалось открыть меню Android", "Could not open the Android share menu", "Android бөлісу мәзірін ашу мүмкін болмады")))
                    }
                }
            } catch (_: Exception) {
                reply.failure(PluginFailure("Share", language.shareText("Не удалось подготовить файл книги", "Could not prepare the book file", "Кітап файлын дайындау мүмкін болмады")))
            }
        }.start()
    }

    private fun original(context: Context, path: String): File {
        val file = File(path).canonicalFile
        val archives = File(context.cacheDir, "libreshelf-book-share-zip").canonicalFile
        if (file.parentFile == archives && archivePattern.matches(file.name) && file.isFile) return file
        val root = File(context.filesDir, "LibreShelf/offline").canonicalFile
        val profile = file.parentFile
        require(profile != null && profile.parentFile == root && profilePattern.matches(profile.name) &&
            originalPattern.matches(file.name) && file.isFile)
        return file
    }

    @Synchronized
    private fun grant(context: Context, original: File, name: String): Uri {
        require(name.isNotBlank() && name.length <= 240 && name.none { it < ' ' || it == '/' || it == '\\' })
        val root = grants(context)
        check(root.isDirectory || root.mkdirs())
        val cutoff = System.currentTimeMillis() - lifetime
        root.listFiles().orEmpty().sortedByDescending { it.lastModified() }.forEachIndexed { i, file ->
            if (i >= 31 || file.lastModified() < cutoff) file.delete()
        }
        val token = UUID.randomUUID().toString()
        // Запись в закрытом кэше сохраняет доступ при перезапуске процесса. Оригинал остаётся в библиотеке.
        File(root, token).writeText(JSONObject().put("path", original.path).put("name", name).toString())
        return Uri.Builder().scheme("content").authority(authority(context)).appendPath(token).appendPath(name).build()
    }

    fun resolve(context: Context, uri: Uri): File? = runCatching {
        val parts = uri.pathSegments
        if (uri.scheme != "content" || uri.authority != authority(context) || uri.query != null ||
            uri.fragment != null || parts.size != 2 || !tokenPattern.matches(parts[0])) return null
        val file = File(grants(context), parts[0])
        if (file.lastModified() < System.currentTimeMillis() - lifetime) return null
        val data = JSONObject(file.readText())
        if (parts[1] != data.getString("name")) return null
        original(context, data.getString("path"))
    }.getOrNull()

    fun mime(file: File, name: String): String = when (file.extension) {
        "cbr" -> "application/vnd.comicbook-rar"
        "cbz" -> "application/vnd.comicbook+zip"
        "zip" -> "application/zip"
        "epub" -> "application/epub+zip"
        "fb2" -> if (name.endsWith(".zip", ignoreCase = true)) "application/zip" else "application/x-fictionbook+xml"
        "pdf" -> "application/pdf"
        "txt" -> "text/plain"
        else -> "application/octet-stream"
    }
}

class LibreShelfBookShareProvider : ContentProvider() {
    override fun onCreate() = true

    override fun getType(uri: Uri): String? =
        BookSharing.resolve(requireNotNull(context), uri)?.let { BookSharing.mime(it, uri.lastPathSegment.orEmpty()) }

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        if (mode != "r") throw FileNotFoundException()
        val original = BookSharing.resolve(requireNotNull(context), uri) ?: throw FileNotFoundException()
        return ParcelFileDescriptor.open(original, ParcelFileDescriptor.MODE_READ_ONLY)
    }

    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, selectionArgs: Array<out String>?, sortOrder: String?): Cursor? {
        val original = BookSharing.resolve(requireNotNull(context), uri) ?: return null
        val columns = (projection?.toList() ?: listOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE))
            .filter { it == OpenableColumns.DISPLAY_NAME || it == OpenableColumns.SIZE }
        return MatrixCursor(columns.toTypedArray()).apply {
            addRow(columns.map { if (it == OpenableColumns.SIZE) original.length() else uri.lastPathSegment })
        }
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri? = throw UnsupportedOperationException()
    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int = throw UnsupportedOperationException()
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int = throw UnsupportedOperationException()
}
