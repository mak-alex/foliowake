package dev.mygo

import android.accounts.AccountManager
import android.app.Activity
import android.app.AlertDialog
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.database.Cursor
import android.database.MatrixCursor
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import android.os.Build
import android.os.ParcelFileDescriptor
import android.provider.OpenableColumns
import android.provider.Settings
import android.text.InputType
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.widget.EditText
import android.widget.FrameLayout
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.LifecycleOwner
import org.json.JSONObject
import org.json.JSONArray
import java.io.File
import java.io.FileNotFoundException
import java.net.Inet4Address

private const val APK_TYPE = "application/vnd.android.package-archive"

internal fun String.shareText(ru: String, en: String, kk: String): String = when (this) {
    "en" -> en
    "kk" -> kk
    else -> ru
}

@Suppress("DEPRECATION")
class LibreShelfPlatformPlugin : MyGoPlugin {
    private var addressDialog: AlertDialog? = null
    private var addressFinish: (() -> Unit)? = null
    private var addressEditID = 0L

    private val signatureFlags: Int
        get() = if (Build.VERSION.SDK_INT >= 28) PackageManager.GET_SIGNING_CERTIFICATES else PackageManager.GET_SIGNATURES

    private fun version(info: PackageInfo): Long = if (Build.VERSION.SDK_INT >= 28) info.longVersionCode else info.versionCode.toLong()

    private fun signers(info: PackageInfo) = if (Build.VERSION.SDK_INT >= 28) info.signingInfo?.apkContentsSigners else info.signatures

    private fun editServerAddress(args: JSONObject, reply: PluginReply) {
        val language = args.optString("ui_language")
        val activity = PluginHost.activity ?: return reply.failure(PluginFailure("AddressEditor", language.shareText("Откройте Foliowake", "Open Foliowake", "Foliowake қолданбасын ашыңыз")))
        val editID = args.optLong("id")
        if (editID <= addressEditID) return reply.success(JSONObject().put("accepted", false))
        addressEditID = editID
        val previous = addressDialog
        addressFinish?.invoke()
        previous?.let { runCatching { it.dismiss() } }
        val submit = args.optBoolean("submit")
        val edit = EditText(activity).apply {
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            setSingleLine(true)
            imeOptions = if (submit) EditorInfo.IME_ACTION_GO else EditorInfo.IME_ACTION_DONE
            hint = args.optString("hint")
            setText(args.optString("address"))
            setSelection(length())
            isSaveEnabled = false
            if (Build.VERSION.SDK_INT >= 26) importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
        }
        val content = FrameLayout(activity).apply {
            val padding = (24 * resources.displayMetrics.density).toInt()
            setPadding(padding, 0, padding, 0)
            addView(edit, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT))
        }
        var result = JSONObject().put("accepted", false)
        val dialog = AlertDialog.Builder(activity)
            .setTitle(args.optString("title"))
            .setView(content)
            .setNegativeButton(language.shareText("Отмена", "Cancel", "Бас тарту"), null)
            .setPositiveButton(language.shareText("Готово", "Done", "Дайын")) { _, _ ->
                result = JSONObject().put("accepted", true).put("submitted", false).put("address", edit.text.toString())
            }.create()
        edit.setOnEditorActionListener { _, action, event ->
            if (action == EditorInfo.IME_ACTION_GO || action == EditorInfo.IME_ACTION_DONE ||
                event?.let { it.keyCode == KeyEvent.KEYCODE_ENTER && it.action == KeyEvent.ACTION_DOWN } == true) {
                result = JSONObject().put("accepted", true).put("submitted", submit).put("address", edit.text.toString())
                dialog.dismiss()
                true
            } else false
        }
        val lifecycle = (activity as? LifecycleOwner)?.lifecycle
        lateinit var observer: LifecycleEventObserver
        var completed = false
        fun finish() {
            if (completed) return
            completed = true
            if (addressDialog === dialog) {
                addressDialog = null
                addressFinish = null
            }
            lifecycle?.removeObserver(observer)
            reply.success(result)
        }
        observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_DESTROY) {
                finish()
                dialog.dismiss()
            }
        }
        dialog.setOnDismissListener { finish() }
        // Android can remove the old Activity's dialog window without delivering OnDismiss.
        edit.addOnAttachStateChangeListener(object : View.OnAttachStateChangeListener {
            override fun onViewAttachedToWindow(view: View) = Unit
            override fun onViewDetachedFromWindow(view: View) = finish()
        })
        lifecycle?.addObserver(observer)
        edit.requestFocus()
        dialog.window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE)
        addressDialog = dialog
        addressFinish = ::finish
        try {
            dialog.show()
        } catch (error: Exception) {
            if (addressDialog === dialog) {
                addressDialog = null
                addressFinish = null
            }
            lifecycle?.removeObserver(observer)
            throw error
        }
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val context = PluginHost.context
        when (method) {
            "version" -> reply.success(version(context.packageManager.getPackageInfo(context.packageName, 0)))
            "exitHistory" -> CrashDiagnostics.history(context, reply)
            "recordRendererExit" -> CrashDiagnostics.recordRendererExit(context, args.optString("detail"), reply)
            "noBackupPath" -> reply.success(context.noBackupFilesDir.absolutePath)
            // В ряде прошивок ONYX BOOX декодер Opus сообщает о воспроизведении, не выдавая звук.
            "useCompatibleAudio" -> reply.success(
                "onyx".equals(Build.MANUFACTURER, ignoreCase = true) ||
                    "boox".equals(Build.MANUFACTURER, ignoreCase = true) ||
                    "onyx".equals(Build.BRAND, ignoreCase = true) ||
                    "boox".equals(Build.BRAND, ignoreCase = true)
            )
            "lanPrefixes" -> try {
                val manager = context.getSystemService(ConnectivityManager::class.java) ?: return reply.success(JSONArray())
                val prefixes = JSONArray()
                manager.allNetworks.asSequence().flatMap { network ->
                    val capabilities = manager.getNetworkCapabilities(network)
                    if (capabilities == null || !(capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) ||
                                capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) ||
                        capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) {
                        emptySequence()
                    } else {
                        manager.getLinkProperties(network)?.linkAddresses.orEmpty().asSequence()
                    }
                }.filter { it.address is Inet4Address }.take(16).forEach { prefix ->
                    prefixes.put("${prefix.address.hostAddress}/${prefix.prefixLength}")
                }
                reply.success(prefixes)
            } catch (_: SecurityException) {
                reply.success(JSONArray())
            }
            "email" -> try {
                val intent = AccountManager.newChooseAccountIntent(null, null, arrayOf("com.google"), null, null, null, null)
                PluginHost.startForResult(intent) { result, data ->
                    val name = if (result == Activity.RESULT_OK) data?.getStringExtra(AccountManager.KEY_ACCOUNT_NAME) else null
                    reply.success(name?.takeIf { it.contains('@') } ?: "")
                }
            } catch (_: Exception) {
                reply.failure(PluginFailure("AccountChooser", "Почту можно ввести вручную"))
            }
            "shareURL", "shareDeviceInvitation" -> {
                val language = args.optString("ui_language")
                val activity = PluginHost.activity ?: return reply.failure(PluginFailure("Share", language.shareText("Откройте LibreShelf, чтобы поделиться ссылкой", "Open Foliowake to share a link", "Сілтемемен бөлісу үшін Foliowake қолданбасын ашыңыз")))
                val address = args.optString("url")
                val uri = Uri.parse(address)
                val appSite = address == "https://mak-alex.github.io/foliowake/?lang=auto"
                val publicLink = appSite || (address.length <= 240 && (uri.scheme == "http" || uri.scheme == "https") &&
                    uri.host != null && uri.userInfo == null && uri.encodedFragment == null &&
                    (uri.encodedPath == "/downloads/libreshelf.apk" && uri.encodedQuery == null ||
                        uri.encodedPath == "/" && uri.encodedQuery?.matches(Regex("book=[0-9a-f]{32}")) == true))
                val text = if (method == "shareDeviceInvitation") {
                    val apk = args.optString("apk")
                    val download = Uri.parse(apk)
                    val webPage = uri.scheme == "http" && uri.host != null && uri.userInfo == null &&
                        uri.encodedPath == "/connect/device" && uri.encodedQuery == null && uri.encodedFragment != null
                    val payload = if (webPage) Uri.parse("libreshelf://device?${uri.encodedFragment}") else uri
                    val invitation = address.length <= 320 && payload.scheme == "libreshelf" && payload.encodedAuthority == "device" &&
                        payload.encodedPath.isNullOrEmpty() && payload.encodedFragment == null && payload.queryParameterNames == setOf("invite", "pin", "server")
                    val installer = apk.length <= 240 && (download.scheme == "http" || download.scheme == "https") &&
                        download.host != null && download.userInfo == null && download.encodedPath == "/downloads/libreshelf.apk" &&
                        download.encodedQuery == null && download.encodedFragment == null
                    if (!invitation || apk.isNotEmpty() && !installer) return reply.failure(PluginFailure("Share", language.shareText("Приглашение имеет неверный формат", "The invitation has an invalid format", "Шақыру пішімі жарамсыз")))
                    val install = if (apk.isEmpty()) "" else language.shareText("Скачать LibreShelf для Android", "Download Foliowake for Android", "Android жүйесіне Foliowake жүктеп алу") + "\n$apk\n\n"
                    if (webPage) {
                        val server = Uri.parse(payload.getQueryParameter("server").orEmpty())
                        if (server.scheme != "https" || server.host != uri.host || server.userInfo != null) {
                            return reply.failure(PluginFailure("Share", language.shareText("Адрес приглашения не совпадает с домашним сервером", "The invitation does not match the home server", "Шақыру үй серверіне сәйкес келмейді")))
                        }
                        language.shareText("Приглашение LibreShelf для одного устройства. Откройте ссылку в той же сети Wi-Fi.", "Foliowake invitation for one device. Open the link on the same Wi-Fi network.", "Бір құрылғыға арналған Foliowake шақыруы. Сілтемені сол Wi-Fi желісінде ашыңыз.") + "\n$address"
                    } else {
                        install + language.shareText("Приглашение LibreShelf для одного устройства. После установки откройте ссылку или вставьте её в поле «Адрес сервера или ссылка». Для подключения нужна та же сеть Wi-Fi.", "Foliowake invitation for one device. After installation, open the link or paste it into the Server address or link field. Connect to the same Wi-Fi network.", "Бір құрылғыға арналған Foliowake шақыруы. Орнатқаннан кейін сілтемені ашыңыз немесе «Сервер мекенжайы немесе сілтеме» өрісіне қойыңыз. Сол Wi-Fi желісіне қосылыңыз.") + "\n$address"
                    }
                } else {
                    if (!publicLink) return reply.failure(PluginFailure("Share", language.shareText("Ссылка LibreShelf имеет неверный формат", "The Foliowake link has an invalid format", "Foliowake сілтемесінің пішімі жарамсыз")))
                    address
                }
                activity.runOnUiThread {
                    try {
                        val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text)
                        activity.startActivity(Intent.createChooser(send, language.shareText("Поделиться ссылкой", "Share link", "Сілтемемен бөлісу")))
                        reply.success(null)
                    } catch (_: Exception) {
                        reply.failure(PluginFailure("Share", language.shareText("Не удалось открыть меню Android", "Could not open the Android share menu", "Android бөлісу мәзірін ашу мүмкін болмады")))
                    }
                }
            }
            "editServerAddress" -> editServerAddress(args, reply)
            "shareBookFile" -> BookSharing.share(args, reply)
            "install" -> {
                val activity = PluginHost.activity
                if (activity == null) {
                    reply.failure(PluginFailure("Install", "Откройте LibreShelf для установки обновления"))
                    return
                }
                Thread {
                    try {
                        val apk = File(args.getString("path")).canonicalFile
                        val privateRoot = File(context.applicationInfo.dataDir).canonicalPath + File.separator
                        require(apk.path.startsWith(privateRoot) && apk.name == "verified-update.apk" && apk.isFile)
                        val manager = context.packageManager
                        val installed = manager.getPackageInfo(context.packageName, signatureFlags)
                        val incoming = manager.getPackageArchiveInfo(apk.path, signatureFlags) ?: error("Установщик повреждён")
                        check(incoming.packageName == installed.packageName && version(incoming) > version(installed)) { "Не найдена более новая сборка LibreShelf" }
                        val trusted = signers(installed)?.toSet().orEmpty()
                        check(trusted.isNotEmpty() && trusted == signers(incoming)?.toSet()) { "Подпись обновления отличается от подписи приложения" }
                        activity.runOnUiThread {
                            try {
                                if (!manager.canRequestPackageInstalls()) {
                                    activity.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}")))
                                    reply.failure(PluginFailure("Permission", "Разрешите установку для LibreShelf, затем снова выберите обновление"))
                                    return@runOnUiThread
                                }
                                LibreShelfUpdateProvider.apk = apk
                                val uri = Uri.parse("content://${context.packageName}.update/libreshelf.apk")
                                activity.startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(uri, APK_TYPE).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION))
                                reply.success(null)
                            } catch (error: Exception) {
                                reply.failure(PluginFailure("Install", error.message ?: "Установщик Android недоступен"))
                            }
                        }
                    } catch (error: Exception) {
                        reply.failure(PluginFailure("Install", error.message ?: "Не удалось проверить обновление"))
                    }
                }.start()
            }
            else -> reply.failure(PluginFailure("NoMethod", "Неизвестная операция Android"))
        }
    }
}

class LibreShelfUpdateProvider : ContentProvider() {
    companion object { @Volatile internal var apk: File? = null }

    override fun onCreate() = true
    override fun getType(uri: Uri) = APK_TYPE
    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        if (uri.path != "/libreshelf.apk" || mode != "r") throw FileNotFoundException()
        return ParcelFileDescriptor.open(apk ?: throw FileNotFoundException(), ParcelFileDescriptor.MODE_READ_ONLY)
    }
    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, selectionArgs: Array<out String>?, sortOrder: String?): Cursor? {
        val file = apk ?: return null
        if (uri.path != "/libreshelf.apk") return null
        val columns = (projection?.toList() ?: listOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE))
            .filter { it == OpenableColumns.DISPLAY_NAME || it == OpenableColumns.SIZE }
        return MatrixCursor(columns.toTypedArray()).apply {
            addRow(columns.map { if (it == OpenableColumns.SIZE) file.length() else "LibreShelf.apk" })
        }
    }
    override fun insert(uri: Uri, values: ContentValues?): Uri? = throw UnsupportedOperationException()
    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int = throw UnsupportedOperationException()
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int = throw UnsupportedOperationException()
}
