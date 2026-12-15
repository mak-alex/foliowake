package libreshelf_android.internal.djvuandroid

import dev.mygo.PluginHost
import java.io.File

fun makeDecoder(): Decoder = InstalledDecoder()

private class InstalledDecoder : Decoder {
    override fun program(): String =
        File(PluginHost.context.applicationInfo.nativeLibraryDir, "libfoliowake_djvu.so")
            .takeIf { it.isFile && it.canExecute() }?.absolutePath.orEmpty()
}
