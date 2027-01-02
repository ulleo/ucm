package com.ulleo.ucm.viewer.sync

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.IOException
import java.io.OutputStream
import java.time.ZoneOffset

class EhPreviewTest {
    @Test fun previewUsesDownloadInstantsAcrossCategoriesAndKeepsUnknownDatesLast() {
        val rows = listOf(
            EhBook("9", title = "样本", kind = "new"),
            EhBook("8", title = "样本", kind = "new", downloadTimeMillis = downloadTimeMillis("1704067200")),
            EhBook("7", title = "样本", kind = "register", downloadTimeMillis = downloadTimeMillis("1704067200100")),
            EhBook("6", title = "样本", kind = "new", downloadTimeMillis = downloadTimeMillis("1704067200200")),
            EhBook("5", title = "样本", kind = "new", downloadTimeMillis = downloadTimeMillis("1704067200000")),
            EhBook("4", title = "样本", kind = "new", downloadTimeMillis = downloadTimeMillis("0")),
        )
        val order = previewOrder(rows.map { it.downloadTimeMillis })
        assertEquals(listOf("6", "7", "8", "5", "9", "4"), order.map { rows[it].gid })
        val byKind = order.groupBy({ rows[it].kind }, rows::get)
        assertEquals(listOf("6", "8", "5", "9", "4"), byKind.getValue("new").matching("样本").map { it.gid })
        assertEquals(rows, SyncState().preview(rows).choice())
        assertEquals(rows.indices.toList(), previewOrder(List(rows.size) { null }))
    }

    @Test fun downloadTimeAcceptsSecondsAndMillisecondsAndUsesTheLocalCalendarDate() {
        for (invalid in listOf(null, "", "-1", "0", "17", "bad", "1704067200000000", Long.MAX_VALUE.toString()))
            assertNull(downloadTimeMillis(invalid))
        val instant = requireNotNull(downloadTimeMillis("1704067200"))
        assertEquals(1_704_067_200_000L, instant)
        assertEquals(instant, downloadTimeMillis("1704067200000"))
        assertEquals("2023-12-31", downloadDate(instant, ZoneOffset.ofHours(-8)))
        assertEquals("2024-01-01", downloadDate(instant, ZoneOffset.ofHours(8)))
    }

    @Test fun validAlternateDownloadTimeIsUsedWhenThePrimaryColumnIsAPlaceholder() {
        val row = mapOf("time" to "0", "downloadtime" to "1704067200123")
        assertEquals(1_704_067_200_123L, downloadRecordTime(row))
        assertEquals(1_704_067_200_000L, downloadRecordTime(row + ("time" to "1704067200")))
        assertNull(downloadRecordTime(row + ("downloadtime" to "bad")))
    }

    @Test fun desktopFilenameRulesApplyBeforeAnyOriginalIsOpened() {
        fun checkName(name: String) = pageManifest(EhBook("1"),
            listOf(EhEntry("cover", "1.jpg", false, 8), EhEntry("file", name, false, 8)), { it }, open = null)
        for (name in listOf("COM¹.jpg", "lpt².png", "COM³.txt", "CONIN$.jpg", "conout$.JPG", "con .jpg",
            "PRN.txt", "LPT9.jpg", "书".repeat(84) + ".jpg")) {
            assertThrows(name, IOException::class.java) { checkName(name) }
        }
        for (name in listOf("COM10.jpg", "com0.png", "COM¹A.jpg", "封面.jpg", "书".repeat(83) + "12.jpg")) {
            assertEquals(2, checkName(name).files.size)
        }
    }

    @Test fun changedInventoryIsRejectedBeforeBindingAnyBytes() {
        val book = EhBook("1", kind = "new")
        val entry = EhEntry("image", "1.jpg", false, 8, 7)
        val checked = book.withSizes(pageManifest(book, listOf(entry), { it }, open = null))
        assertThrows(SourceChanged::class.java) {
            pageManifest(checked, listOf(entry.copy(modified = 8)), { it }, open = { error("unexpected read") })
        }
    }

    @Test fun shortcutsAndRetryActionsReflectTheBatchPhase() {
        val ready = SyncState(available = true, directory = "folder", database = "export")
        assertEquals("EhViewer 同步 · 继续检查增量", ready.shortcut())
        assertEquals("", ready.copy(available = false).shortcut())
        val preparing = SyncState(phase = SyncPhase.Preparing, selected = setOf("1", "2"), prepared = 1)
        assertTrue(preparing.unfinished && preparing.running)
        assertEquals("准备同步 · 已核对 1/2 本", preparing.shortcut())
        val done = SyncState(phase = SyncPhase.Done, results = mapOf("1" to SyncResult("1", false)))
        assertTrue(done.canRetryFailures)
        assertFalse(done.copy(superseded = true).canRetryFailures)
        assertFalse(done.copy(phase = SyncPhase.Stopped).canRetryFailures)
    }

    @Test fun onlyTheFinalSelectionReadsContentBeforeConfirmation() = runBlocking {
        // Use 1 MiB per book for a local performance run. The regular suite
        // checks the same byte counts with a smaller synthetic page.
        val profile = System.getenv("UCM_EH_PROFILE") == "1"
        for ((scenario, total) in listOf("warmup" to 20, "pick1" to 1000, "pickAll" to 1000,
            "restoreNone" to 1000, "cancel" to 1000)) {
            val size = if (profile || scenario == "cancel") 1 shl 20 else 1024
            val page = ByteArray(size) { (it % 253).toByte() }
            val candidates = (1..total).map { EhBook(it.toString(), folder = "doc:$it", pages = 1) }
            val matches = candidates.map { SyncMatch(it.gid, if (scenario == "restoreNone") "restore" else "new") }
            val opened = mutableListOf<String>()
            var closed = 0
            var read = 0L
            var progress = 0L
            fun open(id: String): ByteArrayInputStream {
                opened += id
                return object : ByteArrayInputStream(page) {
                    override fun close() { closed++ }

                    override fun read(b: ByteArray, off: Int, len: Int): Int {
                        val n = super.read(b, off, len)
                        if (n > 0) read += n
                        return n
                    }
                }
            }
            val cancelAt = 16L * size + 131072
            fun pages(book: EhBook, bind: Boolean) = pageManifest(book,
                listOf(EhEntry(book.gid, "1.jpg", false, size.toLong(), 12530L)), { it }, if (bind) ::open else null,
                onBytes = { progress += it }, check = {
                    if (scenario == "cancel" && read >= cancelAt) throw CancellationException()
                })
            val start = System.nanoTime()
            val initial = SyncState().preview(compareBooks(candidates, matches))
            val firstMicros = (System.nanoTime() - start) / 1000
            val firstBytes = read
            assertEquals(SyncPhase.Preview, initial.phase)
            assertTrue(initial.books.first().selectable)
            assertEquals(0L, read)
            val chosen = if (scenario == "pick1") setOf("1") else initial.selected
            val inventory = initial.books.map { it.withSizes(pages(it, false)) }
            val view = initial.preview(inventory, chosen)
            assertEquals(0L, read)
            assertTrue(opened.isEmpty())
            fun report(stage: String) {
                assertEquals(opened.size, closed)
                if (profile) println("BENCH $scenario $stage firstMicros=$firstMicros firstBytes=$firstBytes readBytes=$read opens=${opened.size}")
            }
            try {
                val selected = bindSelection(view.choice(), { error("already checked") }, bind = { it.withSizes(pages(it, true)) },
                    register = { error("unexpected registration") })
                assertNotEquals("cancel", scenario)
                val count = when (scenario) {
                    "pick1" -> 1
                    "restoreNone" -> 0
                    else -> total
                }
                assertEquals(count, selected.size)
                assertEquals(selected.map { it.gid }, opened)
                assertEquals(count.toLong() * size, read)
                assertEquals(read, progress)
                report("bound")
                for (book in selected) {
                    val files = book.verifyPages(pages(book, false)).files
                    val digest = packFiles(book.gid, files, OutputStream.nullOutputStream(), { open(it.uri) }) {}
                    book.verifyContent(digest)
                }
                assertEquals(count * 2L * size, read)
                report("packed")
            } catch (e: CancellationException) {
                assertEquals("cancel", scenario)
                assertEquals(cancelAt, read)
                assertEquals(read, progress)
                assertEquals(17, opened.size)
                assertEquals(chosen, view.selected)
                report("cancelled")
            }
        }
    }
}
