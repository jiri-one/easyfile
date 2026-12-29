import java.util.Properties

plugins {
    id("com.android.application")
    id("dev.flutter.flutter-gradle-plugin")
}

val key = rootProject.file("key.properties").takeIf { it.isFile }?.let { file ->
    Properties().apply { file.inputStream().use { load(it) } }
}

val nativeLibraries = layout.buildDirectory.dir("generated/easyfile/jniLibs")

android {
    namespace = "one.jiri.easyfile"
    compileSdk = flutter.compileSdkVersion
    ndkVersion = "28.2.13676358"

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        applicationId = "one.jiri.easyfile"
        minSdk = 30
        targetSdk = flutter.targetSdkVersion
        versionCode = flutter.versionCode
        versionName = flutter.versionName
        if (project.findProperty("split-per-abi") != "true") {
            ndk.abiFilters += setOf("arm64-v8a", "x86_64")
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
val goTasks = listOf(
    Triple("arm64-v8a", "arm64", "aarch64"),
    Triple("x86_64", "amd64", "x86_64"),
).map { (abi, arch, triple) ->
    tasks.register<Exec>("buildGo_$arch") {
        val output = nativeLibraries.get().file("$abi/libeasyfile.so").asFile
        inputs.files(fileTree(backend) {
            include("go.mod", "go.sum", "mobile/**", "internal/**")
            exclude("**/*_test.go")
        })
        inputs.property("ndk", android.ndkVersion!!)
        outputs.file(output)
        workingDir(backend)
        environment("CGO_ENABLED", "1")
        environment("GOOS", "android")
        environment("GOARCH", arch)
        doFirst {
            val bin = ndk.get().dir("toolchains/llvm/prebuilt/linux-x86_64/bin")
            environment("CC", bin.file("$triple-linux-android30-clang").asFile.absolutePath)
            output.parentFile.mkdirs()
        }
        commandLine(
            "go", "build", "-buildmode=c-shared", "-mod=readonly", "-trimpath",
            "-buildvcs=false", "-ldflags=-s -w -extldflags=-Wl,-z,max-page-size=16384",
            "-o", output, "./mobile",
        )
    }
}

goTasks.last().configure { mustRunAfter(goTasks.first()) }
tasks.configureEach {
    if (name.startsWith("merge") && name.endsWith("JniLibFolders")) dependsOn(goTasks)
}
