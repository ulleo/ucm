package com.ulleo.ucm.viewer.sync

import com.ulleo.ucm.viewer.protocol
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.*
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.net.InetAddress
import java.util.concurrent.CancellationException
import java.util.zip.ZipInputStream

class SyncTransferTest {
    private val plan = SyncPlan("batch", "owner", "pc", "workspace", "source", "scope", "tree", "db",
        "a".repeat(64), "sample.db", 4096)
    private val book = EhBook("123", folder = "private-folder", title = "合成数据", kind = "new",
        tags = listOf(EhTag("artist", "示例")), files = 2, fingerprint = "private-stamp")

    @Test fun previewPrioritizesKnownAnomaliesAndOnlyRequiresFinishedCopiesForUploads() {
        val books = listOf(
            book.copy(gid = "1", problem = "重复"), book.copy(gid = "2", hasRecord = false),
            book.copy(gid = "3", folder = "", incomplete = "缺原件"), book.copy(gid = "4", folder = ""),
            book.copy(gid = "5", folder = "", incomplete = "缺原件"), book.copy(gid = "6", incomplete = "缺页"),
            book.copy(gid = "7"), book.copy(gid = "8", hasRecord = false),
        )
        val kinds = listOf("packed", "packed", "register", "restore", "existing", "new", "restore", "register")
        val matches = books.zip(kinds).map { (b, kind) -> SyncMatch(b.gid, kind, identity = "id") }
        val preview = compareBooks(books, matches.reversed())
        assertEquals(listOf("skip", "packed", "register", "skip", "existing", "skip", "restore", "skip"),
            preview.map { it.kind })
        assertEquals(listOf("3", "7"), preview.filter { it.selectable }.map { it.gid })
        assertEquals("id", preview[2].identity)
        assertEquals(0L, preview[2].bytes)
        assertEquals("缺页", preview[5].reason)
        assertThrows(IOException::class.java) { compareBooks(books, matches.drop(1)) }
    }

    @Test fun selectionContainsOnlyRequestedMetadataAndHandlesUnknownSizes() {
        val pages = EhPages(listOf(EhFile("first", "1.jpg", 21), EhFile("second", "2.jpg", -1)), "stamp")
        val tagged = book.withSizes(pages)
        assertEquals(-1L, tagged.bytes)
        assertEquals(2, tagged.files)
        val request = Json.parseToJsonElement(okio.Buffer().apply { invite(plan, listOf(tagged)).writeTo(this) }.readUtf8()).jsonObject
        assertEquals(setOf("scope", "batch", "export", "items"), request.keys)
        val item = request.getValue("items").jsonArray.single().jsonObject
        assertEquals(setOf("gid", "kind", "identity", "title", "titleJpn", "language", "token", "category",
            "tags", "bytes", "files"), item.keys)
        assertEquals("123", item.getValue("gid").jsonPrimitive.content)
        assertFalse(request.toString().contains("private-folder"))
        assertFalse(request.toString().contains("stamp"))
    }

    @Test fun restoreNeverDisclosesCatalogMetadata() {
        val restore = book.copy(kind = "restore", language = "zh", titleJpn = "副标题", token = "secret", category = 3)
        val payload = Json.parseToJsonElement(okio.Buffer().apply { invite(plan, listOf(restore)).writeTo(this) }.readUtf8()).jsonObject
        val item = payload.getValue("items").jsonArray.single().jsonObject
        assertEquals(setOf("gid", "kind", "identity", "title", "files", "bytes"), item.keys)
    }

    @Test fun changedSelectionCannotInheritConfirmation() {
        val selected = listOf(book)
        verifyExport(plan, selected, EhExport(plan.digest, selected + EhBook("2"), 4096))
        assertThrows(SourceChanged::class.java) { verifyExport(plan, selected, EhExport("different", selected)) }
        for (changed in listOf(book.copy(folder = "other"), book.copy(incomplete = "下载中"),
            book.copy(problem = "重复"), book.copy(hasRecord = false))) {
            assertThrows(SourceChanged::class.java) { verifyExport(plan, selected, EhExport(plan.digest, listOf(changed), 4096)) }
        }
    }

    @Test fun fullStatusRecoversLostReceiptsAndStaleFailuresNeverOverwriteSuccess() {
        val report = protocol.decodeFromString<SyncReport>(
            """{"batch":"batch","state":"ready","results":[{"gid":"123","ok":true,"reason":"","bytes":111}]}""")
        val ids = setOf("123", "124")
        val known = mapOf("124" to SyncResult("124", false, "中断"))
        val recovered = mergedResults(known, ids, report.results)
        assertEquals(111L, recovered["123"]?.bytes)
        assertSame(recovered, mergedResults(recovered, ids, report.results))
        assertSame(recovered, mergedResults(recovered, ids, listOf(SyncResult("123", false))))
        val done = mergedResults(recovered, ids, listOf(SyncResult("124", true, bytes = 23)))
        assertTrue(done.values.all { it.ok })
        assertThrows(IOException::class.java) { mergedResults(done, ids, listOf(SyncResult("125", true))) }
    }

    @Test fun cleanupCountRequiresBothEndsAndExcludesMetadataAndFailures() {
        val books = listOf(book, book.copy(gid = "2", kind = "register"), book.copy(gid = "3"), book.copy(gid = "4"))
        val view = SyncState(books = books, results = books.associate { it.gid to SyncResult(it.gid, it.gid != "3") },
            current = "4")
        val active = view.withStage(setOf("4", "5"), true)
        assertEquals(2, active.staged)
        assertEquals(1, active.desktopStaged)
        assertEquals(1, active.cleared)
        assertEquals(1, active.withStage(emptySet(), true).cleared)
        assertEquals(1, active.withStage(setOf("4"), false).cleared)
        assertEquals(2, active.withStage(emptySet(), false).cleared)
    }

    @Test fun selectingOneRetryDoesNotReopenOtherFailuresOrSuccesses() {
        val books = (1..1_005).map { EhBook(it.toString()) }
        val receipts = books.associate { it.gid to SyncResult(it.gid, it.gid !in setOf("1", "7")) }
        assertEquals(listOf("1", "7"), remainingBooks(books, receipts, null).map { it.gid })
        assertEquals(listOf("7"), remainingBooks(books, receipts, "7").map { it.gid })
        assertTrue(remainingBooks(books, receipts, "9").isEmpty())
    }

    @Test fun aLostReceiptCanBeReconciledAfterOfflineReselectionWithoutLosingLocalFailures() {
        val ids = setOf("1", "2", "3")
        val failed = SyncResult("1", false, "压缩失败", local = true)
        val deferred = DeferredSync(plan, "stopped", ids, mapOf("1" to failed), 100L, true, false)
        val body = actionBody(plan.batch, true, false, deferred.results.unsentFailures())
        assertEquals("1", Json.parseToJsonElement(body).jsonObject.getValue("failed")
            .jsonArray.single().jsonObject.getValue("gid").jsonPrimitive.content)
        val receipt = SyncResult("2", true, bytes = 200L)
        for (whoStopped in listOf("手机已终止", "电脑已终止")) {
            val report = SyncReport(plan.batch, "stopped", whoStopped, phoneClean = true, received = 300L,
                results = listOf(receipt))
            val partial = deferred.reconcile(report)
            assertFalse(partial.acknowledged)
            val reconciled = partial.reconcile(report.copy(results = listOf(receipt, failed.copy(local = false))))
            assertTrue(reconciled.acknowledged)
            assertTrue(reconciled.results.unsentFailures().isEmpty())
            assertEquals(receipt, reconciled.results["2"])
            assertEquals(300L, reconciled.received)
            assertFalse(reconciled.results.containsKey("3"))
        }
        assertThrows(IOException::class.java) { deferred.reconcile(SyncReport("other", "stopped")) }
    }

    @Test fun switchedSourceRequiresExplicitCleanupAcknowledgementAndKeepsRejectedUploadBytes() {
        val stopped = protocol.decodeFromString<SyncReport>(
            """{"batch":"batch","state":"stopped","phoneClean":false,"dirty":false,"received":214,
                "results":[{"gid":"123","ok":false,"reason":"同 GID 被占用","bytes":214}]}""")
        val original = DeferredSync(plan, "stopped", setOf("123"), emptyMap(), 0, true, false)
        val rejected = original.reconcile(stopped)
        assertFalse(rejected.acknowledged)
        assertEquals(214L, rejected.received)
        assertFalse(stopped.copy(phoneClean = true, busy = true).acknowledged(rejected.results))
        assertFalse(stopped.copy(phoneClean = true, dirty = true).acknowledged(rejected.results))
        val retried = rejected.reconcile(stopped.copy(received = 478L, state = "done", phoneClean = true,
            results = listOf(SyncResult("123", true, bytes = 264))))
        assertTrue(retried.acknowledged)
        assertEquals(478L, retried.received)
        assertEquals(478L, retried.reconcile(stopped).received)
    }

    @Test fun zipUsesNumericParentAndPreservesBytesIncludingAttachments() {
        val contents = mapOf("01.jpg" to ByteArray(300_000) { it.toByte() }, "文本.txt" to "合成内容".encodeToByteArray())
        val source = contents.map { (name, bytes) -> EhFile("synthetic", name, bytes.size.toLong()) }
        val out = ByteArrayOutputStream()
        packFiles("123", source, out, { contents.getValue(it.name).inputStream() }) {}
        ZipInputStream(out.toByteArray().inputStream()).use { zip ->
            for ((name, bytes) in contents) {
                assertEquals("123/$name", zip.nextEntry.name)
                assertArrayEquals(bytes, zip.readBytes())
            }
            assertNull(zip.nextEntry)
        }
        assertThrows(SourceChanged::class.java) {
            packFiles("123", source, ByteArrayOutputStream(), { byteArrayOf(1).inputStream() }) {}
        }
    }

    @Test fun cancellationStopsCompressionBetweenChunksAndClosesInput() {
        var checks = 0
        var closed = false
        val input = object : java.io.ByteArrayInputStream(ByteArray(1_000_000)) {
            override fun close() { closed = true }
        }
        assertThrows(CancellationException::class.java) {
            packFiles("8", listOf(EhFile("synthetic", "1.jpg", -1)), ByteArrayOutputStream(), { input }) {
                if (++checks == 4) throw CancellationException()
            }
        }
        assertTrue(closed)
        assertTrue(input.available() > 0)
    }

    @Test fun publicAddressesAreNeverSyncDestinations() {
        for (ip in listOf("10.0.2.2", "192.168.1.200", "172.31.0.8", "169.254.9.4", "fd00::10"))
            assertTrue(ip, isLan(InetAddress.getByName(ip)))
        for (ip in listOf("127.0.0.1", "172.32.0.1", "203.0.113.1", "2001:db8::1"))
            assertFalse(ip, isLan(InetAddress.getByName(ip)))
    }
}
