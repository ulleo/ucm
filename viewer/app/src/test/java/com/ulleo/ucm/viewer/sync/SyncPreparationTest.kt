package com.ulleo.ucm.viewer.sync

import com.ulleo.ucm.viewer.ViewerFailure
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.yield
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.SocketPolicy
import okio.Buffer
import okio.ForwardingSink
import okio.blackholeSink
import okio.buffer
import org.junit.Assert.*
import org.junit.Test
import java.util.concurrent.TimeUnit

class SyncPreparationTest {
    private val plan = SyncPlan("00000000-0000-4000-8000-000000000001", "owner", "pc", "workspace", "source",
        "a".repeat(64), "tree", "db", "b".repeat(64), "sample.db", 4096)
    private val book = EhBook("1", title = "合成标题 \"\n", kind = "new", files = 1, bytes = 123)

    @Test fun invitationUsesExactEncodedBodyBeforeCommittingThePlan() {
        val limit = 32L shl 20
        val row = book.copy(title = book.title + "图".repeat(5_300), fingerprint = "inventory")
        val sample = (1..2_048).map { row.copy(gid = it.toString()) }
        var room = limit - invite(plan, sample).contentLength()
        assertTrue(room > 0)
        val full = sample.map {
            val add = minOf(room.toInt(), 16_384 - it.title.encodeToByteArray().size)
            room -= add
            it.copy(title = it.title + "x".repeat(add))
        }
        assertEquals(0L, room)
        val last = full.last()
        assertTrue(last.title.encodeToByteArray().size < 16_384)
        checkMetadata(plan, full)
        val body = invite(plan, full)
        assertEquals(limit, body.contentLength())
        var emitted = 0L
        val sink = object : ForwardingSink(blackholeSink()) {
            override fun write(source: Buffer, byteCount: Long) {
                emitted += byteCount
                super.write(source, byteCount)
            }
        }
        sink.buffer().use { body.writeTo(it) }
        assertEquals(limit, emitted)
        val tooLarge = full.dropLast(1) + last.copy(title = last.title + "x")
        assertThrows(ViewerFailure::class.java) { checkMetadata(plan, tooLarge) }
        // Before statistics finish the exact count and bytes are not known.
        checkMetadata(plan, tooLarge.map { it.copy(fingerprint = "", files = 0, bytes = -1) })
        val error = assertThrows(ViewerFailure::class.java) { invite(plan, tooLarge) }
        assertEquals("large", error.code)
    }

    @Test fun statisticsRetainUserChoicesAndDropOnlyIneligibleBooks() {
        val rows = listOf(book, book.copy(gid = "2"), book.copy(gid = "3", kind = "register"),
            book.copy(gid = "4", kind = "restore"), book.copy(gid = "5", kind = "existing"))
        val first = SyncState().preview(rows)
        assertEquals(setOf("1", "2", "3"), first.selected)
        val picked = first.copy(selected = setOf("1", "3", "4"))
        val checked = picked.preview(rows.map {
            if (it.gid == "1") it.copy(kind = "skip", reason = "缺页") else it
        }, picked.selected)
        assertEquals(setOf("3", "4"), checked.selected)
        val draft = SyncDraft(plan, checked.choice().associate { it.gid to it.kind })
        assertEquals(checked.selected, draft.matching(plan.copy(batch = "new-batch"), rows))
        assertEquals(setOf("3"), draft.matching(plan, rows.map {
            if (it.gid == "4") it.copy(kind = "new") else it
        }))
        for (different in listOf(plan.copy(db = "other"), plan.copy(scope = "other"), plan.copy(tree = "other"),
            plan.copy(owner = "other"), plan.copy(digest = "other"))) {
            assertTrue(draft.matching(different, rows).isEmpty())
        }
    }

    @Test fun invalidLastDirectoryStopsBeforeReadingAnySelectedOriginal() = runBlocking {
        val page = ByteArray(if (System.getenv("UCM_EH_PROFILE") == "1") 1 shl 20 else 1024)
        var bytes = 0L
        fun pages(row: EhBook, content: Boolean) = pageManifest(row, listOf(
            EhEntry(row.gid, if (row.gid == "1000") "CONIN$.png" else "1.png", false, page.size.toLong())
        ), { it }, if (content) ({ page.inputStream() }) else null, onBytes = { bytes += it })
        val rows = (1..1_000).map { index ->
            val row = book.copy(gid = index.toString())
            if (index <= 227) row.withSizes(pages(row, false)) else row
        }
        val view = SyncState().preview(rows)
        val inspected = mutableListOf<String>()
        val inventory: (EhBook) -> EhPages = { inspected += it.gid; pages(it, false) }
        val failure = runCatching {
            bindSelection(view.choice(), inventory, bind = { it.withSizes(pages(it, true)) }, register = { error("register") })
        }.exceptionOrNull()
        assertEquals((228..1_000).map { it.toString() }, inspected)
        println("BENCH invalidLast readBytes=$bytes")
        assertEquals(0L, bytes)
        val restored = view.excluding(failure as InventoryIssue)
        assertEquals(view.selected - "1000", restored.selected)
        assertEquals("skip", restored.books.last().kind)
        assertTrue(restored.books.last().reason.contains("文件名"))
        inspected.clear()
        val picked = view.copy(selected = setOf("985"))
        bindSelection(picked.choice(), inventory, bind = { it.withSizes(pages(it, true)) }, register = { error("register") })
        assertEquals(listOf("985"), inspected)
        assertEquals(page.size.toLong(), bytes)
    }

    @Test fun registerOnlyBindsDesktopIdentityAndRecognizesLateErrors() = runBlocking {
        val chosen = book.copy(kind = "register")
        val rows = listOf(chosen, chosen.copy(gid = "2"))
        val view = SyncState().preview(rows, setOf("1"))
        val bound = bindSelection(view.choice(), { error("register") }, bind = { error("must not read a phone file") }, register = {
            assertEquals(chosen, it)
            syncReply<Prepared>(" \n  {\"identity\":\"verified\"}").identity
        })
        assertEquals(listOf(chosen.copy(identity = "verified")), bound)
        val errorBody = "\n  {\"code\":\"changed\",\"message\":\"原件已变更\"}"
        assertEquals("changed", assertThrows(ViewerFailure::class.java) { syncReply<Prepared>(errorBody) }.code)
        assertEquals("changed", assertThrows(ViewerFailure::class.java) { syncReply<SyncReport>(errorBody) }.code)
    }

    @Test fun changedLastRegistrationDropsOnlyThatGidAndDoesNotMisclassifyOtherFailures() = runBlocking {
        val rows = (1..1000).map { index ->
            book.copy(gid = index.toString(), kind = if (index % 2 == 0) "register" else "new",
                fingerprint = "inventory")
        }
        val view = SyncState().preview(rows)
        suspend fun attempt(failure: Exception): Throwable? = runCatching {
            bindSelection(view.choice(), { error("already checked") }, bind = { it }, register = {
                if (it.gid == "1000") throw failure
                "approved"
            })
        }.exceptionOrNull()
        val changed = syncError("""{"code":"originalChanged","message":"电脑原件已变化"}""")!!
        val issue = attempt(changed)
        assertTrue(issue is InventoryIssue)
        val next = view.excluding(issue as InventoryIssue)
        assertEquals(999, next.selected.size)
        assertEquals(view.selected - "1000", next.selected)
        assertEquals("skip", next.books.last().kind)
        assertEquals(changed.message, next.books.last().reason)
        assertEquals(rows.dropLast(1), next.choice())
        for (failure in listOf(ViewerFailure("changed", "工作库已变更"), ViewerFailure("offline", "网络中断"),
            ViewerFailure("retry", "请重试"), java.io.IOException("网络未连接"), SecurityException(),
            kotlinx.coroutines.CancellationException())) {
            assertSame(failure, attempt(failure))
        }
    }

    @Test fun perBookLimitsRunBeforeReadingAndApplyOnlyToTransmittedFields() {
        val rows = (1..999).map { book.copy(gid = it.toString()) }
        val final = book.copy(gid = "1000")
        val tag = EhTag("tag", "tag")
        val valid = final.copy(title = "x".repeat(16_384), titleJpn = "x".repeat(16_384),
            token = "x".repeat(256), tags = List(4_096) { tag })
        checkMetadata(plan, rows + valid)
        for (bad in listOf(final.copy(title = "图".repeat(5_462)), final.copy(titleJpn = "x".repeat(16_385)),
            final.copy(token = "界".repeat(86)), final.copy(tags = List(4_097) { tag }))) {
            val error = assertThrows(InventoryIssue::class.java) { checkMetadata(plan, rows + bad) }
            assertEquals("1000", error.gid)
            if (bad.title == final.title) checkMetadata(plan, rows + bad.copy(kind = "restore"))
        }
    }

    @Test fun invalidContentAfterInventoryIsRemovedWithoutLosingOtherChoices() = runBlocking {
        val rows = (1..1000).map { book.copy(gid = it.toString(), fingerprint = "checked") }
        val view = SyncState().preview(rows)
        for (cause in listOf(SourceChanged(), java.io.IOException("空图"), java.io.IOException("无法打开"),
            SecurityException(), ViewerFailure("offline", "断线"), kotlinx.coroutines.CancellationException())) {
            val error = runCatching {
                bindSelection(rows, { error("already checked") }, bind = {
                    if (it.gid == "1000") throw cause else it
                }, register = { error("register") })
            }.exceptionOrNull()
            if (cause is ViewerFailure || cause is SecurityException || cause is kotlinx.coroutines.CancellationException) {
                assertSame(cause, error)
            } else {
                val next = view.excluding(error as InventoryIssue)
                assertEquals(view.selected - "1000", next.selected)
                assertEquals("skip", next.books.last().kind)
            }
        }
    }

    @Test fun cancellingPreparationInterruptsPendingComputerRead() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE))
            server.start()
            val call = OkHttpClient().newCall(Request.Builder().url(server.url("/prepare")).build())
            val worker = launch(Dispatchers.IO) { call.readSyncReply() }
            assertNotNull(server.takeRequest(3, TimeUnit.SECONDS))
            withTimeout(3_000) { worker.cancelAndJoin() }
            assertTrue(call.isCanceled())
        }
    }

    @Test fun controllerClearsDetachedResumeAfterComputerStopsAndDoesNotReissueIt() = runBlocking {
        val state = MutableStateFlow(SyncState(phase = SyncPhase.Paused))
        val commands = mutableListOf<String?>()
        val observer = launch(start = CoroutineStart.UNDISPATCHED) {
            state.clearEndedActions { commands += state.value.notificationCommand() }
        }
        assertEquals("resume", state.value.notificationCommand())
        state.value = state.value.copy(phase = SyncPhase.Stopped)
        yield()
        state.value = state.value.copy(message = "已清理")
        yield()
        assertEquals(listOf(null), commands)
        observer.cancelAndJoin()
        assertEquals("cancel", SyncState(phase = SyncPhase.Preparing).notificationCommand())
        assertEquals("pause", SyncState(phase = SyncPhase.Sending).notificationCommand())
    }

    @Test fun supersededBatchEndsInsteadOfReopeningAfterAnotherPhoneTakesOver() {
        val report = syncReply<SyncReport>(
            """{"batch":"batch","state":"done","superseded":true,"phoneClean":true,
                "results":[{"gid":"1","ok":true},{"gid":"2","ok":false,"reason":"失败"}]}""")
        val confirmed = mergedResults(emptyMap(), setOf("1", "2"), report.results)
        assertTrue(confirmed.getValue("1").ok)
        assertTrue(report.acknowledged(confirmed))
        for (retry in listOf(RetrySelection("2"), RetrySelection(null))) {
            assertEquals("", report.copy(superseded = false).terminal(retry, stopped = false))
            assertEquals("superseded", report.terminal(retry, stopped = false))
            assertEquals("stopped", report.terminal(retry, stopped = true))
        }
    }
}
