package com.ulleo.ucm.viewer

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import java.net.InetAddress
import java.net.InetSocketAddress
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocket
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

@Serializable
data class Endpoint(val host: String, val port: Int) {
    override fun toString() = if (':' in host) "[$host]:$port" else "$host:$port"
}

class Computer(val address: Endpoint, val root: X509Certificate) {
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

// 探测只做 TLS 握手，不发送 HTTP。这里取得的根证书待用户核对后才能用来登录。
suspend fun probe(endpoint: Endpoint): Computer = withContext(Dispatchers.IO) {
    val ip = InetAddress.getByName(endpoint.host)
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
            if (names?.none { it.first() == 7 && InetAddress.getByName(it[1] as String) == ip } != false) {
                throw CertificateException("电脑证书与地址不符")
            }
        }
    }
    (tls(verifier).createSocket() as SSLSocket).use { socket ->
        socket.soTimeout = 5000
        socket.connect(InetSocketAddress(ip, endpoint.port), 5000)
        socket.startHandshake()
        Computer(Endpoint(ip.hostAddress!!, endpoint.port), socket.session.peerCertificates.last() as X509Certificate)
    }
}
