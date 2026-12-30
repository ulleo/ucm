package com.ulleo.ucm.viewer

import kotlinx.serialization.Serializable
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest

@Serializable
data class Update(
    val applicationId: String,
    val versionCode: Long,
    val versionName: String,
    val preview: Boolean,
    val notes: String,
    val size: Long,
    val sha256: String,
    val connectionMin: Int,
    val connectionMax: Int,
    val readingMin: Int,
    val readingMax: Int,
)

data class PackageIdentity(
    val applicationId: String,
    val versionCode: Long,
    val versionName: String,
    val signers: Set<String>,
)

suspend fun Connection.update(token: String): Update = request("update/info", "{}", token) {
    protocol.decodeFromString<Update>(it.body!!.readBounded(65536).decodeToString())
}

internal suspend fun Connection.newerUpdate(token: String): Update? {
    val info = update(token)
    if (info.applicationId != BuildConfig.APPLICATION_ID) invalid()
    return info.takeIf { it.versionCode > BuildConfig.VERSION_CODE }
}

internal fun versionChannel(name: String, preview: Boolean = "preview" in name) = when {
    "-dev+" in name -> "试用版"
    "dev" in name -> "开发版"
    preview -> "预览版"
    else -> "正式版"
}

internal val Update.channel get() = versionChannel(versionName, preview)
internal val Update.notice get() = "可更新至$channel $versionName\n$notes"

private fun verify(value: Boolean) {
    if (!value) throw ViewerFailure("verification", "安装包校验失败，请重新检查更新")
}

suspend fun Connection.download(
    token: String,
    update: Update,
    file: File,
    installed: PackageIdentity,
    inspect: (File) -> PackageIdentity?,
) {
    var success = false
    try {
        verify(update.applicationId == installed.applicationId && update.versionCode > installed.versionCode)
        verify(update.size in 1..(256L shl 20) && installed.signers.isNotEmpty())
        val body = JSONObject().put("versionCode", update.versionCode).toString()
        request("update/apk", body, token) { response ->
            val digest = MessageDigest.getInstance("SHA-256")
            val input = response.body!!.byteStream()
            file.outputStream().use { output ->
                val buffer = ByteArray(65536)
                var size = 0L
                while (true) {
                    val count = input.read(buffer)
                    if (count == -1) break
                    size += count
                    verify(size <= update.size)
                    digest.update(buffer, 0, count)
                    output.write(buffer, 0, count)
                }
                verify(size == update.size && digest.digest().toHexString() == update.sha256)
            }
            verify(inspect(file) == installed.copy(versionCode = update.versionCode, versionName = update.versionName))
        }
        success = true
    } finally {
        if (!success) file.delete()
    }
}
