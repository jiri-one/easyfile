package one.jiri.easyfile

import android.content.Context
import android.content.pm.FeatureInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.content.pm.PackageManager.NameNotFoundException
import java.io.File
import java.io.IOException

internal data class Apk(val offer: Offer, val name: String = "", val ours: Boolean = false)

/** Null when the file is gone or is already installed. */
internal fun Context.readApk(file: File): Apk? {
    if (!file.isFile) return null
    val flags = PackageManager.GET_SIGNING_CERTIFICATES or PackageManager.GET_CONFIGURATIONS
    val next = packageManager.getPackageArchiveInfo(file.path, flags)
        ?: return Apk(Offer(file.path, file.name, obstacle = Obstacle.UNREADABLE))
    val (old, installer) = try {
        packageManager.getPackageInfo(next.packageName, flags) to
            packageManager.getInstallSourceInfo(next.packageName).installingPackageName
    } catch (_: NameNotFoundException) {
        null to null
    }
    if (old != null && file.sameAs(File(old.applicationInfo!!.sourceDir))) return null
    val obstacle = when {
        old != null && old.needsWatch() && !next.needsWatch() -> Obstacle.PHONE
        old != null && old.signers() != next.signers() -> Obstacle.SIGNATURE
        old != null && old.longVersionCode > next.longVersionCode -> Obstacle.OLDER
        !packageManager.canRequestPackageInstalls() -> Obstacle.PERMISSION
        else -> null
    }
    val info = next.applicationInfo!!.apply {
        sourceDir = file.path
        publicSourceDir = file.path
    }
    val offer = Offer(file.path, info.loadLabel(packageManager).toString(), next.version(), old?.version(), obstacle)
    return Apk(offer, next.packageName, ours = installer == packageName)
}

internal fun PackageInfo.version() = versionName ?: "$longVersionCode"

private fun PackageInfo.signers() = signingInfo?.apkContentsSigners?.toSet()

private fun PackageInfo.needsWatch() =
    reqFeatures?.any { it.name == PackageManager.FEATURE_WATCH && it.flags and FeatureInfo.FLAG_REQUIRED != 0 } == true

private fun File.sameAs(other: File): Boolean {
    if (length() != other.length()) return false
    try {
        inputStream().use { a ->
            other.inputStream().use { b ->
                while (true) {
                    val part = a.readNBytes(65536)
                    if (!part.contentEquals(b.readNBytes(65536))) return false
                    if (part.isEmpty()) return true
                }
            }
        }
    } catch (_: IOException) {
        return false
    }
}
