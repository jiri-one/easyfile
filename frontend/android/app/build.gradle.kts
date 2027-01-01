import java.util.Properties

plugins {
    id("com.android.application")
    id("dev.flutter.flutter-gradle-plugin")
}

val key = rootProject.file("key.properties").takeIf { it.isFile }?.let { file ->
    Properties().apply { file.inputStream().use { load(it) } }
}

val testApp = project.hasProperty("easyfileTestApp")
val nativeLibraries = layout.buildDirectory.dir("generated/easyfile/jniLibs")

android {
    namespace = "one.jiri.easyfile"
    compileSdk = flutter.compileSdkVersion
    ndkVersion = "28.2.13676358"

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures { buildConfig = true }

    defaultConfig {
        applicationId = "one.jiri.easyfile"
        buildConfigField("String", "STORAGE_ROOT", "\"\"")
        minSdk = 30
        targetSdk = flutter.targetSdkVersion
        versionCode = flutter.versionCode
        versionName = flutter.versionName
        if (project.findProperty("split-per-abi") != "true") {
            ndk.abiFilters += setOf("arm64-v8a", "x86_64")
        }
    }

    if (testApp) {
        buildTypes.getByName("debug") {
            applicationIdSuffix = ".e2e"
            buildConfigField("String", "STORAGE_ROOT", "\"/storage/emulated/0/EasyFileTest/e2e\"")
        }
    }

    sourceSets["main"].jniLibs.srcDir(nativeLibraries.get().asFile)

    if (key != null) {
        signingConfigs.create("release") {
            storeFile = rootProject.file(key.getProperty("storeFile"))
            storePassword = key.getProperty("storePassword")
            keyAlias = key.getProperty("keyAlias")
            keyPassword = key.getProperty("keyPassword")
        }
        buildTypes.getByName("release").signingConfig = signingConfigs.getByName("release")
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

flutter {
    source = "../.."
}

val backend = rootProject.file("../../backend")
val ndk = androidComponents.sdkComponents.ndkDirectory
val script = rootProject.file("../../scripts/android_backend.sh")
val goTasks = listOf("arm64-v8a", "x86_64").map { abi ->
    tasks.register<Exec>("buildGo_$abi") {
        val output = nativeLibraries.get().file("$abi/libeasyfile.so").asFile
        inputs.files(script, fileTree(backend) {
            include("go.mod", "go.sum", "mobile/**", "internal/**")
            exclude("**/*_test.go")
        })
        inputs.property("ndk", android.ndkVersion!!)
        inputs.property("testApp", testApp)
        outputs.file(output)
        doFirst { environment("NDK", ndk.get().asFile.path) }
        commandLine(script, abi, output, if (testApp) "-X main.listen=127.0.0.1:0" else "")
    }
}

goTasks.last().configure { mustRunAfter(goTasks.first()) }
tasks.configureEach {
    if (name.startsWith("merge") && name.endsWith("JniLibFolders")) dependsOn(goTasks)
}
