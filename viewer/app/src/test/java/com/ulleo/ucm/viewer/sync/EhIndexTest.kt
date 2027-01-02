package com.ulleo.ucm.viewer.sync

import com.ulleo.ucm.viewer.protocol
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.nio.file.Files
import org.junit.Assert.*
import org.junit.Test

class EhIndexTest {
    @Test fun noLastWriterWinsForRepeatedOrBlankFolderNames() {
        for (values in listOf(listOf("1-a", "1-b"), listOf("1-b", "1-a", "", "1-b"))) {
            val names = DownloadFolders()
            for (value in values) names.record("1", value)
            for (value in listOf("", "2-a", "2-a", "  ")) names.record("2", value)
            assertEquals(mapOf("2" to "2-a"), names.verified())
            assertTrue(names.issue("2").isEmpty())
            val records = listOf(EhBook("1", incomplete = names.issue("1")))
            val books = matchDownloads(records, listOf(EhEntry("path", "1-b", true)), names.verified())
            assertEquals("skip", compareBooks(books, listOf(SyncMatch("1", "new"))).single().kind)
            assertEquals("register", compareBooks(books, listOf(SyncMatch("1", "register"))).single().kind)
        }
    }

    @Test fun unknownDatabaseSidecarsAreNotOwnedByTheMainCopy() {
        val root = Files.createTempDirectory("viewer-copy-").toFile()
        val name = "eh-00000000-0000-0000-0000-000000000001.db"
        val copy = File(root, name)
        try {
            copy.writeText("private")
            for (suffix in listOf("-journal", "-wal", "-shm")) {
                val sidecar = File(root, name + suffix)
                sidecar.writeText("unexpected")
                assertThrows(IOException::class.java) {
                    discardDatabaseFiles(root, name, mapOf("owner" to "private")) { if (it.isFile) it.readText() else null }
                }
                assertEquals("unexpected", sidecar.readText())
                assertTrue(copy.exists())
                assertTrue(sidecar.delete())
            }
            val log = File(root, name + "-wal")
            log.writeText("log")
            val owners = mapOf("owner" to "private", "owner-wal" to "log")
            assertThrows(IOException::class.java) {
                var checks = 0
                discardDatabaseFiles(root, name, owners) {
                    if (it == log && ++checks == 2) it.writeText("replacement")
                    if (it.isFile) it.readText() else null
                }
            }
            assertEquals("replacement", log.readText())
            log.writeText("log")
            repeat(2) { discardDatabaseFiles(root, name, owners) { if (it.isFile) it.readText() else null } }
            assertFalse(log.exists())
            assertFalse(copy.exists())
        } finally {
            root.deleteRecursively()
        }
    }

    @Test fun replacementWithIdenticalSizeNameAndTimeCannotReuseAnApproval() {
        val entry = EhEntry("same-id", "001.jpg", false, 4, 100)
        fun capture(text: String) = pageManifest(EhBook("1"), listOf(entry), { it }, { text.byteInputStream() })
        val bound = capture("abcd")
        val saved = protocol.encodeToString(EhBook("1", kind = "new").withSizes(bound))
        val resumed = protocol.decodeFromString<EhBook>(saved)
        assertThrows(SourceChanged::class.java) { resumed.verifyPages(capture("zyxw")) }
        val inventory = pageManifest(resumed, listOf(entry), { it }, open = null)
        fun verifyPack(text: String) {
            var opened = 0
            val digest = packFiles(resumed.gid, resumed.verifyPages(inventory).files, ByteArrayOutputStream(), {
                opened++
                text.byteInputStream()
            }) {}
            assertEquals(1, opened)
            resumed.verifyContent(digest)
        }
        verifyPack("abcd")
        assertThrows(SourceChanged::class.java) { verifyPack("zyxw") }
    }

    @Test fun shortComputerDirectoryIsAnIssueEvenIfItCouldBeRegistered() {
        val matches = listOf("register", "existing", "packed").mapIndexed { i, kind ->
            protocol.decodeFromString<SyncMatch>("""{"gid":"${i + 1}","kind":"$kind","pages":1}""")
        }
        val books = matches.map { EhBook(it.gid, pages = 2) }
        assertTrue(compareBooks(books, matches).all { it.kind == "skip" && it.reason.contains("页") })
        val kinds = matches.map { it.kind }
        assertEquals(kinds, compareBooks(books.map { it.copy(pages = 1) }, matches).map { it.kind })
        assertEquals(kinds, compareBooks(books.map { it.copy(pages = 0) }, matches).map { it.kind })
        assertEquals("packed", compareBooks(listOf(books.last()), listOf(matches.last().copy(pages = 0))).single().kind)
    }

    @Test fun requiresEvidenceOfCompletionAndRejectsConflicts() {
        val state = mapOf("state" to "3")
        assertEquals("", downloadEvidence(state).problem)
        assertEquals("", downloadEvidence(state + ("legacy" to "0"), mapOf("pages" to "20")).problem)
        assertEquals("", downloadEvidence(mapOf("iscompleted" to "true")).problem)
        assertEquals("", downloadEvidence(mapOf("downloadedpages" to "8"), mapOf("pages" to "8")).problem)
        for (record in listOf(emptyMap(), mapOf("state" to "2"), mapOf("status" to "unknown"),
            state + ("legacy" to "-1"), state + ("legacy" to "2"), state + ("completed" to "0"),
            state + ("downloadedpages" to "3"), state + ("status" to "downloading"),
            state + ("downloadstate" to "2"), mapOf("isfinished" to "false", "finished" to "true"),
            state + mapOf("finishedpages" to "8", "downloadedpages" to "7"), state + ("pages" to "9"))) {
            assertNotEquals(record.toString(), "", downloadEvidence(record, mapOf("pages" to "8")).problem)
        }
    }

    @Test fun downloadedCountCatchesMissingTailEvenWithoutATotalColumn() {
        for (name in listOf("downloadedpages", "finishedpages")) {
            val count = mapOf(name to "2")
            assertNotEquals("", downloadEvidence(count).problem)
            val evidence = downloadEvidence(count + ("state" to "3"))
            assertEquals(DownloadEvidence(2, ""), evidence)
            assertThrows(IOException::class.java) { checkedFiles(listOf(page("001.jpg")), evidence.pages) }
            assertEquals(2, checkedFiles(listOf(page("001.jpg"), page("002.jpg")), evidence.pages).size)
            assertNotEquals("", downloadEvidence(mapOf(name to "invalid", "state" to "3")).problem)
        }
    }

    @Test fun rejectsDatabaseAliasesBeforeConfirmationAndOnTheActualZipStream() {
        val sqlite = "SQLite format 3\u0000secret".encodeToByteArray()
        val image = EhEntry("image", "1.jpg", false, 30, 100)
        val other = EhEntry("another-id", "notes.txt", false, sqlite.size.toLong(), 100)
        fun source() = object : java.io.ByteArrayInputStream(sqlite) {
            override fun read(bytes: ByteArray, off: Int, len: Int) = super.read(bytes, off, minOf(3, len))
        }
        for (alias in listOf(other, other.copy(name = "2.jpg"))) {
            val error = assertThrows(IOException::class.java) {
                pageManifest(EhBook("1"), listOf(image, alias), { it }, {
                    if (it == "image") ByteArray(30).inputStream() else source()
                })
            }
            assertTrue(error.message.orEmpty().contains("SQLite"))
            val zip = ByteArrayOutputStream()
            assertThrows(IOException::class.java) {
                packFiles("1", listOf(EhFile(alias.id, alias.name, alias.size)), zip, { source() }) {}
            }
            java.util.zip.ZipInputStream(zip.toByteArray().inputStream()).use { assertNull(it.nextEntry) }
        }
    }

    @Test fun unknownMetadataGetsContentProofAtBindingResumeAndPack() {
        val complete = EhEntry("known", "1.jpg", false, 4, 100)
        val uncertain = EhEntry("same-id", "2.jpg", false)
        for (entry in listOf(uncertain, uncertain.copy(size = 4), uncertain.copy(modified = 100))) {
            fun capture(bytes: String) = pageManifest(EhBook("1"), listOf(complete, entry), { it }, {
                if (it == "known") "page".byteInputStream() else bytes.byteInputStream()
            })
            val bound = capture("abcd")
            val saved = protocol.encodeToString(EhBook("1", kind = "new").withSizes(bound))
            val resumed = protocol.decodeFromString<EhBook>(saved)
            assertEquals(bound, resumed.verifyPages(capture("abcd")))
            assertThrows(SourceChanged::class.java) { resumed.verifyPages(capture("zyxw")) }
            assertEquals(entry.size, bound.files.last().bytes)
            fun zip(text: String) = packFiles("1", bound.files, ByteArrayOutputStream(), {
                if (it.uri == "known") "page".byteInputStream() else text.byteInputStream()
            }) {}
            resumed.verifyContent(zip("abcd"))
            assertThrows(SourceChanged::class.java) { resumed.verifyContent(zip("zyxw")) }
        }
    }

    @Test fun joinsDirectNumericAndNamedFoldersOnceWithoutRequiringAPhoneCopyToRegister() {
        val records = (1..6).map { EhBook(it.toString()) } + EhBook("1")
        val directories = listOf("1", "2", "2-another", "3-title", "4", "5-other", "7", "noise", "3.jpg", "22manga")
            .map { EhEntry("folder:$it", it, true) } + EhEntry("file", "6", false)
        val books = matchDownloads(records, directories, mapOf("5" to "5-example"))
        assertEquals(7, books.size)
        assertTrue(books[0].problem.contains("重复"))
        assertTrue(books[1].problem.contains("多个"))
        assertEquals("title", books[2].title)
        assertEquals("folder:4", books[3].folder)
        assertTrue(books[4].incomplete.contains("目录名"))
        assertTrue(books[5].hasRecord && books[5].problem.isEmpty() && books[5].incomplete.isNotEmpty())
        assertFalse(books[6].hasRecord)
    }

    private fun page(name: String, size: Long = 1234L) = EhEntry("file:$name", name, false, size)

    @Test fun filesRespectAttachmentAndImageBoundaries() {
        val files = checkedFiles(listOf(page("2.jpg", -1), page(".nomedia"), page("1.png"),
            page("ComicInfo.xml"), page("note.txt"), EhEntry("ignored", "3.jpeg", true)), 2)
        assertEquals(listOf("1.png", "2.jpg", "ComicInfo.xml", "note.txt"), files.map { it.name })
        assertEquals(-1L, files[1].size)
        val invalid = listOf(
            listOf(page("section.txt")), listOf(page("1.jpg", 0)), listOf(page("1.jpg"), page("3.png")),
            listOf(page("0.jpg"), page("1.png"), page("2.jpg.part")),
            listOf(page("page.jpg"), page("PAGE.JPG")), listOf(page("p/a.jpg")),
            listOf(page("CON.jpg")), listOf(page("1.jpg", 1L + (8L shl 30))),
            listOf(page("e\u0301.jpg"), page("é.jpg")),
        )
        for (entries in invalid) assertThrows(IOException::class.java) { checkedFiles(entries, 0) }
        assertThrows(IOException::class.java) { checkedFiles(listOf(page("1.jpg")), 2) }
    }

    @Test fun filteredSelectionAndCountsScaleBeyondOneLazyListViewport() {
        val records = (1..3000).map { EhBook(it.toString(), title = "书名 $it", kind = if (it == 20) "packed" else "new") }
        val view = SyncState().preview(records, emptySet())
        val chosen = view.select(records.selectableIds(), true)
        val all = chosen.selected
        assertEquals(2999, all.size)
        assertFalse("20" in all)
        val filtered = records.matching("ehv:29")
        assertEquals(111, filtered.size)
        assertEquals(filtered, records.matching("  书名 29"))
        val cleared = chosen.select(filtered.selectableIds(), false)
        assertEquals(2888, cleared.selected.size)
        assertEquals(all, cleared.select(filtered.selectableIds(), true).selected)
        assertEquals("原件 1.0 KB · 1 本大小未知", originals(listOf(EhBook("1", kind = "register"),
            EhBook("2", kind = "restore", bytes = 1024L), EhBook("3", kind = "new"))))
    }

    @Test fun suspendedBatchAndTerminalGroupsUseReceiptsNotPosition() {
        val state = SyncState(phase = SyncPhase.Offline, recovered = true,
            books = listOf(EhBook("1", kind = "register"), EhBook("2", kind = "restore"), EhBook("3", kind = "new")),
            results = mapOf("2" to SyncResult("2", true), "3" to SyncResult("3", false)))
        assertEquals("上次同步未完成 · 已成功 1 本", state.shortcut())
        assertEquals("成功 1 本，失败 1 本，未处理 1 本。", state.stopSummary())
        val groups = state.groups()
        assertEquals("1", groups.getValue("未处理").single().gid)
        assertEquals("2", groups.getValue("已补回原件").single().gid)
        assertEquals("3", groups.getValue("失败").single().gid)
        assertTrue(state.copy(phase = SyncPhase.Stopped, cleanup = "电脑待清理").shortcut().contains("待清理"))
    }
}
