package com.ulleo.ucm.viewer

import kotlinx.coroutines.Deferred
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.ResponseBody
import org.json.JSONObject
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean
import java.io.IOException
import java.net.Proxy
import java.util.concurrent.TimeUnit
import java.security.cert.CertificateException
import javax.net.ssl.SSLPeerUnverifiedException

@Serializable
data class Session(
    val connection: Int,
    val reading: Int,
    val compatibility: String,
    val computerName: String,
    val ucmVersion: String,
    val library: ViewerLibrary,
    val updateAvailable: Boolean,
)

internal val protocol = Json { ignoreUnknownKeys = true }
internal const val identityHint = "无法确认电脑身份，请核对地址和转发目标。电脑身份已变更时，局域网选「重新配对」，外网选「通过内网穿透重新配对」。"

private fun offer() = JSONObject()
    .put("connectionMin", 1).put("connectionMax", 1)
    .put("readingMin", 1).put("readingMax", 1)

private fun offline(error: IOException): ViewerFailure {
    if (error is ViewerFailure) return error
    // A closed connection can interrupt TLS before any certificate arrives.
    val rejected = generateSequence<Throwable>(error) { it.cause }.any {
        it is CertificateException || it is SSLPeerUnverifiedException
    }
    return if (rejected) ViewerFailure("identity", identityHint)
        else ViewerFailure("offline", "无法连接电脑，请检查网络和 UCM 远程阅读服务")
}

internal fun invalid(): Nothing = throw ViewerFailure("invalid", "无法识别电脑返回的资料")

internal fun ResponseBody.readBounded(max: Long): ByteArray {
    if (contentLength() > max || source().request(max + 1)) invalid()
    return source().readByteArray()
}

// Two page transfers can overlap. Read directly into the final array when
// UCM supplies the length, leaving room for decoding and the visible pages.
internal fun ResponseBody.readPage(heap: Long = Runtime.getRuntime().maxMemory()): ByteArray {
    val length = contentLength()
    val available = minOf(heap / 4, Int.MAX_VALUE.toLong())
    if (length < 0) return readBounded(available / 2)
    if (length > available) throw ViewerFailure("bad_page", "设备内存不足，无法读取这一页")
    val bytes = ByteArray(length.toInt())
    source().readFully(bytes)
    if (!source().exhausted()) invalid()
    return bytes
}

fun Computer.connect() = Connection(this)

class Connection internal constructor(val computer: Computer) {
    private val client = trustOnly(computer.root).let { verifier ->
        val direct = OkHttpClient.Builder()
            .sslSocketFactory(tls(verifier), verifier)
            .proxy(Proxy.NO_PROXY)
            .followRedirects(false)
            .followSslRedirects(false)
            .retryOnConnectionFailure(false)
            .connectTimeout(5, TimeUnit.SECONDS)
            .readTimeout(5, TimeUnit.SECONDS)
            .build()
        if (computer.primaryAddress.host == computer.address.host) direct
        else direct.newBuilder().hostnameVerifier { host, session ->
            // 转发只改变连接目标。仍校验配对时的根证书和原地址，不能接受转发方的证书。
            host == computer.address.host && direct.hostnameVerifier.verify(computer.primaryAddress.host, session)
        }.build()
    }

    internal suspend fun <T> request(path: String, body: String, token: String?, read: (Response) -> T): T =
        suspendCancellableCoroutine { continuation ->
            val request = Request.Builder()
                .url("https://${computer.address}/v1/$path")
                .post(body.toRequestBody("application/json".toMediaType()))
                .apply { if (token != null) header("Authorization", "Bearer $token") }
                .build()
            val call = client.newCall(request)
            continuation.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) {
                    continuation.resumeWith(Result.failure(offline(e)))
                }

                override fun onResponse(call: Call, response: Response) {
                    val result = runCatching {
                        response.use {
                            if (!it.isSuccessful && it.code != 304) {
                                val error = JSONObject(it.body!!.readBounded(16384).decodeToString())
                                throw ViewerFailure(error.getString("code"), error.getString("message"))
                            }
                            read(it)
                        }
                    }.recoverCatching {
                        if (it is IOException) throw offline(it)
                        invalid()
                    }
                    continuation.resumeWith(result)
                }
            })
        }

    suspend fun session(token: String): Session = request("session", offer().toString(), token) {
        val raw = it.body!!.readBounded(65536).decodeToString()
        protocol.decodeFromString<Session>(raw)
    }

    suspend fun hello() = request("hello", offer().toString(), null) {
        val reply = JSONObject(it.body!!.readBounded(65536).decodeToString())
        if (reply.getInt("connection") != 1) invalid()
        reply.getString("compatibility")
    }

    suspend fun login(password: String, deviceName: String): String {
        val body = offer().put("password", password).put("deviceName", deviceName)
        return request("login", body.toString(), null) {
            val token = JSONObject(it.body!!.readBounded(65536).decodeToString()).getString("token")
            if (token.isBlank() || token.any { c -> c.code !in 33..126 }) invalid()
            token
        }
    }

    suspend fun logout(token: String) = request("logout", "{}", token) { Unit }

    internal suspend fun finishPairing(
        password: String, deviceName: String, previous: SavedComputer?,
        onReplaced: suspend (Login) -> Unit = {}, commit: suspend (Login) -> Unit,
    ) {
        val known = previous?.matches(computer) == true
        val same = (previous as? Login)?.takeIf { known }
        val token = login(password, deviceName)
        try {
            val next = computer.newLogin(token, session(token))
            // 同机重置时保留另一条线路。切换时仍须按新身份和当前内网 IP 验证。
            val backup = previous?.takeIf { known || it.primaryAddress.host == next.primaryAddress.host }?.backupAddress
            val replacement = next.copy(
                cacheSlot = same?.cacheSlot ?: next.cacheSlot,
                backupAddress = next.backupAddress ?: backup?.takeUnless { it == next.primaryAddress },
            )
            // 写入一旦开始就等它完成，避免取消时误撤销已保存的新授权。
            withContext(NonCancellable) { commit(replacement) }
        } catch (e: Exception) {
            // 用户在会话核验时返回，仍尝试释放已签发、未保存的新授权。
            if (token != same?.token) withContext(NonCancellable) { discardGrant(token) }
            currentCoroutineContext().ensureActive()
            throw e
        }
        // 唯一登录已被替换，旧批次只能保留本机结果。只有同一电脑才可收到旧令牌。
        if (previous is Login && (!known || previous.token != token)) {
            withContext(NonCancellable) { onReplaced(previous) }
            if (known) discardGrant(previous.token)
        }
    }

    private suspend fun discardGrant(token: String) {
        try {
            logout(token)
        } catch (_: ViewerFailure) {
            // 已撤权或离线时不改变本机的登录结果。
        }
    }

    fun cancel() = client.dispatcher.cancelAll()

    fun remote(
        token: String,
        library: ViewerLibrary,
        cacheDir: File,
        ready: Deferred<Unit>? = null,
        onReconnect: (Session) -> Unit = {},
        onInvalid: (String) -> Unit,
    ): ViewerRemote = object : ViewerRemote {
        override val computerId = computer.id
        override val library = library
        override val cacheDir = cacheDir
        private val active = AtomicBoolean(true)
        private val reconnect = Mutex()
        @Volatile private var offline = false
        @Volatile private var confirmed = ready == null

        private suspend fun checkSession(path: String) {
            if (confirmed) return
            val retry = offline
            try {
                ready?.await()
                confirmed = true
            } catch (e: ViewerFailure) {
                // Only browsing can retry an offline startup. Covers and page loads cannot resume access.
                if (e.code != "offline" || path !in setOf("catalog", "detail", "tags")) throw e
                if (!retry) {
                    offline = true
                    throw e
                }
                reconnect.withLock {
                    if (confirmed) return
                    val next = session(token)
                    if (next.library != library || next.compatibility != "ok" || next.reading != 1) {
                        throw ViewerFailure("changed", "书库已变化，请重新连接")
                    }
                    confirmed = true
                    onReconnect(next)
                }
            }
        }

        private suspend fun <T> read(path: String, body: String, block: (Response) -> T): T {
            if (!active.get()) throw ViewerFailure("changed", "连接已失效，请重新连接")
            try {
                checkSession(path)
                val payload = JSONObject(body).put("epoch", library.epoch)
                val result = request(path, payload.toString(), token, block)
                if (!active.get()) throw ViewerFailure("changed", "连接已失效，请重新连接")
                return result
            } catch (e: ViewerFailure) {
                if (e.code in setOf("unauthorized", "changed", "no_library", "identity", "updateViewer", "updateUCM")
                    && active.getAndSet(false)) onInvalid(e.code)
                throw e
            }
        }

        override suspend fun post(path: String, body: String): String {
            require(path in setOf("catalog", "detail", "tags", "open", "check", "close"))
            return read(path, body) { it.body!!.readBounded(16L shl 20).decodeToString() }
        }

        override suspend fun fetch(path: String, body: String): ViewerBytes {
            require(path == "cover" || path == "tag-icon" || path == "page")
            return read(path, body) {
                ViewerBytes(
                    bytes = when (path) {
                        "tag-icon" -> it.body!!.readBounded(256L shl 10)
                        "cover" -> it.body!!.readBounded(4L shl 20)
                        else -> it.body!!.readPage()
                    },
                    version = it.header("X-Version").orEmpty(),
                    imageId = it.header("X-Image-Id").orEmpty(),
                    operation = it.header("X-Operation").orEmpty(),
                    contentType = it.header("Content-Type").orEmpty(),
                    unchanged = it.code == 304,
                )
            }
        }
    }
}
