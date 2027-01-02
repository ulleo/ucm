package com.ulleo.ucm.viewer.sync

import com.ulleo.ucm.viewer.ViewerFailure
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.*
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.nio.file.Files
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

class SyncExportTest {
    private val synthetic = ByteArray(384 * 1024 + 7) { (it % 251).toByte() }
    private val digest = MessageDigest.getInstance("SHA-256").digest(synthetic).toHexString()
    private val plan = SyncPlan("batch", "owner", "pc", "work", "dest", "before", "private-tree", "private-uri",
        digest, "合成导出.db", synthetic.size.toLong())

    @Test fun zeroBookInvitationDescribesOnlyTheHandPickedFileAndBindsItsExactBytes() {
        val request = Buffer().apply { invite(plan, emptyList()).writeTo(this) }.readUtf8()
        val fields = Json.parseToJsonElement(request).jsonObject
        assertEquals(setOf("batch", "scope", "items", "export"), fields.keys)
        assertTrue(fields.getValue("items").jsonArray.isEmpty())
        assertEquals(plan.export, Json.decodeFromString<ExportDescriptor>(fields.getValue("export").toString()))
        assertFalse(request.contains("private-"))
        val original = EhExport(digest, emptyList(), synthetic.size.toLong())
        verifyExport(plan, emptyList(), original)
        for (changed in listOf(original.copy(digest = "different"), original.copy(bytes = original.bytes - 1))) {
            assertThrows(SourceChanged::class.java) { verifyExport(plan, emptyList(), changed) }
        }
    }

    @Test fun rejectsInvalidNamesAndSizesIncludingUtf8OverTheExactBoundary() {
        val name = "名".repeat(340) + ".dbx"
        plan.export.copy(name = name, bytes = maxExportBytes).validate()
        for (invalid in listOf(name + "x", " ", "bad/name", "bad\\name", "a\u0000b", "\r\n")) {
            assertThrows(IOException::class.java) { plan.export.copy(name = invalid).validate() }
        }
        for (invalid in listOf(0L, -1L, maxExportBytes + 1L))
            assertThrows(SourceChanged::class.java) { plan.export.copy(bytes = invalid).validate() }
        assertThrows(SourceChanged::class.java) { plan.export.copy(sha256 = digest.uppercase()).validate() }
    }

    @Test fun verifiedCopyStreamsTheOriginalBytesAndRejectsSameSizeReplacement() {
        val copy = Files.createTempFile("synthetic-viewer-export-", ".db")
        try {
            val result = Files.newOutputStream(copy).use { output ->
                synthetic.inputStream().use { snapshotBytes(it, output) {} }
            }
            assertEquals(digest to synthetic.size.toLong(), result)
            val progress = mutableListOf<Long>()
            val body = syncBinary(copy.toFile(), plan.export, {}, progress::add)
            assertEquals(synthetic.size.toLong(), body.contentLength())
            assertEquals("application/octet-stream", body.contentType().toString())
            assertArrayEquals(synthetic, Buffer().apply { body.writeTo(this) }.readByteArray())
            assertEquals(synthetic.size.toLong(), progress.last())
            Files.write(copy, synthetic.clone().also { it[2] = 7 })
            val changed = Buffer()
            assertThrows(SourceChanged::class.java) { body.writeTo(changed) }
            assertTrue(changed.size < body.contentLength())
            var blocks = 0
            val partial = ByteArrayOutputStream()
            assertThrows(CancellationException::class.java) {
                snapshotBytes(synthetic.inputStream(), partial) {
                    if (++blocks == 2) throw CancellationException()
                }
            }
            assertTrue(partial.size() in 1 until synthetic.size)
        } finally {
            Files.deleteIfExists(copy)
        }
    }

    @Test fun recoveredExportMustMatchTheOriginalBatchAndItsNewEffectiveScope() {
        val before = SyncState(phase = SyncPhase.Paused)
        before.confirmScope(plan, plan.scope)
        assertThrows(TransferPaused::class.java) { before.requireExport() }
        val confirmed = SyncReport(plan.batch, "paused", exportReady = true, exportBytes = plan.databaseBytes,
            effectiveScope = "after", warning = "部分记录没有对应原件")
        confirmed.verifyReceipt(plan, before)
        val after = before.copy(exportReady = true, effectiveScope = confirmed.effectiveScope)
        after.confirmScope(plan, "after")
        after.requireExport()
        assertThrows(SourceChanged::class.java) { after.confirmScope(plan, "manual-switch") }
        for (bad in listOf(confirmed.copy(batch = "other"), confirmed.copy(exportReady = false),
            confirmed.copy(effectiveScope = ""), confirmed.copy(effectiveScope = "unrelated"))) {
            assertThrows(TransferPaused::class.java) { bad.verifyReceipt(plan, after) }
        }
        val deferred = DeferredSync(plan, "stopped", emptySet(), emptyMap(), 0L, true, false)
        val last = deferred.reconcile(confirmed.copy(state = "stopped", phoneClean = true))
        assertTrue(last.exportReady && last.acknowledged)
        assertEquals(0L, last.received)
        assertEquals(plan.databaseBytes, last.exportBytes)
        assertEquals("", last.warning)
    }

    @Test fun resumedExportReusesOnlyTheExactApprovedBytesAndDirectoryMapping() {
        val folder = EhEntry("saf-id", "41-private-name", true)
        val bound = matchDownloads(listOf(EhBook("41", pages = 1), EhBook("42")), listOf(folder),
            mapOf("41" to folder.name))
        val books = listOf(bound.first().copy(kind = "new", fingerprint = "checked", contentFingerprint = "content"),
            bound.last().copy(kind = "register"))
        val saved = Json.decodeFromString<List<EhBook>>(Json.encodeToString(books))
        assertEquals(folder.name, saved.first().folderName)
        assertEquals("", saved.last().folderName)
        val payload = Buffer().apply { invite(plan, saved).writeTo(this) }.readUtf8()
        assertFalse(payload.contains("folderName"))
        assertFalse(payload.contains(folder.id))
        fun resume(
            bytes: ByteArray = synthetic, entries: List<EhEntry> = listOf(folder),
            selected: List<EhBook> = saved, current: SyncPlan = plan,
        ) {
            val input = bytes.inputStream()
            recheckExport(current, selected, open = { input }, folders = { entries },
                fullRead = { error("should not need a SQLite copy") }) {}
            assertEquals(0, input.available())
        }
        resume()
        resume(selected = saved.take(1))
        resume(selected = emptyList())
        val replaced = synthetic.clone().apply { this[lastIndex] = 11 }
        for (queue in listOf(saved, emptyList())) {
            assertThrows(SourceChanged::class.java) { resume(bytes = replaced, selected = queue) }
            assertThrows(SourceChanged::class.java) { resume(current = plan.copy(databaseBytes = 1), selected = queue) }
        }
        for (changed in listOf(emptyList(), listOf(folder.copy(id = "moved")),
            listOf(folder.copy(name = "41-new-name")), listOf(folder, EhEntry("other", "041-other", true)),
            listOf(folder, EhEntry("other", "42", true)))) {
            assertThrows(SourceChanged::class.java) { resume(entries = changed) }
        }
    }

    @Test fun recheckingKeepsGrantChecksCancellationAndAFullReadFallback() {
        val folder = EhEntry("folder", "3-title", true)
        val book = matchDownloads(listOf(EhBook("3")), listOf(folder)).single()
            .copy(kind = "restore", fingerprint = "checked", contentFingerprint = "content")
        val selected = listOf(book)
        for (dbDenied in listOf(true, false)) {
            assertThrows(SecurityException::class.java) {
                recheckExport(plan, selected,
                    open = { if (dbDenied) throw SecurityException() else synthetic.inputStream() },
                    folders = { throw SecurityException() }, fullRead = { error("do not bypass grants") }) {}
            }
        }
        val input = synthetic.inputStream()
        assertThrows(CancellationException::class.java) {
            recheckExport(plan, selected, { input }, { error("canceled") }, { error("canceled") }) {
                if (input.available() != synthetic.size) throw CancellationException()
            }
        }
        assertEquals(128 * 1024, synthetic.size - input.available())
        for (uncertain in listOf(book.copy(folderName = null), book.copy(contentFingerprint = ""))) {
            var reads = 0
            fun recheck(actual: EhBook) = recheckExport(plan, listOf(uncertain), { error("full read required") },
                { error("full read required") }, { reads++; EhExport(digest, listOf(actual), plan.databaseBytes) }) {}
            recheck(book)
            assertThrows(SourceChanged::class.java) { recheck(book.copy(incomplete = "missing")) }
            assertEquals(2, reads)
        }
    }

    @Test fun completionWarningIsAbsentDuringRetryPauseAndTermination() {
        val message = "导出库有 2 条下载记录，电脑下载目录有 1 本漫画。"
        val first = SyncReport(plan.batch, "done", warning = message, exportReady = true, exportBytes = plan.databaseBytes,
            effectiveScope = "after")
        val done = SyncState(phase = SyncPhase.Done, directoryWarning = first.exportReceipt.warning)
        assertEquals(message, done.warning)
        for (phase in listOf(SyncPhase.Waiting, SyncPhase.Sending, SyncPhase.Paused, SyncPhase.Offline, SyncPhase.Stopped)) {
            assertEquals("", done.copy(phase = phase).warning)
        }
        for (phase in listOf("waiting", "ready", "paused", "stopped")) {
            assertEquals("", first.copy(state = phase).exportReceipt.warning)
        }
        val deferred = DeferredSync(plan, "done", emptySet(), emptyMap(), 0, true, false, first.exportReceipt)
        assertEquals(message, deferred.warning)
        assertEquals("", deferred.copy(terminal = "stopped").warning)
        assertEquals("", deferred.reconcile(first.copy(warning = "")).warning)
        assertEquals("已重新统计", deferred.reconcile(first.copy(warning = "已重新统计")).warning)
    }

    @Test fun slowProgressWhitespacePrecedesExactlyOneReplyAndLateFailuresRemainRetryable() = runBlocking {
        MockWebServer().use { server ->
            val prefix = " ".repeat(32)
            server.enqueue(MockResponse().setBody(prefix +
                """{"batch":"batch","state":"ready","exportReady":true,"effectiveScope":"after"}""")
                .throttleBody(8, 30, TimeUnit.MILLISECONDS))
            server.enqueue(MockResponse().setBody(prefix + """{"code":"retry","message":"等待恢复"}"""))
            server.start()
            val client = OkHttpClient().newBuilder().readTimeout(250, TimeUnit.MILLISECONDS).build()
            suspend fun reply(): String = withContext(Dispatchers.IO) {
                client.newCall(Request.Builder().url(server.url("/book")).build()).readSyncReply()
            }
            val report = syncReply<SyncReport>(reply())
            assertTrue(report.exportReady)
            val text = reply()
            assertEquals("retry", assertThrows(ViewerFailure::class.java) { syncReply<SyncReport>(text) }.code)
        }
    }

    @Test fun failedStopPersistenceCancelsWorkersAndSuppressesResumeControls() = runBlocking {
        for (stage in listOf("压缩", "传输", "暂停")) {
            val gate = CompletableDeferred<Unit>()
            var next = false
            val worker = if (stage == "暂停") null else launch(start = CoroutineStart.UNDISPATCHED) {
                gate.await()
                next = true
            }
            var released = false
            val saved = stopAndRemember(worker, { released = true }) { throw IOException("无法保存") }
            gate.complete(Unit)
            assertFalse(saved)
            assertTrue(released)
            assertFalse(next)
            assertTrue(worker == null || worker.isCancelled)
        }
        val waiting = SyncState(phase = SyncPhase.Paused, stopPending = true)
        assertFalse(waiting.ended)
        assertNull(waiting.notificationCommand())
        assertTrue(stopAndRemember(null, {}, {}))
    }

    @Test fun pausedApprovalHintExpiresWithoutHidingAnotherActionableFailure() {
        val idle = SyncState(phase = SyncPhase.Paused, message = waitingForApproval)
        val status = SyncReport(plan.batch, "paused", reason = "已暂停", busy = false)
        assertTrue(idle.idleMessage(status).contains("继续同步"))
        assertFalse(idle.idleMessage(status).contains("请在电脑"))
        val other = idle.copy(message = "手机可用空间不足")
        assertEquals(other.message, other.idleMessage(status))
        val busy = status.copy(state = "ready", busy = true, exportReady = true, staged = 0)
        val mixed = SyncState(books = listOf(EhBook("1", kind = "new"), EhBook("2", kind = "register")),
            current = "2", results = mapOf("1" to SyncResult("1", true)))
            .withStage(emptySet(), busy.staged > 0)
        assertEquals(0, mixed.desktopStaged)
        assertEquals(0, mixed.staged)
        assertEquals(1, mixed.cleared)
    }
}
