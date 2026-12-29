package com.ulleo.ucm.viewer.shelf

import com.ulleo.ucm.viewer.*
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class ShelfTest {
    @get:Rule val disk = TemporaryFolder()
    private val history = History()
    private val library = ViewerLibrary("workspace", "target", "online", false)
    private val remote = object : ViewerRemote {
        override var computerId = "computer"
        override var library = this@ShelfTest.library
        override val cacheDir: File get() = disk.root
        val replies = ArrayDeque<String>()
        override suspend fun post(path: String, body: String): String {
            val next = replies.removeFirst()
            if (!next.startsWith("{")) throw ViewerFailure(next, "请重试")
            return next
        }
        val covers = ArrayDeque<ViewerBytes>()
        override suspend fun fetch(path: String, body: String) = covers.removeFirst()
    }
    private val rain = Card("book:5", "雨", listOf(Member("5", "rain")), groupIds = listOf("乙"))
    private val one = Member("1", "one")
    private val two = Member("2", "two")
    private val seasons = Card("series:1", "四季", listOf(one, two), "1", groupIds = listOf("甲", "乙"))

    @Test fun filterAndPinKnownGroupsWithoutMovingTheShelfOrDuplicatingEntries() {
        val first = Group("甲", "作者 A", "folder")
        val other = Group("乙", "社团 AB", "folder")
        val last = Group("丙", "多作者", "multiple")
        val browse = Browse(history)
        browse.show(Catalog("1", listOf(seasons, rain),
            listOf(Group("pending", "待整理", "pending"), first, other, last)))
        val favorites = setOf("丙", "乙", "pending", "已移除")
        assertEquals(listOf(Updates, Recent, other, last, first), browse.categories("", favorites))
        assertEquals(listOf(other, first), browse.categories(" a ", favorites))
        assertEquals(listOf(last, first), browse.categories("作者", favorites))
        assertTrue(browse.categories("待整理", favorites).isEmpty())
        assertTrue(browse.categories("四季", favorites).isEmpty())
        assertEquals(listOf(Updates, Recent, first, other, last), browse.categories(" ", emptySet()))
        assertEquals(listOf(seasons, rain), browse.cards)
        assertEquals(Updates, browse.category)
    }

    private fun page(
        cards: List<Card>, id: String = "s1", cursor: String = "", version: String = "v1",
        removed: String = "[]", scan: Long = 0, unchanged: Boolean = false,
    ) = """{"library":${protocol.encodeToString(remote.library)},"version":"$version","snapshotId":"$id",
        "unchanged":$unchanged,"cursor":"$cursor","groups":[],"cards":${protocol.encodeToString(cards)},
        "scan":$scan,"removed":$removed}"""

    @Test fun firstBatchIsUsableThenOnlyACompleteSnapshotIsStoredAndFiltered() = runBlocking {
        val shelf = Shelf(remote, history)
        remote.replies.add(page(listOf(seasons), cursor = "s1.1"))
        remote.replies.add(page(listOf(rain)))
        var early: Catalog? = null
        val catalog = shelf.refresh(null) { early = it }
        assertEquals(listOf(seasons), early?.cards)
        assertEquals(listOf(seasons), catalog.group("甲"))
        assertEquals(listOf(seasons, rain), catalog.group("乙"))
        assertEquals(catalog, Shelf(remote, history).cachedCatalog())
    }

    @Test fun coldShelfPreviewsOnlyTheLastCommittedIndexBeforeLoadingTheWholeCatalog() = runBlocking {
        val books = List(128) { rain.copy(cardId = "book:$it") }
        val shelf = Shelf(remote, history)
        remote.replies.add(page(books))
        val complete = shelf.refresh(null)
        remote.replies.add(page(listOf(seasons), cursor = "s1.1", version = "v2"))
        remote.replies.add("offline")
        assertTrue(runCatching { shelf.refresh(complete) }.isFailure)
        val window = Browse(history)
        val reopened = Shelf(remote, history).cachedCatalog { preview ->
            window.show(preview)
            assertTrue(window.cards.isNotEmpty() && window.cards.size < books.size)
            assertEquals(books.take(window.cards.size), window.cards)
            assertEquals("", window.catalog?.version)
            window.open(window.cards.first())
        }
        assertEquals(books.first(), window.detail)
        assertEquals(complete, reopened)
        remote.library = library.copy(targetId = "other")
        assertNull(Shelf(remote, history).cachedCatalog { fail("不同书库不可预览") })
    }

    @Test fun interruptedOrMixedBatchesCannotReplaceCatalogOrClearReadMarks() = runBlocking {
        val shelf = Shelf(remote, history)
        history.displayed(ReadingProgress("one", "1", 2, 3, 1, false))
        remote.replies.add(page(listOf(seasons)))
        val old = shelf.refresh(null)
        val cleanup = """[{"pathId":"one","scan":2}]"""
        for (problem in listOf("expired", "offline", page(listOf(rain), id = "other", scan = 2, version = "v2"))) {
            remote.replies.add(page(listOf(seasons), version = "v2", cursor = "s1.2", scan = 2, removed = cleanup))
            remote.replies.add(problem)
            val result = runCatching { shelf.refresh(old) { fail("保留旧版") } }
            assertTrue(result.exceptionOrNull() is ViewerFailure)
            assertEquals(old, Shelf(remote, history).cachedCatalog())
            assertTrue(history.isRead(one))
        }
        remote.replies.add(page(listOf(rain), version = "v3"))
        shelf.refresh(old)
        assertTrue(history.isRead(one))
    }

    @Test fun scanCanCleanOnlyOlderExplicitlyRemovedRegistrationsEvenWhenCatalogIsUnchanged() = runBlocking {
        val entries = mutableMapOf<String, String?>()
        val device = History(entries, entries::putAll)
        val shelf = Shelf(remote, device)
        device.displayed(ReadingProgress("one", "1", 4, 4, 1, true))
        device.displayed(ReadingProgress("two", "2", 3, 4, 2, false))
        remote.replies.add(page(listOf(seasons)))
        val old = shelf.refresh(null)
        val cleanup = """[{"pathId":"one","scan":2},{"pathId":"two","scan":2}]"""
        remote.replies.add(page(emptyList(), scan = 2, removed = cleanup, unchanged = true))
        assertEquals(old, shelf.refresh(old))
        val restored = History(entries, entries::putAll)
        assertFalse(restored.isRead(one))
        assertTrue(restored.isRead(two))
    }

    @Test fun cacheAndProgressStayInOneComputerWorkspaceAndTargetAcrossRestart() = runBlocking {
        remote.replies.add(page(listOf(seasons)))
        val previous = Shelf(remote, history).refresh(null)
        val original = remote.shelfId()
        for (switch in listOf(library.copy(targetId = "different"), library.copy(workspaceId = "different"), library)) {
            remote.library = switch
            if (switch == library) remote.computerId = "another"
            assertNotEquals(original, remote.shelfId())
            assertNull(Shelf(remote, history).cachedCatalog())
        }
        remote.computerId = "computer"
        remote.library = library.copy(epoch = "restarted")
        assertEquals(original, remote.shelfId())
        assertEquals(previous, Shelf(remote, history).cachedCatalog())
    }

    @Test fun detailsValidateCardIdentityAndRetainOnlyReadOnlyOfflineData() = runBlocking {
        val shelf = Shelf(remote, history)
        val changed = seasons.copy(title = "四季 · 新", members = listOf(
            one.copy(status = "packed", readable = true),
            two.copy(status = "organized", reason = "未入库"),
        ))
        remote.replies.add("""{"version":"d1","unchanged":false,"card":${protocol.encodeToString(changed)}}""")
        assertEquals(changed, shelf.detail(seasons.cardId).card)
        remote.replies.add("""{"version":"d1","unchanged":true}""")
        assertEquals(changed, shelf.detail(seasons.cardId).card)
        remote.replies.add("offline")
        val cached = Shelf(remote, history).detail(seasons.cardId)
        assertEquals("四季 · 新", cached.card.title)
        assertNull(history.plan(cached.card).start)
        assertTrue(cached.message.isNotBlank())
        remote.replies.add("gone")
        assertEquals("gone", (runCatching { shelf.detail(seasons.cardId) }.exceptionOrNull() as ViewerFailure).code)
        remote.replies.add("""{"version":"d2","unchanged":false,"card":${protocol.encodeToString(rain)}}""")
        assertTrue(runCatching { shelf.detail(seasons.cardId) }.exceptionOrNull() is ViewerFailure)
    }

    @Test fun newerCoversReplaceOlderVersionsAndDiskPressureRetainsCatalogAndRecentArt() = runBlocking {
        val shelf = Shelf(remote, history, budget = 1600)
        remote.replies.add(page(listOf(seasons)))
        val expected = shelf.refresh(null)
        val image = ByteArray(600) { 12 }
        val newer = ByteArray(600) { 16 }
        remote.covers.add(ViewerBytes(image, "v1"))
        assertArrayEquals(image, shelf.cover("a"))
        remote.covers.add(ViewerBytes(newer, "v2"))
        assertArrayEquals(newer, shelf.cover("a"))
        remote.covers.add(ViewerBytes(image, "v1"))
        shelf.cover("b")
        remote.covers.add(ViewerBytes(byteArrayOf(), unchanged = true))
        assertArrayEquals(newer, shelf.cover("a"))
        remote.covers.add(ViewerBytes(image, "v3"))
        shelf.cover("c")
        val offline = Shelf(remote, history, budget = 1600)
        assertEquals(expected, offline.cachedCatalog())
        assertArrayEquals(newer, offline.cover("a", offline = true))
        assertArrayEquals(image, offline.cover("c", offline = true))
        assertNull(offline.cover("b", offline = true))
    }

    @Test fun detailAndBackgroundReturnKeepTheOriginalCardUntilShelfResumesOrRecentIsReselected() {
        val window = Browse(history)
        history.displayed(ReadingProgress("one", "1", 1, 4, 0, false))
        history.displayed(ReadingProgress("rain", "5", 1, 5, 0, false))
        window.show(Catalog("v1", listOf(seasons, rain), emptyList()))
        assertEquals(listOf(seasons, rain), window.cards)
        window.select(Recent)
        assertEquals(listOf(rain, seasons), window.cards)
        window.open(seasons)
        history.displayed(ReadingProgress("two", "2", 2, 6, 0, false))
        window.resume()
        window.back()
        assertEquals(listOf(rain, seasons), window.cards)
        assertEquals(seasons.cardId, window.focus)
        window.resume()
        assertEquals(listOf(seasons, rain), window.cards)
        history.displayed(ReadingProgress("rain", "5", 2, 5, 0, false))
        window.select(Recent)
        assertEquals(listOf(rain, seasons), window.cards)
    }

    @Test fun lateCoverCannotReplaceANewerImageInTheSameLibrary() = runBlocking {
        val started = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val old = byteArrayOf(1)
        val updated = byteArrayOf(2)
        val shelf = Shelf(object : ViewerRemote by remote {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                return if (started.complete(Unit)) {
                    release.await()
                    ViewerBytes(old, "old")
                } else ViewerBytes(updated, "new")
            }
        }, history)
        val delayed = async { shelf.cover("same") }
        started.await()
        assertArrayEquals(updated, shelf.cover("same"))
        release.complete(Unit)
        assertArrayEquals(updated, delayed.await())
        assertArrayEquals(updated, shelf.cover("same", offline = true))
    }
}
