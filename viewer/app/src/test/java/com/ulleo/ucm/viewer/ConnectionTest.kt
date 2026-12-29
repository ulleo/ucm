package com.ulleo.ucm.viewer

import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.MockResponse
import org.json.JSONObject
import java.io.File
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import org.junit.Assert.*
import org.junit.Test

class ConnectionTest {
    private fun desktop(ip: String = "127.0.0.1"): MockWebServer {
        val root = HeldCertificate.Builder().certificateAuthority(1).commonName("UCM").build()
        val leaf = HeldCertificate.Builder().addSubjectAlternativeName(ip).signedBy(root).build()
        val pair = HandshakeCertificates.Builder().heldCertificate(leaf, root.certificate).build()
        return MockWebServer().apply {
            useHttps(pair.sslSocketFactory(), false)
            start()
        }
    }

    @Test fun firstContactShowsComputerCodeAndCanBeRejectedBeforeLogin() = runBlocking {
        desktop().use { pc ->
            val peer = probe(Endpoint("127.0.0.1", pc.port))
            assertTrue(peer.code.matches(Regex("[A-F0-9]{4}(-[A-F0-9]{4}){4}")))
            assertEquals(0, pc.requestCount)
        }
    }

    @Test fun anotherComputerCannotReceiveRememberedLogin() = runBlocking {
        desktop().use { pc ->
            desktop().use { other ->
                val trusted = probe(Endpoint("127.0.0.1", pc.port))
                val moved = Computer(Endpoint("127.0.0.1", other.port), trusted.root)
                val failure = runCatching { moved.connect().session("saved") }.exceptionOrNull()
                assertEquals("identity", (failure as ViewerFailure).code)
                assertEquals(0, other.requestCount)
            }
        }
    }

    @Test fun loginReadsOnlyCurrentLibraryAndStopsOnRevocation() = runBlocking {
        desktop().use { pc ->
            val connection = probe(Endpoint("127.0.0.1", pc.port)).connect()
            val offer = """"connection":1,"reading":1,"compatibility":"ok""""
            pc.enqueue(MockResponse().setBody("{$offer}"))
            pc.enqueue(MockResponse().setBody("""{"token":"session-token"}"""))
            pc.enqueue(MockResponse().setBody("""{$offer,"ucmVersion":"0.2.0","computerName":"家",
                "library":{"workspaceId":"a","targetId":"b","epoch":"new","readOnly":false},
                "updateAvailable":true}"""))
            pc.enqueue(MockResponse().setBody("""{"version":"1","title":"四季"}"""))
            pc.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized","message":"请重新登录"}"""))
            connection.hello()
            val token = connection.login("访问密码", "手机")
            val session = connection.session(token)
            var reason = ""
            val remote = connection.remote(token, session.library, File(".")) { reason = it }
            val detail = remote.post("detail", """{"cardId":"9007199254740997","epoch":"old"}""")
            assertEquals("四季", JSONObject(detail).getString("title"))
            assertNull(pc.takeRequest().getHeader("Authorization"))
            val login = pc.takeRequest()
            assertEquals("访问密码", JSONObject(login.body.readUtf8()).getString("password"))
            assertEquals("Bearer session-token", pc.takeRequest().getHeader("Authorization"))
            val request = pc.takeRequest()
            assertEquals("/v1/detail", request.path)
            val body = JSONObject(request.body.readUtf8())
            assertEquals("9007199254740997", body.getString("cardId"))
            assertEquals("new", body.getString("epoch"))
            val rejected = runCatching { remote.fetch("cover", "{}") }.exceptionOrNull()
            assertEquals("unauthorized", (rejected as ViewerFailure).code)
            assertEquals("unauthorized", reason)
        }
    }

    @Test fun updateMustMatchDesktopAndInstalledSignerEvenWhenReadingIsUnavailable() = runBlocking {
        desktop().use { pc ->
            val connection = probe(Endpoint("127.0.0.1", pc.port)).connect()
            pc.enqueue(MockResponse().setBody("""{"connection":1,"reading":0,"compatibility":"updateViewer"}"""))
            assertEquals("updateViewer", connection.hello())
            val answer = """{"applicationId":"com.ulleo.ucm.viewer","versionCode":5,"versionName":"0.2+20261229.1",
                "preview":false,"notes":"电视","size":3,
                "sha256":"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
                "connectionMin":1,"connectionMax":1,"readingMin":2,"readingMax":2}"""
            pc.enqueue(MockResponse().setBody(answer))
            val update = connection.update("login")
            val installed = PackageIdentity(update.applicationId, 4, "0.1", setOf("original"))
            val expected = installed.copy(versionCode = 5, versionName = update.versionName)
            val file = File.createTempFile("viewer", ".apk")
            try {
                for ((bytes, apk) in listOf(
                    "abc" to expected.copy(signers = setOf("untrusted")),
                    "abc" to expected.copy(applicationId = "other"),
                    "abc" to expected.copy(versionCode = 4),
                    "abc" to expected.copy(versionName = "0.1"),
                    "bad" to expected, "ab" to expected, "abce" to expected,
                )) {
                    pc.enqueue(MockResponse().setBody(bytes))
                    val failure = runCatching {
                        connection.download("login", update, file, installed) { apk }
                    }.exceptionOrNull()
                    assertTrue(failure is ViewerFailure)
                    assertFalse(file.exists())
                }
                pc.enqueue(MockResponse().setBody("abc"))
                connection.download("login", update, file, installed) { expected }
                assertEquals("abc", file.readText())
            } finally {
                file.delete()
            }
        }
    }
}
