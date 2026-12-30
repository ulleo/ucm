package com.ulleo.ucm.viewer

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.SocketPolicy
import org.json.JSONObject
import java.io.File
import java.net.InetSocketAddress
import java.nio.channels.ServerSocketChannel
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import org.junit.Assert.*
import org.junit.Test

class ConnectionTest {
    private fun root() = HeldCertificate.Builder().certificateAuthority(1).commonName("UCM").build()

    private fun desktop(ip: String = "127.0.0.1", root: HeldCertificate = root()): MockWebServer {
        val leaf = HeldCertificate.Builder().addSubjectAlternativeName(ip).signedBy(root).build()
        val pair = HandshakeCertificates.Builder().heldCertificate(leaf, root.certificate).build()
        return MockWebServer().apply {
            useHttps(pair.sslSocketFactory(), false)
            start()
        }
    }

    private val lan = Endpoint("192.0.2.41", 34567)
    private val library = ViewerLibrary("a", "b", "current", false)
    private val session = Session(1, 1, "ok", "电脑", "1", library, false)

    @Test fun pastedAddressAcceptsOneExplicitIpv4EndpointOnly() {
        val expected = Endpoint("192.0.2.0", 58030)
        for (text in listOf("192.0.2.0:58030", " https://192.0.2.0:58030/ ", "192.0.2.0 | 58030",
            "外网主机 | 端口：192.0.2.0 | 58030", "内网主机｜端口: 192.0.2.0｜58030")) {
            assertEquals(text, expected, pastedEndpoint(text))
        }
        for (text in listOf("192.0.2.0", "192.0.2.0:0", "192.0.2.0:65536", "192.0.2.256:10", "192.0.02.1:9",
            "https://example.org:443", "http://192.0.2.0:80", "https://a@192.0.2.0:80",
            "https://192.0.2.0:80/path", "192.0.2.1:99\n192.0.2.2:100")) {
            assertNull(text, pastedEndpoint(text))
        }
    }

    @Test fun forwardedFirstContactShowsDesktopCodeBeforeLoginAndRestoresBothAddresses() = runBlocking {
        val ca = root()
        desktop(lan.host, ca).use { pc ->
            val external = Endpoint("127.0.0.1", pc.port)
            val computer = probeForwarded(external, lan)
            assertEquals(lan, computer.primaryAddress)
            assertEquals(external, computer.address)
            assertEquals(Computer(lan, ca.certificate).code, computer.code)
            assertEquals(0, pc.requestCount)

            val link = computer.connect()
            pc.enqueue(MockResponse().setBody("""{"connection":1,"compatibility":"ok"}"""))
            pc.enqueue(MockResponse().setBody("""{"token":"first-token"}"""))
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            assertEquals("ok", link.hello())
            val token = link.login("访问密码", "手机")
            val saved = computer.newLogin(token, link.session(token))
            assertEquals("/v1/hello", pc.takeRequest().path)
            assertEquals("/v1/login", pc.takeRequest().path)
            assertEquals("/v1/session", pc.takeRequest().path)

            val restored = protocol.decodeFromString<Login>(protocol.encodeToString(saved))
            assertEquals(lan, restored.primaryAddress)
            assertEquals(external, restored.backupAddress)
            assertEquals(external, restored.address)
            assertEquals(computer.id, restored.computer().id)
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            assertEquals(session, restored.computer().connect().session(restored.token))
            assertEquals("Bearer first-token", pc.takeRequest().getHeader("Authorization"))
        }
    }

    @Test fun forwardedFirstContactRejectsWrongDesktopIpBeforeHttp() = runBlocking {
        desktop(lan.host).use { pc ->
            val external = Endpoint("127.0.0.1", pc.port)
            val wrong = lan.copy(host = "192.0.2.42")
            assertTrue(runCatching { probeForwarded(external, wrong) }.isFailure)
            assertEquals(0, pc.requestCount)
        }
    }

    @Test fun forwardedFirstContactValidatesBothAddressesBeforeOpeningASocket() = runBlocking {
        ServerSocketChannel.open().use { listener ->
            listener.bind(InetSocketAddress("127.0.0.1", 0))
            listener.configureBlocking(false)
            val external = Endpoint("127.0.0.1", listener.socket().localPort)
            for ((at, primary) in listOf(
                external to external, external to lan.copy(host = "192.0.2.256"), external to lan.copy(port = 0),
                external.copy(host = "127.1") to lan, external.copy(port = 65536) to lan,
            )) {
                val error = runCatching { probeForwarded(at, primary) }.exceptionOrNull()
                assertEquals("invalid", (error as? ViewerFailure)?.code)
                assertNull(listener.accept())
            }
        }
    }

    @Test fun directFirstLoginKeepsOnlyTheConnectedAddress() = runBlocking {
        desktop().use { pc ->
            val endpoint = Endpoint("127.0.0.1", pc.port)
            val saved = probe(endpoint).newLogin("direct", session)
            assertEquals(endpoint, saved.primaryAddress)
            assertEquals(endpoint, saved.address)
            assertNull(saved.backupAddress)
        }
    }

    @Test fun pairedAddressSurvivesManualSwitchAndRestart() = runBlocking {
        val ca = root()
        val saved = Login(lan, ca.certificate.encoded, "saved", session)
        val old = protocol.encodeToString(saved)
        assertTrue(old.contains("\"address\""))
        assertFalse(old.contains("backupAddress"))
        assertEquals(lan, protocol.decodeFromString<Login>(old).address)
        desktop(lan.host, ca).use { pc ->
            val endpoint = Endpoint("127.0.0.1", pc.port)
            assertTrue(runCatching { probe(endpoint) }.isFailure)
            assertEquals(0, pc.requestCount)
            val selected = saved.backup(endpoint)
            val restored = protocol.decodeFromString<Login>(protocol.encodeToString(selected))
            assertEquals(endpoint, restored.address)
            assertEquals(saved.cacheSlot, restored.cacheSlot)
            val link = restored.computer().connect()
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            assertEquals(session, link.session(restored.token))
            assertEquals("Bearer saved", pc.takeRequest().getHeader("Authorization"))
            pc.enqueue(MockResponse().setBody("catalog data"))
            val remote = link.remote(restored.token, library, File(".")) { fail(it) }
            assertEquals("catalog data", remote.post("catalog"))
            assertEquals("/v1/catalog", pc.takeRequest().path)
            val primary = restored.primary()
            assertEquals(lan, primary.computer().address)
            assertEquals(endpoint, primary.backupAddress)
            assertEquals(saved.computer().id, link.computer.id)
            assertEquals(lan, saved.address)
            assertNull(saved.backupAddress)
        }
    }

    @Test fun backupRequiresBothPairedRootAndOriginalIpBeforeSendingToken() = runBlocking {
        val ca = root()
        val saved = Login(lan, ca.certificate.encoded, "saved", session)
        suspend fun reject(pc: MockWebServer) = pc.use {
            val candidate = saved.backup(Endpoint("127.0.0.1", pc.port))
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            val error = runCatching { candidate.computer().connect().session(candidate.token) }.exceptionOrNull()
            assertEquals("identity", (error as? ViewerFailure)?.code)
            assertEquals(0, pc.requestCount)
        }
        reject(desktop(lan.host))
        reject(desktop("127.0.0.1", ca))
    }

    @Test fun backupMustBeDistinctAndUseAnUnambiguousIpv4Address() {
        val saved = Login(lan, root().certificate.encoded, "saved", session)
        for (at in listOf(lan, lan.copy(port = 0), lan.copy(port = 65536), lan.copy(host = "128.1"),
            lan.copy(host = "127.0.0.256"), lan.copy(host = "127.00.0.1"), lan.copy(host = "example.org"))) {
            assertThrows(ViewerFailure::class.java) { saved.backup(at) }
        }
        assertEquals(Endpoint("192.0.2.0", 80), saved.backup(Endpoint("192.0.2.0", 80)).address)
    }

    @Test fun firstContactShowsComputerCodeAndCanBeRejectedBeforeLogin() = runBlocking {
        desktop().use { pc ->
            val peer = probe(Endpoint("127.0.0.1", pc.port))
            assertTrue(peer.code.matches(Regex("[A-F0-9]{4}(-[A-F0-9]{4}){4}")))
            assertEquals(0, pc.requestCount)
        }
    }

    @Test fun interruptedHandshakeKeepsTheAuthorizedShelfAvailableForRetry() = runBlocking {
        desktop().use { pc ->
            val connection = probe(Endpoint("127.0.0.1", pc.port)).connect()
            val last = ViewerLibrary("a", "b", "current", false)
            var invalidated = ""
            val remote = connection.remote("saved", last, File(".")) { invalidated = it }
            pc.enqueue(MockResponse().setSocketPolicy(SocketPolicy.FAIL_HANDSHAKE))
            val failed = runCatching { remote.post("catalog") }.exceptionOrNull()
            assertEquals("offline", (failed as ViewerFailure).code)
            assertEquals("", invalidated)
            pc.enqueue(MockResponse().setBody("fresh"))
            assertEquals("fresh", remote.post("catalog"))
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

    @Test fun cachedShelfWaitsForSessionBeforeSendingRequestsAndDropsSupersededReads() = runBlocking {
        desktop().use { pc ->
            val connection = probe(Endpoint("127.0.0.1", pc.port)).connect()
            val last = ViewerLibrary("a", "b", "old", false)
            val ready = CompletableDeferred<Unit>()
            val remote = connection.remote("saved", last, File("."), ready) { fail("未重新授权") }
            pc.enqueue(MockResponse().setBody("stale"))
            val pending = async(start = CoroutineStart.UNDISPATCHED) { remote.post("detail") }
            ready.cancel()
            pending.join()
            assertTrue(pending.isCancelled)
            assertEquals(0, pc.requestCount)
        }
    }

    @Test fun offlineShelfRechecksAuthorizationBeforeRetryingAStoredDetail() = runBlocking {
        desktop().use { pc ->
            val connection = probe(Endpoint("127.0.0.1", pc.port)).connect()
            val last = ViewerLibrary("a", "b", "old", false)
            val ready = CompletableDeferred<Unit>()
            var invalidated = ""
            val remote = connection.remote("saved", last, File("."), ready) { invalidated = it }
            val initial = listOf("catalog", "detail").map { path ->
                async(start = CoroutineStart.UNDISPATCHED) { runCatching { remote.post(path) }.exceptionOrNull() }
            }
            pc.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized","message":"请重新登录"}"""))
            ready.completeExceptionally(ViewerFailure("offline", "无法连接电脑"))
            initial.forEach { assertEquals("offline", (it.await() as ViewerFailure).code) }
            assertEquals(0, pc.requestCount)
            val denied = runCatching { remote.post("detail") }.exceptionOrNull()
            assertEquals("unauthorized", (denied as ViewerFailure).code)
            assertEquals("unauthorized", invalidated)
            assertEquals("/v1/session", pc.takeRequest().path)
            assertEquals(1, pc.requestCount)
        }
    }

    @Test fun bothDevicesSeeNewPreviewNotesButNeverADowngradeOrOtherPackage() = runBlocking {
        desktop().use { pc ->
            val connection = probe(Endpoint("127.0.0.1", pc.port)).connect()
            suspend fun offer(code: Long, app: String = BuildConfig.APPLICATION_ID): Update? {
                pc.enqueue(MockResponse().setBody("""{"applicationId":"$app","versionCode":$code,
                    "versionName":"0.2.0-preview.1+20261228.1","preview":true,"notes":"电视：改善遥控器选章",
                    "size":3,"sha256":"abc","connectionMin":1,"connectionMax":1,"readingMin":1,"readingMax":1}"""))
                return connection.newerUpdate("saved")
            }
            val local = BuildConfig.VERSION_CODE.toLong()
            val preview = checkNotNull(offer(local + 1))
            assertEquals("可更新至预览版 0.2.0-preview.1+20261228.1\n电视：改善遥控器选章", preview.notice)
            val dev = preview.copy(versionName = "dev-abc1234+20261228.2", preview = false)
            val trial = dev.copy(versionName = "0.1.0-dev+20261228.3", notes = "本机试用版")
            assertEquals("可更新至试用版 0.1.0-dev+20261228.3\n本机试用版", trial.notice)
            assertEquals("试用版", versionChannel(trial.versionName))
            assertEquals("可更新至开发版 dev-abc1234+20261228.2\n电视：改善遥控器选章", dev.notice)
            assertEquals("正式版", dev.copy(versionName = "0.2.0+20261228.3").channel)
            assertNull(offer(local))
            assertNull(offer(local - 1))
            val wrong = runCatching { offer(local + 1, "other") }.exceptionOrNull()
            assertEquals("invalid", (wrong as ViewerFailure).code)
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
