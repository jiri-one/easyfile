package one.jiri.easyfile

import android.content.Context
import android.content.pm.FeatureInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.content.pm.PackageManager.NameNotFoundException
import java.io.File
import java.io.IOException

internal const val APK_FLAGS = PackageManager.GET_SIGNING_CERTIFICATES or PackageManager.GET_CONFIGURATIONS

internal data class Apk(
    val offer: Offer,
    val name: String = "",
    val watch: Boolean = false,
    val version: Long = 0,
    val ours: Boolean = false,
) {
    fun replaces(other: Apk) =
        name == other.name && offer.obstacle == null && compareValuesBy(this, other, Apk::watch, Apk::version) > 0
}

internal fun Context.readApk(file: File, next: PackageInfo?): Apk? {
    if (!file.isFile) return null
    if (next == null) return Apk(Offer(file.path, file.name, obstacle = Obstacle.UNREADABLE))
    val (old, installer) = try {
        packageManager.getPackageInfo(next.packageName, APK_FLAGS) to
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
    return Apk(offer, next.packageName, next.needsWatch(), next.longVersionCode, ours = installer == packageName)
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
