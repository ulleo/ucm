package com.ulleo.ucm.viewer

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.SocketPolicy
import okhttp3.ResponseBody.Companion.toResponseBody
import okhttp3.ResponseBody.Companion.asResponseBody
import okio.Buffer
import org.json.JSONObject
import java.io.File
import java.net.InetSocketAddress
import java.nio.channels.ServerSocketChannel
import java.util.concurrent.TimeUnit
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import org.junit.Assert.*
import org.junit.Test

class ConnectionTest {
    @Test fun pageTransferUsesHeapAndChecksDeclaredLength() {
        val bytes = byteArrayOf(1, 2, 3, 4)
        assertArrayEquals(bytes, bytes.toResponseBody().readPage(16))
        assertArrayEquals(bytes, Buffer().write(bytes).asResponseBody().readPage(32))
        assertEquals("bad_page", assertThrows(ViewerFailure::class.java) {
            bytes.toResponseBody().readPage(12)
        }.code)
        assertThrows(ViewerFailure::class.java) { Buffer().write(bytes).asResponseBody(null, 3).readPage(16) }
        assertThrows(java.io.EOFException::class.java) { Buffer().write(bytes).asResponseBody(null, 5).readPage(32) }
    }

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

    @Test fun changedIdentityAtTheSameAddressNeverReceivesThePreviousToken() = runBlocking {
        desktop().use { pc ->
            val address = Endpoint("127.0.0.1", pc.port)
            val old = Login(address, root().certificate.encoded, "old", session).backup(lan)
            val peer = probe(old.primaryAddress)
            assertFalse(old.matches(peer))
            assertEquals(0, pc.requestCount)
            val link = peer.connect()
            pc.enqueue(MockResponse().setBody("""{"connection":1,"compatibility":"ok"}"""))
            pc.enqueue(MockResponse().setBody("""{"token":"new"}"""))
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            link.hello()
            var saved = old
            val replaced = mutableListOf<Login>()
            link.finishPairing("密码", "手机", old, onReplaced = {
                assertTrue(saved.matches(peer))
                replaced += it
            }) { saved = it }
            assertEquals(listOf(old), replaced)
            assertEquals(3, pc.requestCount)
            for (path in listOf("/v1/hello", "/v1/login")) {
                val request = pc.takeRequest()
                assertEquals(path, request.path)
                assertNull(request.getHeader("Authorization"))
            }
            assertEquals("Bearer new", pc.takeRequest().getHeader("Authorization"))
            assertTrue(saved.matches(peer))
            assertEquals(address, saved.address)
            assertEquals(lan, saved.backupAddress)
            assertNotEquals(old.cacheSlot, saved.cacheSlot)
        }
    }

    @Test fun switchingComputersTwiceAfterRestartEndsOnlyTheReplacedLocalLogin() = runBlocking {
        desktop().use { a ->
            desktop().use { b ->
                val first = probe(Endpoint("127.0.0.1", a.port))
                val second = probe(Endpoint("127.0.0.1", b.port))
                var stored = first.newLogin("a-old", session).encode()
                for ((pc, peer, token) in listOf(Triple(b, second, "b-new"), Triple(a, first, "a-new"))) {
                    val previous = SavedComputer.decode(stored) as Login
                    pc.enqueue(MockResponse().setBody("""{"token":"$token"}"""))
                    pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
                    val retired = mutableListOf<Login>()
                    peer.connect().finishPairing("密码", "手机", previous, onReplaced = {
                        assertEquals(token, (SavedComputer.decode(stored) as Login).token)
                        retired += it
                    }) { stored = it.encode() }
                    assertSame(previous, retired.single())
                    assertEquals(2, pc.requestCount)
                    val login = pc.takeRequest()
                    assertEquals("/v1/login", login.path)
                    assertNull(login.getHeader("Authorization"))
                    assertFalse(login.body.readUtf8().contains(previous.token))
                    val verify = pc.takeRequest()
                    assertEquals("/v1/session", verify.path)
                    assertEquals("Bearer $token", verify.getHeader("Authorization"))
                }
                assertEquals(2, a.requestCount)
                assertEquals(2, b.requestCount)
            }
        }
    }

    @Test fun matchingIdentityAndTokenKeepTheGrantAfterAnAddressChange() = runBlocking {
        val ca = root()
        desktop(root = ca).use { pc ->
            val next = probe(Endpoint("127.0.0.1", pc.port))
            val previous = Login(lan, ca.certificate.encoded, "unchanged", session)
            pc.enqueue(MockResponse().setBody("""{"token":"unchanged"}"""))
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            next.connect().finishPairing("密码", "手机", previous,
                onReplaced = { fail("仅更换地址时原登录仍然有效") }) {
                assertEquals(next.address, it.address)
                assertEquals(previous.cacheSlot, it.cacheSlot)
            }
            assertEquals(2, pc.requestCount)
        }
    }

    @Test fun aDifferentComputerIsANewLocalGrantEvenIfTheTokenTextCoincides() = runBlocking {
        desktop().use { pc ->
            val peer = probe(Endpoint("127.0.0.1", pc.port))
            val previous = Login(peer.address, root().certificate.encoded, "same-text", session)
            pc.enqueue(MockResponse().setBody("""{"token":"same-text"}"""))
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            val retired = mutableListOf<Login>()
            peer.connect().finishPairing("密码", "手机", previous, onReplaced = { retired += it }) {
                assertNotEquals(previous.cacheSlot, it.cacheSlot)
            }
            assertEquals(listOf(previous), retired)
            assertEquals(2, pc.requestCount)
        }
    }

    @Test fun coldDeletionFindsTheLocalLoginAndOnlyRetiresItAfterRemoval() {
        val previous = Login(lan, root().certificate.encoded, "synthetic", session)
        var stored: String? = previous.encode()
        val actions = mutableListOf<String>()
        fun load(): SavedComputer? {
            actions += "read"
            return stored?.let { SavedComputer.decode(it) }
        }
        fun remove() {
            actions += "delete"
            stored = null
        }
        val retired = forgetStoredLogin(null, ::load, ::remove)
        assertEquals(listOf("read", "delete"), actions)
        assertNull(stored)
        assertEquals(previous.encode(), retired?.encode())
        assertNull(forgetStoredLogin(null, ::load, ::remove))

        stored = previous.encode()
        assertThrows(java.io.IOException::class.java) {
            forgetStoredLogin(null, ::load) { throw java.io.IOException("删除失败") }
        }
        assertEquals(previous.encode(), stored)
        assertSame(previous, forgetStoredLogin(previous, { error("已有登录无需重复读取") }, ::remove))
        assertNull(stored)
        for (unavailable in listOf(previous.expired().encode(), "corrupt")) {
            stored = unavailable
            assertNull(forgetStoredLogin(null, ::load, ::remove))
            assertNull(stored)
        }
    }

    @Test fun expiredLoginOnlyRemembersComputerAndRoutesAcrossRestart() {
        val primary = Login(lan, root().certificate.encoded, "expired-token", session)
        val both = primary.backup(Endpoint("192.0.2.42", 4030))
        for (login in listOf(primary, both, both.primary())) {
            val old = protocol.encodeToString(login)
            assertEquals(old, login.encode())
            val restored = SavedComputer.decode(old) as Login
            assertEquals(login.token, restored.token)
            val data = restored.expired().encode()
            assertEquals(setOf("primaryAddress", "backupAddress", "useBackup", "root", "computerName"),
                JSONObject(data).keys().asSequence().toSet())
            assertFalse(data.contains(login.token))
            assertFalse(data.contains(login.cacheSlot))
            val remembered = SavedComputer.decode(data) as RememberedComputer
            assertTrue(remembered.matches(login.computer()))
            assertEquals(login.computerName, remembered.computerName)
            assertEquals(login.primaryAddress, remembered.primaryAddress)
            assertEquals(login.backupAddress, remembered.backupAddress)
            assertEquals(login.address, remembered.address)
        }
    }

    @Test fun forwardingPrefersTheEnteredGatewayAndAllowsChangingTheLanPort() {
        val oldEntry = Endpoint("192.0.2.42", 4030)
        val entered = Endpoint("192.0.2.43", 4040)
        val login = Login(lan, root().certificate.encoded, "saved", session).backup(oldEntry)
        for (record in listOf(login, login.expired())) {
            val state = AddressFormState()
            state.manual.host = entered.host
            state.manual.port = entered.port.toString()
            state.openForwarded(record)
            assertEquals(entered, state.external.endpoint())
            assertEquals(lan, state.primary.endpoint())
            state.primary.port = "36000"
            assertEquals(lan.copy(port = 36000), state.primary.endpoint())
            assertEquals(oldEntry, record.address)
            assertEquals(lan, record.primaryAddress)
            state.manual.host = "192.0.2.256"
            state.openForwarded(record)
            assertEquals(oldEntry, state.external.endpoint())
        }
        val reset = AddressFormState()
        reset.openForwarded(null)
        assertNull(reset.external.endpoint())
        assertNull(reset.primary.endpoint())
    }

    @Test fun changedPasswordCanBeEnteredOverEitherRouteWithoutReusingRevokedAccess() = runBlocking {
        val ca = root()
        desktop(root = ca).use { direct ->
            desktop(root = ca).use { forwarded ->
                val primary = Endpoint("127.0.0.1", direct.port)
                val external = Endpoint("127.0.0.1", forwarded.port)
                for (useBackup in listOf(true, false)) {
                    val pc = if (useBackup) forwarded else direct
                    val other = if (useBackup) direct else forwarded
                    val count = other.requestCount
                    val login = Login(primary, ca.certificate.encoded, "revoked", session).backup(external)
                        .copy(useBackup = useBackup)
                    pc.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized","message":"请重新登录"}"""))
                    val rejected = runCatching { login.computer().connect().session(login.token) }.exceptionOrNull()
                    assertEquals("unauthorized", (rejected as ViewerFailure).code)
                    assertEquals("Bearer revoked", pc.takeRequest().getHeader("Authorization"))
                    val record = SavedComputer.decode(login.expired().encode()) as RememberedComputer
                    val peer = if (useBackup) record.probeBackup(external) else probe(record.primaryAddress)
                    assertTrue(record.matches(peer))
                    assertEquals(login.address, peer.address)
                    val link = peer.connect()
                    pc.enqueue(MockResponse().setBody("""{"connection":1,"compatibility":"ok"}"""))
                    pc.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"password","message":"密码错误"}"""))
                    pc.enqueue(MockResponse().setBody("""{"token":"fresh"}"""))
                    pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
                    link.hello()
                    var saved: SavedComputer = record
                    val wrong = runCatching { link.finishPairing("旧密码", "电视", record) { saved = it } }.exceptionOrNull()
                    assertEquals("password", (wrong as ViewerFailure).code)
                    assertSame(record, saved)
                    link.finishPairing("新密码", "电视", record) { saved = it }
                    val fresh = SavedComputer.decode(saved.encode()) as Login
                    assertEquals(primary, fresh.primaryAddress)
                    assertEquals(external, fresh.backupAddress)
                    assertEquals(login.address, fresh.address)
                    assertNotEquals(login.cacheSlot, fresh.cacheSlot)
                    for (path in listOf("/v1/hello", "/v1/login", "/v1/login")) {
                        val request = pc.takeRequest()
                        assertEquals(path, request.path)
                        assertNull(request.getHeader("Authorization"))
                    }
                    assertEquals("Bearer fresh", pc.takeRequest().getHeader("Authorization"))
                    assertEquals(5, pc.requestCount)
                    assertEquals(count, other.requestCount)
                }
            }
        }
    }

    @Test fun forwardedResetChecksTheSavedLanIpAndRequiresConfirmationBeforeHttp() = runBlocking {
        desktop(lan.host).use { pc ->
            val external = Endpoint("127.0.0.1", pc.port)
            val old = Login(lan, root().certificate.encoded, "revoked", session).backup(external).expired()
            val peer = old.probeBackup(external)
            assertFalse(old.matches(peer))
            assertEquals(0, pc.requestCount)
            assertEquals(lan, peer.primaryAddress)
            assertEquals(external, peer.address)

            val otherAddress = old.copy(backupAddress = null, useBackup = false)
            val rejected = runCatching { otherAddress.probeBackup(external) }.exceptionOrNull()
            assertEquals("identity", (rejected as ViewerFailure).code)
            val moved = old.copy(primaryAddress = Endpoint("192.0.2.42", lan.port))
            val wrongIp = runCatching { moved.probeBackup(external) }.exceptionOrNull()
            assertEquals("identity", (wrongIp as ViewerFailure).code)
            assertEquals(0, pc.requestCount)

            val link = peer.connect()
            pc.enqueue(MockResponse().setBody("""{"connection":1,"compatibility":"ok"}"""))
            pc.enqueue(MockResponse().setBody("""{"token":"fresh"}"""))
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            link.hello()
            link.finishPairing("新密码", "手机", old) {
                assertTrue(it.matches(peer))
                assertEquals(lan, it.primaryAddress)
                assertEquals(external, it.address)
            }
            assertNull(pc.takeRequest().getHeader("Authorization"))
            assertNull(pc.takeRequest().getHeader("Authorization"))
            assertEquals("Bearer fresh", pc.takeRequest().getHeader("Authorization"))
            assertEquals(3, pc.requestCount)
        }
    }

    @Test fun pairingAgainRequiresAPasswordAndOnlyReplacesTheOldGrantAfterSaving() = runBlocking {
        val ca = root()
        desktop(lan.host, ca).use { pc ->
            val external = Endpoint("127.0.0.1", pc.port)
            val old = Login(lan, ca.certificate.encoded, "old", session).backup(external)
            val link = probeForwarded(external, lan).connect()
            assertEquals(0, pc.requestCount)
            pc.enqueue(MockResponse().setBody("""{"connection":1,"compatibility":"ok"}"""))
            link.hello()
            assertNull(pc.takeRequest().getHeader("Authorization"))
            var saved = old
            pc.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"password","message":"访问密码不正确"}"""))
            val retired = mutableListOf<Login>()
            val error = runCatching {
                link.finishPairing("错误密码", "手机", old, onReplaced = { retired += it }) { saved = it }
            }.exceptionOrNull()
            assertEquals("password", (error as ViewerFailure).code)
            assertTrue(retired.isEmpty())
            assertNull(pc.takeRequest().getHeader("Authorization"))
            assertSame(old, saved)

            pc.enqueue(MockResponse().setBody("""{"token":"new"}"""))
            pc.enqueue(MockResponse().setBody(protocol.encodeToString(session)))
            pc.enqueue(MockResponse().setBody("{}"))
            link.finishPairing("密码", "手机", old, onReplaced = {
                assertEquals("new", saved.token)
                retired += it
            }) {
                assertEquals(4, pc.requestCount)
                saved = it
            }
            assertEquals(listOf(old), retired)
            assertEquals("new", saved.token)
            assertEquals(old.cacheSlot, saved.cacheSlot)
            assertEquals(external, saved.address)
            assertEquals(lan, saved.primaryAddress)
            assertNull(pc.takeRequest().getHeader("Authorization"))
            assertEquals("Bearer new", pc.takeRequest().getHeader("Authorization"))
            val logout = pc.takeRequest()
            assertEquals("/v1/logout", logout.path)
            assertEquals("Bearer old", logout.getHeader("Authorization"))
        }
    }

    @Test fun failedSessionOrStorageDiscardsOnlyTheNewGrant() = runBlocking {
        desktop().use { pc ->
            val peer = probe(Endpoint("127.0.0.1", pc.port))
            val old = peer.newLogin("old", session).backup(lan)
            for (denied in listOf(true, false)) {
                pc.enqueue(MockResponse().setBody("""{"token":"new"}"""))
                pc.enqueue(if (denied) MockResponse().setResponseCode(401)
                    .setBody("""{"code":"unauthorized","message":"请重新登录"}""")
                    else MockResponse().setBody(protocol.encodeToString(session)))
                pc.enqueue(MockResponse().setBody("{}"))
                val error = runCatching {
                    peer.connect().finishPairing("密码", "手机", old, onReplaced = { fail("保存失败不注销旧授权") }) {
                        assertFalse(denied)
                        assertEquals(lan, it.backupAddress)
                        assertFalse(it.useBackup)
                        throw java.io.IOException("保存失败")
                    }
                }.exceptionOrNull()
                if (denied) assertEquals("unauthorized", (error as ViewerFailure).code)
                else assertEquals("保存失败", error?.message)
                assertNull(pc.takeRequest().getHeader("Authorization"))
                assertEquals("Bearer new", pc.takeRequest().getHeader("Authorization"))
                val logout = pc.takeRequest()
                assertEquals("/v1/logout", logout.path)
                assertEquals("Bearer new", logout.getHeader("Authorization"))
            }
        }
    }

    @Test fun cancellingWhileCheckingTheNewSessionKeepsTheOldLogin() = runBlocking {
        desktop().use { pc ->
            val peer = probe(Endpoint("127.0.0.1", pc.port))
            val old = peer.newLogin("old", session)
            pc.enqueue(MockResponse().setBody("""{"token":"new"}"""))
            pc.enqueue(MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE))
            pc.enqueue(MockResponse().setBody("{}"))
            val pending = async(Dispatchers.IO) {
                peer.connect().finishPairing("密码", "手机", old, onReplaced = { fail("取消后不得结束旧登录") }) {
                    fail("取消后不能保存")
                }
            }
            assertEquals("/v1/login", pc.takeRequest(3, TimeUnit.SECONDS)?.path)
            assertEquals("/v1/session", pc.takeRequest(3, TimeUnit.SECONDS)?.path)
            pending.cancelAndJoin()
            val cleanup = pc.takeRequest(3, TimeUnit.SECONDS)
            assertEquals("/v1/logout", cleanup?.path)
            assertEquals("Bearer new", cleanup?.getHeader("Authorization"))
            assertEquals(3, pc.requestCount)
        }
    }

    @Test fun backingOutDuringGrantCleanupDoesNotReportTheNewSessionsRejection() = runBlocking {
        desktop().use { pc ->
            val peer = probe(Endpoint("127.0.0.1", pc.port))
            val old = peer.newLogin("old", session)
            pc.enqueue(MockResponse().setBody("""{"token":"new"}"""))
            pc.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized","message":"请重新登录"}"""))
            // 单独记录调用方收到的异常，已取消的任务自身始终会以取消结束。
            val failure = CompletableDeferred<Throwable?>()
            val pending = async(Dispatchers.IO) {
                failure.complete(runCatching {
                    peer.connect().finishPairing("密码", "手机", old) { fail("会话被拒后不能保存") }
                }.exceptionOrNull())
            }
            assertEquals("/v1/login", pc.takeRequest(3, TimeUnit.SECONDS)?.path)
            assertEquals("Bearer new", pc.takeRequest(3, TimeUnit.SECONDS)?.getHeader("Authorization"))
            val cleanup = pc.takeRequest(3, TimeUnit.SECONDS)
            assertEquals("/v1/logout", cleanup?.path)
            assertEquals("Bearer new", cleanup?.getHeader("Authorization"))
            pending.cancel()
            pc.enqueue(MockResponse().setBody("{}"))
            pending.join()
            assertTrue(failure.await() is CancellationException)
            assertEquals(3, pc.requestCount)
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
                    "versionName":"0.2.0-preview.1+20261228.1","preview":true,"notes":"手机支持 1.2.3。\n电视改善遥控器选章。",
                    "size":3,"sha256":"abc","connectionMin":1,"connectionMax":1,"readingMin":1,"readingMax":1}"""))
                return connection.newerUpdate("saved")
            }
            val local = BuildConfig.VERSION_CODE.toLong()
            val preview = checkNotNull(offer(local + 1))
            val notes = "手机支持 1.2.3。\n电视改善遥控器选章。"
            assertEquals(notes, preview.notes)
            assertEquals("可更新至预览版 0.2.0-preview.1+20261228.1\n$notes", preview.notice)
            val dev = preview.copy(versionName = "dev-abc1234+20261228.2", preview = false)
            val trial = dev.copy(versionName = "0.1.0-dev+20261228.3", notes = "本机试用版\n$notes")
            assertEquals("可更新至试用版 0.1.0-dev+20261228.3\n本机试用版\n$notes", trial.notice)
            assertEquals("试用版", versionChannel(trial.versionName))
            assertEquals("可更新至开发版 dev-abc1234+20261228.2\n$notes", dev.notice)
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
