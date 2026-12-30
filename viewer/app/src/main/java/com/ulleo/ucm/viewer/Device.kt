package com.ulleo.ucm.viewer

import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import androidx.core.content.FileProvider
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import java.io.File
import java.security.KeyStore
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.UUID
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

@Serializable
internal data class Login(
    @SerialName("address") val primaryAddress: Endpoint,
    val root: ByteArray,
    val token: String,
    val session: Session,
    val cacheSlot: String = UUID.randomUUID().toString(),
    val backupAddress: Endpoint? = null,
    val useBackup: Boolean = false,
) {
    val address get() = if (useBackup) checkNotNull(backupAddress) else primaryAddress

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

    fun save(login: Login) {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val bytes = cipher.doFinal(protocol.encodeToString(login).encodeToByteArray())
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

    fun restore(): Login? {
        if (!loginFile.baseFile.exists()) return null
        val body = loginFile.readFully()
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, body, 0, 12))
        return protocol.decodeFromString<Login>(cipher.doFinal(body, 12, body.size - 12).decodeToString())
    }

    fun cache(login: Login) = File(context.cacheDir, "shelf/${login.cacheSlot}")

    fun forget() {
        loginFile.delete()
        File(context.cacheDir, "shelf").deleteRecursively()
        File(context.cacheDir, "installer").deleteRecursively()
        store.deleteEntry(alias)
    }

    @Suppress("DEPRECATION")
    private fun PackageInfo.identity(): PackageIdentity {
        val signers = if (Build.VERSION.SDK_INT >= 28) signingInfo?.apkContentsSigners else signatures
        val code = if (Build.VERSION.SDK_INT >= 28) longVersionCode else versionCode.toLong()
        return PackageIdentity(packageName, code, versionName.orEmpty(), signers.orEmpty().map { it.toCharsString() }.toSet())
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
        val flags = if (Build.VERSION.SDK_INT >= 28) PackageManager.GET_SIGNING_CERTIFICATES else PackageManager.GET_SIGNATURES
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
