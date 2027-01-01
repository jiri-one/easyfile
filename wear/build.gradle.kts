import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    // Not applied: it only raises the Kotlin version built into AGP.
    alias(libs.plugins.kotlin.android) apply false
    alias(libs.plugins.compose.compiler)
    alias(libs.plugins.roborazzi)
}

val phone = file("../frontend/android")
val key = phone.resolve("key.properties").takeIf { it.isFile }?.let { file ->
    Properties().apply { file.inputStream().use { load(it) } }
}
val abis = listOf("armeabi-v7a", "x86_64")
val nativeLibraries = layout.buildDirectory.dir("generated/easyfile/jniLibs").get()

android {
    namespace = "one.jiri.easyfile"
    compileSdk = 37
    ndkVersion = "28.2.13676358"

    defaultConfig {
        applicationId = "one.jiri.easyfile"
        minSdk = 36
        targetSdk = 36
        versionCode = 1
        versionName = "0.1.0"
    }

    splits.abi {
        isEnable = true
        reset()
        include(*abis.toTypedArray())
    }

    if (key != null) {
        signingConfigs.create("release") {
            storeFile = phone.resolve(key.getProperty("storeFile"))
            storePassword = key.getProperty("storePassword")
            keyAlias = key.getProperty("keyAlias")
            keyPassword = key.getProperty("keyPassword")
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
            signingConfig = signingConfigs.findByName("release")
        }
    }

    sourceSets["main"].jniLibs.directories += nativeLibraries.asFile.path

    buildFeatures {
        compose = true
    }

    androidResources {
        localeFilters += listOf("en", "cs")
    }

    testOptions {
        unitTests.isIncludeAndroidResources = true
    }
}

val goTasks = abis.map { abi ->
    tasks.register<Exec>("buildGo_$abi") {
        val backend = file("../backend")
        val script = file("../scripts/android_backend.sh")
        val output = nativeLibraries.file("$abi/libeasyfile.so").asFile
        val ndk = androidComponents.sdkComponents.ndkDirectory
        inputs.files(script, fileTree(backend) {
            include("go.mod", "go.sum", "mobile/**", "internal/**")
            exclude("**/*_test.go")
        })
        inputs.property("ndk", android.ndkVersion)
        outputs.file(output)
        doFirst { environment("NDK", ndk.get().asFile.path) }
        commandLine(script, abi, output)
    }
}
tasks.configureEach {
    if (name.startsWith("merge") && name.endsWith("JniLibFolders")) dependsOn(goTasks)
}

dependencies {
    implementation(libs.activity.compose)
    implementation(libs.wear.compose.foundation)
    implementation(libs.wear.compose.material3)
    implementation(libs.wear.ongoing)
    implementation(libs.tiles)
    implementation(libs.protolayout.material3)

    testImplementation(libs.junit)
    testImplementation(libs.robolectric)
    testImplementation(libs.roborazzi)
    testImplementation(libs.compose.ui.test.junit4)
    testImplementation(libs.tiles.testing)
    debugImplementation(libs.compose.ui.test.manifest)
    // Only for tests, but as a test dependency its resources would be missing.
    debugImplementation(libs.tiles.renderer)
}
