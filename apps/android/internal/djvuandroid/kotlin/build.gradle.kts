// The Kotlin of the native module djvuandroid: an Android library, which mygo
// build adds to the app's Gradle build. The build sets its SDK levels, Java
// and Kotlin, and its dependency on MyGo's host library (dev.mygo), which
// brings coroutines: add only what the implementation uses.
plugins {
    id("com.android.library")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "libreshelf_android.internal.djvuandroid"
    providers.environmentVariable("ANDROID_DJVU_LIBS").orNull?.let {
        sourceSets.getByName("main").apply {
            jniLibs.srcDir(it)
            assets.srcDir(file(it).resolveSibling("assets"))
        }
    }
}

dependencies {
}
