package com.ulleo.ucm.viewer.sync

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import com.ulleo.ucm.viewer.Login
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.protocol
import com.ulleo.ucm.viewer.readBounded
import com.ulleo.ucm.viewer.tls
import com.ulleo.ucm.viewer.trustOnly
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.encodeToStream
import okhttp3.Call
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okio.BufferedSink
import java.io.File
import java.io.IOException
import java.io.OutputStream
import java.net.InetAddress
import java.net.Proxy
import java.nio.file.Files
import java.nio.file.LinkOption
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

@Serializable
internal data class SyncSource(val scope: String, val workspace: String, val download: String, val empty: Boolean)

@Serializable
internal data class SyncMatch(
    val gid: String, val kind: String, val reason: String = "", val identity: String = "", val pages: Int = 0,
)

@Serializable
private data class Check(val batch: String, val scope: String, val gids: List<String>)

@Serializable
private data class Matches(val items: List<SyncMatch>)

@Serializable
private data class Preparation(val batch: String, val scope: String, val gid: String, val identity: String)

internal fun SyncClaim.previewBody(books: List<EhBook>) =
    Json.encodeToString(Check(batch, scope, books.map { it.gid }))

internal fun SyncClaim.prepareBody(book: EhBook) =
    Json.encodeToString(Preparation(batch, scope, book.gid, book.identity))

@Serializable
internal data class Prepared(val identity: String)

@Serializable
internal data class ExportDescriptor(val name: String, val bytes: Long, val sha256: String) {
    fun validate() {
        if (name.isBlank() || name.any { it == '/' || it == '\\' || it.isISOControl() } ||
            name.encodeToByteArray().size > 1_024) throw IOException("请检查手选导出库的文件名")
        if (bytes !in 1..maxExportBytes || sha256.length != 64 || sha256.any { it !in "0123456789abcdef" })
            throw SourceChanged("导出库信息无效，请重新选择")
    }
}

@Serializable
private data class Invitation(val scope: String, val batch: String, val export: ExportDescriptor, val items: List<Selection>)

// Keep phone paths, file fingerprints and the rest of the export off the wire.
@Serializable
private data class Selection(
    val gid: String, val kind: String, val identity: String, val title: String, val bytes: Long, val files: Int,
    val titleJpn: String? = null, val language: String? = null, val token: String? = null,
    val category: Int? = null, val tags: List<EhTag>? = null,
)

@Serializable
private data class Action(
    val batch: String,
    val clean: Boolean = false,
    val brief: Boolean = false,
    val failed: List<Failure> = emptyList(),
    val covers: Map<String, String> = emptyMap(),
)

@Serializable
private data class Failure(val gid: String, val reason: String)

@Serializable
internal data class SyncReport(
    val batch: String,
    val state: String,
    val reason: String = "",
    val dirty: Boolean = false,
    val busy: Boolean = false,
    val received: Long = 0,
    val phoneClean: Boolean = false,
    val superseded: Boolean = false,
    val exportReady: Boolean = false,
    val effectiveScope: String = "",
    val exportBytes: Long = 0,
    val staged: Int = 0,
    val warning: String = "",
    val results: List<SyncResult> = emptyList(),
    val coverGids: List<String> = emptyList(),
) {
    val exportReceipt get() = ExportReceipt(exportReady, exportBytes, effectiveScope,
        if (state == "done" && !superseded) warning else "")

    fun acknowledged(merged: Map<String, SyncResult>) =
        (state == "done" || state == "stopped") && !dirty && !busy && phoneClean &&
            merged.values.none { it.local }
}

@Serializable
private data class ErrorReply(val code: String, val message: String)

// A slow disk operation can start the HTTP 200 response with JSON whitespace
// to keep the connection open. Its final object may still be an error.
internal inline fun <reified T> syncReply(text: String): T = try {
    protocol.decodeFromString<T>(text)
} catch (e: SerializationException) {
    throw syncError(text) ?: e
}

internal fun syncError(text: String): ViewerFailure? {
    val error = try { protocol.decodeFromString<ErrorReply>(text) } catch (_: SerializationException) { return null }
    return ViewerFailure(error.code, error.message)
}

private const val maxJson = 32L shl 20
private fun tooLarge(): Nothing = throw ViewerFailure("large", "本批资料超过 32 MiB，请减少勾选后重新请求")

private fun invitation(plan: SyncPlan, books: List<EhBook>): Invitation {
    val export = plan.export.also { it.validate() }
    val items = books.map {
        it.checkMetadata()
        val item = Selection(it.gid, it.kind, it.identity, it.title, it.bytes, it.files)
        if (it.kind == "restore") item else item.copy(titleJpn = it.titleJpn, language = it.language,
            token = it.token, category = it.category, tags = it.tags)
    }
    return Invitation(plan.scope, plan.batch, export, items)
}

// Measure and send with the same UTF-8 encoder. A long batch can approach
// 32 MiB, so avoid retaining a second complete JSON string and byte array.
@OptIn(ExperimentalSerializationApi::class)
private fun Invitation.measure(check: () -> Unit): Long {
    var size = 0L
    Json.encodeToStream(this, object : OutputStream() {
        override fun write(b: Int) = count(1)
        override fun write(bytes: ByteArray, off: Int, len: Int) = count(len)
        private fun count(len: Int) {
            check()
            size += len
            if (size > maxJson) tooLarge()
        }
    })
    return size
}

internal fun checkMetadata(plan: SyncPlan, books: List<EhBook>, check: () -> Unit = {}) {
    // No estimates that might reject an exact fit. The size, count and
    // register identity can change while binding the selection.
    invitation(plan, books.map {
        when {
            it.kind == "register" -> it.copy(identity = "")
            it.fingerprint.isNotEmpty() -> it // Binding must match the measured inventory.
            else -> it.copy(bytes = 0, files = 0)
        }
    }).measure(check)
}

@OptIn(ExperimentalSerializationApi::class)
internal fun invite(plan: SyncPlan, books: List<EhBook>, check: () -> Unit = {}): RequestBody {
    val payload = invitation(plan, books)
    val bytes = payload.measure(check)
    return object : RequestBody() {
        override fun contentLength() = bytes
        override fun contentType() = "application/json".toMediaType()
        override fun writeTo(sink: BufferedSink) = Json.encodeToStream(payload, sink.outputStream())
    }
}

internal fun actionBody(
    batch: String, clean: Boolean, brief: Boolean, failed: List<SyncResult>, covers: Map<String, String> = emptyMap(),
) = Json.encodeToString(Action(batch, clean, brief, failed.filter { !it.ok }.map { Failure(it.gid, it.reason) }, covers))

internal fun isLan(address: InetAddress) = address.isSiteLocalAddress || address.isLinkLocalAddress ||
    (address.address.size == 16 && address.address[0].toInt() and 0xfe == 0xfc)

internal class SyncWire(context: Context, private val login: Login) : ClaimLink {
    private val manager = context.getSystemService(ConnectivityManager::class.java)
    private val network = manager.activeNetwork ?: offline()
    private val address = login.primaryAddress
    private val client: OkHttpClient

    init {
        if (login.useBackup || !android.net.InetAddresses.isNumericAddress(address.host) ||
            !isLan(InetAddress.getByName(address.host))) {
            throw ViewerFailure("offline", "同步仅限局域网，请用 Wi-Fi 连接电脑的内网地址")
        }
        checkNetwork()
        // A dedicated socket factory prevents Android's default network, an existing
        // pooled reading connection or an HTTP redirect from changing our route.
        val verifier = trustOnly(login.computer().root)
        client = OkHttpClient.Builder()
            .socketFactory(network.socketFactory)
            .sslSocketFactory(tls(verifier), verifier)
            .proxy(Proxy.NO_PROXY)
            .followRedirects(false)
            .followSslRedirects(false)
            .retryOnConnectionFailure(false)
            .connectTimeout(5, TimeUnit.SECONDS)
            .readTimeout(90, TimeUnit.SECONDS)
            .writeTimeout(20, TimeUnit.SECONDS)
            .build()
    }

    private fun offline(): Nothing = throw ViewerFailure("offline", "请重新连接原 Wi-Fi。同步不会使用移动流量。")

    fun checkNetwork() {
        val capabilities = manager.getNetworkCapabilities(network) ?: offline()
        if (manager.activeNetwork != network || !capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) ||
            !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN) ||
            capabilities.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) offline()
    }

    suspend fun source(): SyncSource = post("source", "{}")

    override suspend fun claim(slot: SyncClaim) {
        post<JsonObject>("claim", Json.encodeToString(slot))
    }

    override suspend fun release(slot: SyncClaim) {
        post<JsonObject>("release", Json.encodeToString(slot))
    }

    suspend fun preview(slot: SyncClaim, books: List<EhBook>): List<SyncMatch> =
        post<Matches>("preview", slot.previewBody(books)).items

    suspend fun prepare(slot: SyncClaim, book: EhBook): String =
        post<Prepared>("prepare", slot.prepareBody(book)).identity
            .ifBlank { throw SourceChanged("电脑未能确认建档原件，请重新检查增量") }

    suspend fun request(plan: SyncPlan, body: RequestBody): SyncReport =
        syncReply<SyncReport>(execute("request", body, plan.batch)).copy(coverGids = emptyList())

    suspend fun action(
        plan: SyncPlan, command: String, clean: Boolean = false, brief: Boolean = false,
        failed: List<SyncResult> = emptyList(), covers: Map<String, String> = emptyMap(),
    ): SyncReport {
        require(covers.isEmpty() || command == "status" && !brief)
        return post(command, actionBody(plan.batch, clean, brief, failed, covers))
    }

    suspend fun export(plan: SyncPlan, snapshot: ExportSnapshot, progress: (Long) -> Unit): SyncReport {
        val body = syncBinary(snapshot.file, plan.export, ::checkNetwork, progress)
        return syncReply(execute("export", body, plan.batch))
    }

    suspend fun book(plan: SyncPlan, book: EhBook, zip: File?, progress: (Long) -> Unit): SyncReport {
        val body = if (zip == null) ByteArray(0).toRequestBody() else syncBinary(zip, null, ::checkNetwork, progress)
        return syncReply(execute("book", body, plan.batch, book.gid))
    }

    private suspend inline fun <reified T> post(op: String, text: String): T {
        val body = text.toRequestBody("application/json".toMediaType())
        if (body.contentLength() > maxJson) tooLarge()
        return syncReply(execute(op, body))
    }

    private suspend fun execute(op: String, body: RequestBody, batch: String? = null, gid: String? = null): String {
        checkNetwork()
        val request = Request.Builder().url("https://$address/v1/sync/$op")
            .header("Authorization", "Bearer ${login.token}")
            .apply {
                if (batch != null) header("X-Batch", batch)
                if (gid != null) header("X-Gid", gid)
            }.post(body).build()
        val call = client.newCall(request)
        if (op == "status") call.timeout().timeout(15, TimeUnit.SECONDS)
        if (op == "claim" || op == "release") call.timeout().timeout(5, TimeUnit.SECONDS)
        return call.readSyncReply()
    }
}

internal fun syncBinary(
    file: File, export: ExportDescriptor?, checkNetwork: () -> Unit, progress: (Long) -> Unit,
): RequestBody = object : RequestBody() {
    private val size = file.length()
    init {
        if (export != null && export.bytes != size) throw SourceChanged("手机导出库临时副本已变化")
    }
    override fun contentType() = (if (export == null) "application/zip" else "application/octet-stream").toMediaType()
    override fun contentLength() = size
    override fun isOneShot() = true

    override fun writeTo(sink: BufferedSink) {
        val buffer = ByteArray(128 * 1024)
        val digest = export?.let { MessageDigest.getInstance("SHA-256") }
        Files.newInputStream(file.toPath(), LinkOption.NOFOLLOW_LINKS).use { input ->
            var total = 0L
            var last = System.nanoTime()
            while (true) {
                val count = input.read(buffer)
                if (count < 0) break
                total += count
                if (total > size) throw IOException("手机暂存文件已变化")
                digest?.update(buffer, 0, count)
                if (total == size && digest != null && digest.digest().toHexString() != export.sha256)
                    throw SourceChanged("手机导出库临时副本已变化")
                sink.write(buffer, 0, count)
                if (System.nanoTime() - last > 300_000_000L) {
                    last = System.nanoTime()
                    checkNetwork()
                    progress(total)
                }
            }
            if (total != size) throw IOException("手机暂存文件已变化")
            progress(total)
        }
    }
}

// Execute on the transfer's IO worker. Cancellation interrupts the socket
// immediately but the owner cannot unlink the ZIP until writeTo has exited.
internal suspend fun Call.readSyncReply(): String = suspendCancellableCoroutine { continuation ->
    continuation.invokeOnCancellation { cancel() }
    continuation.resumeWith(runCatching {
        execute().use { response ->
            val bytes = response.body ?: throw IOException()
            // A truncated or unparseable response is not a server rejection.
            val text = try {
                bytes.readBounded(if (response.isSuccessful) maxJson else 16_384L).decodeToString()
            } catch (e: ViewerFailure) {
                throw TransferPaused("无法核对电脑回执，请重试")
            }
            if (!response.isSuccessful) {
                val error = protocol.decodeFromString<ErrorReply>(text)
                throw ViewerFailure(error.code, error.message)
            }
            text
        }
    })
}
