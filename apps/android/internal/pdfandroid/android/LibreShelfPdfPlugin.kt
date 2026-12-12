package dev.mygo

import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.pdf.PdfRenderer
import android.os.ParcelFileDescriptor
import android.os.Build
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import kotlin.math.ceil
import kotlin.math.min
import kotlin.math.sqrt

class LibreShelfPdfPlugin : MyGoPlugin {
    private val worker = ThreadPoolExecutor(1, 1, 0, TimeUnit.MILLISECONDS, ArrayBlockingQueue(4))

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        if (method == "text_supported") {
            reply.success(Build.VERSION.SDK_INT >= 35)
            return
        }
        if (method !in setOf("pages", "render", "text")) {
            reply.failure(PluginFailure("NoMethod", "Неизвестная операция PDF"))
            return
        }
        try {
            worker.execute {
                try {
                    if (System.currentTimeMillis() >= args.getLong("deadline_millis")) {
                        reply.failure(PluginFailure("Deadline", "Истекло время обработки PDF"))
                        return@execute
                    }
                    val source = privateFile(args.getString("path"))
                    val result = open(source) { pdf ->
                        when (method) {
                            "pages" -> pdf.pageCount
                            "text" -> textPages(pdf, args)
                            else -> {
                                render(pdf, source, args)
                                null
                            }
                        }
                    }
                    reply.success(result)
                } catch (error: Exception) {
                    reply.failure(PluginFailure("PDF", error.message ?: "Не удалось обработать PDF"))
                } catch (_: OutOfMemoryError) {
                    reply.failure(PluginFailure("Limit", "Недостаточно памяти для отображения страницы PDF"))
                }
            }
        } catch (_: RejectedExecutionException) {
            reply.failure(PluginFailure("Busy", "Очередь отображения PDF занята"))
        }
    }

    private fun privateFile(path: String): File {
        val root = File(PluginHost.context.applicationInfo.dataDir).canonicalPath + File.separator
        val file = File(path).canonicalFile
        require(file.path.startsWith(root) && file.isFile) { "Файл отсутствует в хранилище приложения" }
        return file
    }

    private fun <T> open(file: File, action: (PdfRenderer) -> T): T {
        val fd = ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
        val renderer = try {
            PdfRenderer(fd)
        } catch (error: Throwable) {
            fd.close()
            throw error
        }
        return renderer.use(action)
    }

    private fun textPages(pdf: PdfRenderer, args: JSONObject): JSONArray {
        check(Build.VERSION.SDK_INT >= 35) { "Текстовый слой требует Android 15" }
        val first = args.getInt("page") - 1
        val count = args.optInt("count", 1)
        val deadline = args.getLong("deadline_millis")
        require(first in 0 until pdf.pageCount && count in 1..8)
        val pages = JSONArray()
        for (index in first until min(pdf.pageCount, first + count)) {
            check(System.currentTimeMillis() < deadline) { "Истекло время извлечения текста PDF" }
            pdf.openPage(index).use { page ->
                val blocks = JSONArray()
                val words = JSONArray()
                var length = 0
                for (content in page.textContents) {
                    val text = content.text.trim()
                    if (text.isEmpty()) continue
                    length += text.length
                    check(length <= 128_000) { "Текст страницы превышает допустимый объём" }
                    val block = blocks.length()
                    blocks.put(text)
                    if (count != 1) continue
                    // Рамка из нескольких строк не подходит для пословного выделения.
                    val bounds = content.bounds.singleOrNull() ?: continue
                    if (bounds.left >= bounds.right || bounds.top >= bounds.bottom) continue
                    words.put(JSONObject().put("text", text).put("x_min", bounds.left.toDouble())
                        .put("x_max", bounds.right.toDouble()).put("y_min", bounds.top.toDouble())
                        .put("y_max", bounds.bottom.toDouble()).put("block", block).put("offset", 0))
                }
                pages.put(JSONObject().put("page", index + 1).put("chapter", index).put("width", page.width)
                    .put("height", page.height).put("blocks", blocks).put("words", words))
            }
        }
        return pages
    }

    private fun render(pdf: PdfRenderer, source: File, args: JSONObject) {
        val index = args.getInt("page") - 1
        require(index in 0 until pdf.pageCount) { "Страница PDF отсутствует" }
        val dpi = args.getInt("dpi")
        val maxBytes = args.getLong("max_bytes")
        require(dpi in 16..600 && maxBytes > 0) { "Пределы страницы PDF недопустимы" }
        val output = privateFile(args.getString("output"))
        require(output != source && output.name.startsWith(".page-android-")) { "Недопустимый временный файл PDF" }
        // Файл открывается без CREATE, чтобы отменённый запрос не оставил изображение в кэше.
        val fd = ParcelFileDescriptor.open(output, ParcelFileDescriptor.MODE_WRITE_ONLY or ParcelFileDescriptor.MODE_TRUNCATE)
        ParcelFileDescriptor.AutoCloseOutputStream(fd).use { stream ->
            pdf.openPage(index).use { page ->
                require(page.width > 0 && page.height > 0) { "Некорректные размеры страницы PDF" }
                val pixels = min(8_000_000.0, maxBytes / 5.0)
                val aspectLimit = sqrt(pixels / (page.width.toDouble() * page.height))
                val scale = min(dpi / 72.0, min(4096.0 / maxOf(page.width, page.height), aspectLimit))
                val width = ceil(page.width * scale).toInt().coerceIn(1, 4096)
                val height = ceil(page.height * scale).toInt().coerceIn(1, 4096)
                val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
                try {
                    bitmap.eraseColor(Color.WHITE)
                    page.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                    check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, stream)) { "Не удалось сохранить страницу PDF" }
                } finally {
                    bitmap.recycle()
                }
            }
        }
    }
}
