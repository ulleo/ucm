package com.ulleo.ucm.viewer

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import java.io.IOException
import java.net.InetAddress
import java.net.InetSocketAddress
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLException
import javax.net.ssl.SSLSocket
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

@Serializable
data class Endpoint(val host: String, val port: Int) {
    override fun toString() = if (':' in host) "[$host]:$port" else "$host:$port"

    internal fun validIpv4(): Boolean {
        val parts = host.split('.')
        return port in 1..65535 && parts.size == 4 && parts.all { part ->
            val number = part.toIntOrNull()
            number != null && number in 0..255 && number.toString() == part
        }
    }

    internal fun requireIpv4(label: String) {
        if (!validIpv4()) throw ViewerFailure("invalid", "请填写${label} IPv4 地址和端口")
    }
}

private val gatewayAddress = Regex("""(?:(?:外网|内网)主机\s*[|｜]\s*端口\s*[:：]\s*)?([0-9.]{7,15})\s*[:：|｜]\s*([0-9]{1,5})""")
private val httpsAddress = Regex("""https://([0-9.]{7,15}):([0-9]{1,5})/?""", RegexOption.IGNORE_CASE)

// 只拆分明确的一组地址，不能从混有多个入口的文本中替用户选取目标。
internal fun pastedEndpoint(text: String): Endpoint? {
    val value = text.trim()
    val match = gatewayAddress.matchEntire(value) ?: httpsAddress.matchEntire(value) ?: return null
    val (host, port) = match.destructured
    return Endpoint(host, port.toInt()).takeIf { it.validIpv4() }
}

class Computer(val address: Endpoint, val root: X509Certificate, internal val primaryAddress: Endpoint = address) {
    val id = MessageDigest.getInstance("SHA-256").digest(root.publicKey.encoded).toHexString()
    val code = id.take(20).uppercase().chunked(4).joinToString("-")
}

internal fun trustOnly(root: X509Certificate): X509TrustManager {
    val store = KeyStore.getInstance(KeyStore.getDefaultType()).apply {
        load(null, null)
        setCertificateEntry("ucm", root)
    }
    return TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).run {
        init(store)
        trustManagers.filterIsInstance<X509TrustManager>().single()
    }
}

internal fun tls(manager: X509TrustManager) =
    SSLContext.getInstance("TLS").apply { init(null, arrayOf(manager), null) }.socketFactory

suspend fun probe(endpoint: Endpoint): Computer = probe(endpoint, null)

internal suspend fun probeForwarded(external: Endpoint, primary: Endpoint): Computer {
    external.requireIpv4("外网")
    primary.requireIpv4("内网")
    if (external == primary) throw ViewerFailure("invalid", "外网和内网的地址与端口不能完全相同")
    return try {
        probe(external, primary)
    } catch (_: SSLException) {
        throw ViewerFailure("identity", "无法确认电脑身份。请核对内网地址，并确认转发服务保留了电脑的证书。")
    } catch (_: IOException) {
        throw ViewerFailure("offline", "无法连接外网入口，请检查地址、端口和穿透服务有效期")
    }
}

// 探测只做 TLS 握手。转发时内网地址由用户独立提供，不从尚未确认的证书推断。
private suspend fun probe(endpoint: Endpoint, primary: Endpoint?): Computer = withContext(Dispatchers.IO) {
    val ip = InetAddress.getByName(endpoint.host)
    val target = Endpoint(ip.hostAddress!!, endpoint.port)
    val expected = primary?.let { InetAddress.getByName(it.host) } ?: ip
    val verifier = object : X509TrustManager {
        override fun getAcceptedIssuers() = emptyArray<X509Certificate>()
        override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) =
            throw CertificateException("不接受客户端证书")

        override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
            val root = chain.last()
            if (chain.size != 2 || root.basicConstraints < 0 || root.subjectX500Principal != root.issuerX500Principal) {
                throw CertificateException("电脑证书链不完整")
            }
            root.checkValidity()
            root.verify(root.publicKey)
            trustOnly(root).checkServerTrusted(chain, authType)
            val names = chain.first().subjectAlternativeNames
            if (names?.none { it.first() == 7 && InetAddress.getByName(it[1] as String) == expected } != false) {
                throw CertificateException("电脑证书与地址不符")
            }
        }
    }
    (tls(verifier).createSocket() as SSLSocket).use { socket ->
        socket.soTimeout = 5000
        socket.connect(InetSocketAddress(ip, endpoint.port), 5000)
        socket.startHandshake()
        Computer(target, socket.session.peerCertificates.last() as X509Certificate, primary ?: target)
    }
}
