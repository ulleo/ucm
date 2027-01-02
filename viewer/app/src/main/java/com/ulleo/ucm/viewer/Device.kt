package com.ulleo.ucm.viewer

import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import androidx.core.content.FileProvider
import com.ulleo.ucm.viewer.shelf.ShelfCache
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonObject
import java.io.File
import java.security.KeyStore
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.UUID
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal sealed interface SavedComputer {
    val primaryAddress: Endpoint
    val backupAddress: Endpoint?
    val useBackup: Boolean
    val root: ByteArray
    val computerName: String
    val address get() = if (useBackup) checkNotNull(backupAddress) else primaryAddress
    fun matches(computer: Computer) = root.contentEquals(computer.root.encoded)

    fun encode() = when (this) {
        is Login -> protocol.encodeToString(this)
        is RememberedComputer -> protocol.encodeToString(this)
    }

    companion object {
        fun decode(text: String): SavedComputer {
            // 原登录记录沿用原格式，失效后只保留地址和已核对的公开身份。
            val data = protocol.parseToJsonElement(text).jsonObject
            return if ("token" in data) protocol.decodeFromJsonElement<Login>(data)
                else protocol.decodeFromJsonElement<RememberedComputer>(data)
        }
    }
}

@Serializable
internal data class RememberedComputer(
    override val primaryAddress: Endpoint,
    override val backupAddress: Endpoint?,
    override val useBackup: Boolean,
    override val root: ByteArray,
    override val computerName: String,
) : SavedComputer {
    suspend fun probeBackup(at: Endpoint): Computer {
        val peer = probeForwarded(at, primaryAddress)
        if (at != backupAddress && !matches(peer)) throw ViewerFailure("identity", identityHint)
        return peer
    }
}

@Serializable
internal data class Login(
    @SerialName("address") override val primaryAddress: Endpoint,
    override val root: ByteArray,
    val token: String,
    val session: Session,
    val cacheSlot: String = UUID.randomUUID().toString(),
    override val backupAddress: Endpoint? = null,
    override val useBackup: Boolean = false,
) : SavedComputer {
    override val computerName get() = session.computerName
    fun expired() = RememberedComputer(primaryAddress, backupAddress, useBackup, root, computerName)

    fun primary(at: Endpoint = primaryAddress) = copy(
        primaryAddress = at, backupAddress = backupAddress?.takeUnless { it == at }, useBackup = false,
    )

    fun backup(at: Endpoint): Login {
        at.requireIpv4("备用")
        if (at == primaryAddress) throw ViewerFailure("invalid", "备用地址和端口与原地址相同")
        return copy(backupAddress = at, useBackup = true)
    }

    fun computer(): Computer {
        val cert = CertificateFactory.getInstance("X.509").generateCertificate(root.inputStream())
        return Computer(address, cert as X509Certificate, primaryAddress)
    }

    override fun toString() = "Login(已隐藏)"
}

internal fun Computer.newLogin(token: String, session: Session): Login {
    val saved = Login(primaryAddress, root.encoded, token, session)
    return if (address == primaryAddress) saved else saved.backup(address)
}

// 未获局域网权限时不会启动登录恢复。仅在确认删除后读取本地记录，
// 不恢复会话。损坏的记录仍允许删除，但不能猜测它属于哪次授权。
internal fun forgetStoredLogin(
    loaded: SavedComputer?, restore: () -> SavedComputer?, forget: () -> Unit,
): Login? {
    val previous = loaded ?: try { restore() } catch (_: Exception) { null }
    forget()
    return previous as? Login
}

internal class Device(private val context: Context) {
    private val loginFile = AtomicFile(File(context.noBackupFilesDir, "login"))
    private val alias = "viewer-login"
    private val store get() = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    private fun key(): SecretKey {
        (store.getKey(alias, null) as? SecretKey)?.let { return it }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        val spec = KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .build()
        generator.init(spec)
        return generator.generateKey()
    }

    private fun write(record: SavedComputer) {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val bytes = cipher.doFinal(record.encode().encodeToByteArray())
        val stream = loginFile.startWrite()
        try {
            stream.write(cipher.iv)
            stream.write(bytes)
            loginFile.finishWrite(stream)
        } catch (e: Exception) {
            loginFile.failWrite(stream)
            throw e
        }
    }

    fun save(login: Login, previous: Login? = null) {
        write(login)
        if (previous != null && previous.cacheSlot != login.cacheSlot) ShelfCache.forget(cache(previous))
    }

    fun expire(remembered: RememberedComputer) {
        try {
            write(remembered)
        } catch (e: Exception) {
            // 写入地址失败也不能让下次启动恢复已撤销的登录。
            loginFile.delete()
            store.deleteEntry(alias)
            throw e
        } finally {
            clearCache()
        }
    }

    fun hasSavedComputer() = loginFile.baseFile.exists()

    fun restore(): SavedComputer? {
        if (!hasSavedComputer()) return null
        val body = loginFile.readFully()
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, body, 0, 12))
        return SavedComputer.decode(cipher.doFinal(body, 12, body.size - 12).decodeToString())
    }

    fun cache(login: Login) = File(context.cacheDir, "shelf/${login.cacheSlot}")

    private fun clearCache() {
        ShelfCache.forget(File(context.cacheDir, "shelf"))
        File(context.cacheDir, "installer").deleteRecursively()
    }

    fun deleteLogin() {
        loginFile.delete()
        if (hasSavedComputer()) throw ViewerFailure("storage", "未能删除本机连接配置，请重试")
    }

    fun clearLoginData() {
        clearCache()
        store.deleteEntry(alias)
    }

    private fun PackageInfo.identity(): PackageIdentity {
        val signers = signingInfo?.apkContentsSigners.orEmpty().map { it.toCharsString() }.toSet()
        return PackageIdentity(packageName, longVersionCode, versionName.orEmpty(), signers)
    }

    // A successful replacement terminates the old process before its result
    // callback can delete the APK. A newer or partial download may still be in use.
    @Suppress("DEPRECATION")
    fun removeInstalledUpdates() {
        val directory = File(context.cacheDir, "installer")
        for (file in directory.listFiles().orEmpty()) {
            if (!file.isFile || !file.name.startsWith("viewer-") || file.extension != "apk") continue
            val apk = runCatching { context.packageManager.getPackageArchiveInfo(file.path, 0)?.identity() }
                .getOrNull() ?: continue
            if (apk.applicationId == context.packageName && apk.versionCode <= BuildConfig.VERSION_CODE) file.delete()
        }
    }

    @Suppress("DEPRECATION")
    suspend fun download(connection: Connection, token: String, update: Update): File {
        val directory = File(context.cacheDir, "installer").apply { mkdirs() }
        val apk = File.createTempFile("viewer-", ".apk", directory)
        val flags = PackageManager.GET_SIGNING_CERTIFICATES
        val installed = context.packageManager.getPackageInfo(context.packageName, flags).identity()
        connection.download(token, update, apk, installed) {
            context.packageManager.getPackageArchiveInfo(it.absolutePath, flags)?.identity()
        }
        return apk
    }

    fun install(file: File): Intent {
        val uri = FileProvider.getUriForFile(context, "${context.packageName}.updates", file)
        return Intent(Intent.ACTION_VIEW)
            .setDataAndType(uri, "application/vnd.android.package-archive")
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    }
}
