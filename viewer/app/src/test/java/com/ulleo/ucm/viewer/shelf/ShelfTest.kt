package com.ulleo.ucm.viewer.shelf

import com.ulleo.ucm.viewer.*
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import org.json.JSONObject

class ShelfTest {
    @get:Rule val disk = TemporaryFolder()
    private val history = History()
    private val library = ViewerLibrary("workspace", "target", "online", false)
    private val remote = object : ViewerRemote {
        override var computerId = "computer"
        override var library = this@ShelfTest.library
        override val cacheDir: File get() = disk.root
        val requests = mutableListOf<JSONObject>()
        val replies = ArrayDeque<String>()
        override suspend fun post(path: String, body: String): String {
            requests.add(JSONObject(body))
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

    @Test fun randomChoicesUseWholeWorksFromTheCompleteLibraryOnly() {
        val root = Browse(history)
        val readable = rain.copy(members = listOf(rain.members.single().copy(readable = true)))
        val series = seasons.copy(members = listOf(one, two.copy(readable = true)))
        val both = seasons.copy(members = seasons.members.map { it.copy(readable = true) })
        val preview = Catalog("", listOf(readable, series), emptyList())
        root.show(preview)
        assertTrue(root.randomChoices().isEmpty())
        root.show(preview.copy(version = "1", cards = listOf(rain, series)))
        root.select(Recent)
        assertTrue(root.cards.isEmpty())
        assertEquals(listOf(series), root.randomChoices())
        root.openRandom(root.randomChoices())
        assertEquals(series, root.detail)
        root.back()
        assertEquals(Recent, root.category)
        assertTrue(root.cards.isEmpty())
        root.show(preview.copy(version = "2", cards = listOf(readable, both)))
        assertEquals(listOf(readable, both), root.randomChoices())
        root.show(preview.copy(version = "3", cards = listOf(rain)))
        root.openRandom(root.randomChoices())
        assertNull(root.detail)
    }

    @Test fun randomDetailReturnsToOriginalFolderOrSearchWithItsFocus() {
        val root = Browse(history)
        val readable = rain.copy(members = listOf(rain.members.single().copy(readable = true)))
        val folder = Group("甲", "春", "folder")
        root.show(Catalog("v1", listOf(seasons, readable), listOf(folder)))
        root.select(folder)
        val results = Browse(history, ShelfSearch("四季"))
        results.show(Catalog("v2", listOf(seasons), emptyList()))
        for (page in listOf(root, results)) {
            page.openRandom(root.randomChoices())
            assertEquals(readable, page.detail)
            page.back()
            assertEquals(listOf(seasons), page.cards)
            assertEquals(seasons.cardId, page.focus)
        }
        assertEquals(folder, root.category)
        assertEquals("四季", results.search?.query)
    }

    @Test fun pinnedTagSearchIsSeparateFromTheLocalFolderFilter() {
        val first = Group("甲", "作者 A", "folder")
        val other = Group("乙", "社团 AB", "folder")
        val last = Group("丙", "多作者", "multiple")
        val browse = Browse(history)
        browse.show(Catalog("1", listOf(seasons, rain),
            listOf(Group("pending", "待整理", "pending"), first, other, last)))
        val tag = ShelfTag("other", "cool", "清凉")
        val shortcut = browse.categories("", listOf(tag))[2]
        assertEquals("pinned", shortcut.kind)
        assertEquals(tag, shortcut.tag)
        assertEquals(listOf(Updates, Recent, shortcut, first, other, last), browse.categories("", listOf(tag)))
        assertEquals(listOf(first, other), browse.categories(" a ", listOf(tag)))
        assertEquals(listOf(first, last), browse.categories("作者", listOf(tag)))
        assertEquals(listOf(shortcut), browse.categories("清", listOf(tag)))
        assertEquals(listOf(shortcut), browse.categories("COOL", listOf(tag)))
        assertTrue(browse.categories("待整理").isEmpty())
        assertTrue(browse.categories("四季").isEmpty())
        assertEquals(listOf(Updates, Recent, first, other, last), browse.categories(" "))
        assertEquals(listOf(seasons, rain), browse.cards)
        assertEquals(Updates, browse.category)
    }

    @Test fun olderGroupLabelsDiscardImagesWithoutChangingTheFilter() {
        val image = "![图](data:image/png;base64,ABCD)"
        val old = Group("乙", "风${image}景", "folder")
        val browse = Browse(history)
        browse.show(Catalog("v", listOf(rain), listOf(old.copy(groupId = "甲", name = image), old)))
        val groups = browse.categories("")
        assertEquals(old.copy(name = "风景"), groups[3])
        assertEquals("未命名分组", groups[2].name)
        assertTrue(browse.categories("base64").isEmpty())
        browse.select(groups[3])
        assertEquals(listOf(rain), browse.cards)
    }

    @Test fun distinctFoldersRetainTheirNamesEvenWhenTheyShareATag() {
        val author = ShelfTag("artist", "alpha", "甲")
        val first = Group("甲", "甲 (alpha)", "folder", author)
        val other = Group("乙", "alpha", "folder", author)
        val browse = Browse(history)
        browse.show(Catalog("1", listOf(seasons, rain), listOf(first, other)))
        assertEquals(listOf(first, other), browse.categories("甲"))
        assertNotEquals(first.label, other.label)
        val illustrated = other.copy(groupId = "丙", tag = author.copy(nameHash = "a".repeat(64)))
        assertNotEquals(other.label, illustrated.label)
        assertTrue(illustrated.label.contains("原名带图"))
        browse.select(first)
        assertEquals(listOf(seasons), browse.cards)
        browse.select(other)
        assertEquals(listOf(seasons, rain), browse.cards)
        assertTrue(remote.requests.isEmpty())
    }

    @Test fun legacyCatalogIsReadableOfflineButCannotValidateMissingGroupTags() = runBlocking {
        val shelf = Shelf(remote, history)
        val old = """{"version":"v1","cards":[],"groups":[{"groupId":"甲","name":"alpha","kind":"folder"}]}"""
        shelf.cache.store("catalog", old.encodeToByteArray())
        val cached = shelf.cachedCatalog()!!
        assertEquals("alpha", cached.groups.single().name)
        val updated = page(listOf(seasons)).replace("\"groups\":[]",
            """"groups":[{"groupId":"甲","name":"alpha","kind":"folder","tag":{"namespace":"artist","name":"alpha"}}]""")
        remote.replies.add(updated)
        val result = shelf.refresh(cached)
        assertEquals("", remote.requests.single().getString("version"))
        assertEquals("alpha", result.groups.single().tag?.name)
        remote.replies.add(page(emptyList(), unchanged = true))
        assertEquals(result, shelf.refresh(shelf.cachedCatalog()))
        assertEquals("v1", remote.requests.last().getString("version"))
    }

    private fun page(
        cards: List<Card>, id: String = "s1", cursor: String = "", version: String = "v1",
        removed: String = "[]", scan: Long = 0, unchanged: Boolean = false,
    ) = """{"library":${protocol.encodeToString(remote.library)},"version":"$version","snapshotId":"$id",
        "unchanged":$unchanged,"cursor":"$cursor","groups":[],"cards":${protocol.encodeToString(cards)},
        "scan":$scan,"removed":$removed}"""

    @Test fun tagSearchSendsOnlyTheExactKeyAndCannotReplaceTheLibraryOrClearHistory() = runBlocking {
        val shelf = Shelf(remote, history)
        val author = ShelfTag("artist", "alpha", "译名", "icon-hash")
        val filter = ShelfSearch(author)
        val byTitle = ShelfSearch("alpha")
        remote.replies.add(page(listOf(seasons, rain)))
        val library = shelf.refresh(null)
        history.displayed(ReadingProgress("one", "1", 1, 2, 1, false))
        remote.replies.add(page(listOf(seasons), scan = 3, removed = """[{"pathId":"one","scan":3}]"""))
        val result = shelf.refresh(null, filter)
        val sent = remote.requests.last().getJSONObject("tag")
        assertEquals(setOf("namespace", "name"), sent.keys().asSequence().toSet())
        assertEquals("artist", sent.getString("namespace"))
        assertEquals("alpha", sent.getString("name"))
        assertTrue(history.isRead(one))
        assertEquals(0L, history.scan)
        assertEquals(library, shelf.cachedCatalog())
        assertEquals(result, shelf.cachedCatalog(ShelfSearch(author.copy(displayName = "新"))))
        assertNull(shelf.cachedCatalog(ShelfSearch(author.copy(namespace = "group"))))
        assertNull(shelf.cachedCatalog(byTitle))
        remote.replies.add(page(listOf(rain)))
        assertEquals(listOf(rain), shelf.refresh(null, byTitle).cards)
        assertEquals("alpha", remote.requests.last().getString("query"))
        assertFalse(remote.requests.last().has("tag"))
        remote.replies.add("invalid")
        assertEquals("unsupported", (runCatching { shelf.refresh(null, filter) }.exceptionOrNull() as ViewerFailure).code)
    }

    @Test fun anImageInTheOriginalNameIsNeverSentBackOrConfusedWithThePlainTag() = runBlocking {
        val shelf = Shelf(remote, history)
        val raw = "win![图](https://example.invalid/a.png)ter"
        val legacy = ShelfTag("tag", raw, "冬日")
        val clean = ShelfTag("tag", "winter", "冬日", nameHash = key(raw))
        val plain = clean.copy(nameHash = "")
        assertEquals(clean.key, legacy.key)
        assertNotEquals(clean.key, plain.key)
        val labels = TagLabels(listOf(clean, plain))
        assertEquals("冬日（winter，原名带图）", legacy.qualifiedLabel)
        assertEquals(legacy.qualifiedLabel, labels[clean])
        assertEquals("冬日（winter）", labels[plain])
        remote.replies.add(page(listOf(seasons)))
        val result = shelf.refresh(null, ShelfSearch(legacy))
        val sent = remote.requests.single().getJSONObject("tag")
        assertEquals("winter", sent.getString("name"))
        assertEquals(key(raw), sent.getString("nameHash"))
        assertFalse(sent.toString().contains("example.invalid"))
        assertEquals(result, shelf.cachedCatalog(ShelfSearch(clean)))
        assertNull(shelf.cachedCatalog(ShelfSearch(plain)))
    }

    @Test fun combinedSearchSendsOnlyDistinctKeysAndCachesEachIntersectionSeparately() = runBlocking {
        val shelf = Shelf(remote, history)
        val author = ShelfTag("artist", "alpha", "甲", "hash-of-image")
        val group = author.copy(namespace = "group")
        val filter = ShelfSearch("  四季 ", listOf(author, group, author))
        assertNull(filter.singleTag)
        remote.replies.add(page(listOf(seasons)))
        val result = shelf.refresh(null, filter)
        val request = remote.requests.single()
        assertEquals("四季", request.getString("query"))
        assertFalse(request.has("tag"))
        val keys = request.getJSONArray("tags")
        assertEquals(2, keys.length())
        for ((i, tag) in filter.tags.withIndex()) {
            val sent = keys.getJSONObject(i)
            assertEquals(setOf("name", "namespace"), sent.keys().asSequence().toSet())
            assertEquals(tag.namespace, sent.getString("namespace"))
            assertEquals(tag.name, sent.getString("name"))
        }
        assertEquals(result, shelf.cachedCatalog(ShelfSearch("四季", listOf(group, author.copy(displayName = "乙")))))
        assertNull(shelf.cachedCatalog(ShelfSearch("四季", listOf(group))))
        assertNull(shelf.cachedCatalog(ShelfSearch(selected = listOf(author, group))))
        assertNull(shelf.cachedCatalog(ShelfSearch("四季")))
        assertNull(shelf.cachedCatalog())
    }

    @Test fun offlineCountsRestoreChapterCoverIdsWithoutGrantingAccess() = runBlocking {
        val shelf = Shelf(remote, history)
        val packed = seasons.copy(members = seasons.members.map { it.copy(readable = true, status = "packed", pageCount = 4) })
        remote.replies.add("""{"version":"d","unchanged":false,"card":${protocol.encodeToString(packed)}}""")
        assertEquals("8", PageCounts(shelf, false).label(packed))
        val cached = shelf.detail(seasons.cardId, offline = true).card
        assertEquals(listOf("1", "2"), cached.members.map(Member::cover))
        assertTrue(cached.members.none { it.readable || it.notes.isNotEmpty() })
    }

    @Test fun countingPagesCannotReplaceNotesOrRequestThemInTheBackground() = runBlocking {
        val shelf = Shelf(remote, history)
        val packed = rain.copy(members = listOf(rain.members.first().copy(status = "packed", readable = true, pageCount = 8)))
        val rich = packed.copy(members = listOf(packed.members.first().copy(notes = "备注")))
        fun reply(card: Card) = """{"version":"d","unchanged":false,"card":${protocol.encodeToString(card)}}"""
        remote.replies.add(reply(rich))
        shelf.detail(rain.cardId)
        assertEquals("metadata", remote.requests.last().getString("operation"))
        remote.replies.add(reply(packed))
        assertEquals("8", PageCounts(shelf, false).label(packed))
        assertEquals("counts", remote.requests.last().getString("operation"))
        val cached = shelf.detail(rain.cardId, offline = true).card.members.single()
        assertEquals("备注", cached.notes)
        assertFalse(cached.readable)
    }

    @Test fun tagIconsAreVersionedImagesAndCannotUseAnotherLibraryCache() = runBlocking {
        val tag = ShelfTag("group", "one", "甲", "v1")
        val image = ViewerBytes(byteArrayOf(1, 2, 3), "v1", contentType = "image/png")
        remote.covers.add(image)
        suspend fun icon() = Shelf(remote, history).tagIcon(tag) { it.takeIf { bytes -> bytes.size == 3 } }
        assertArrayEquals(image.bytes, icon())
        assertArrayEquals(image.bytes, icon())
        val shelf = Shelf(remote, history)
        val name = "icon-" + key(tag.icon)
        shelf.cache.store(name, byteArrayOf(0))
        remote.covers.add(image.copy(bytes = byteArrayOf()))
        assertNull(icon())
        assertFalse(Shelf(remote, history).cache.contains(name))
        remote.covers.add(image)
        assertArrayEquals(image.bytes, icon())
        remote.library = library.copy(workspaceId = "another")
        remote.covers.add(image.copy(version = "v2"))
        assertNull(icon())
    }

    @Test fun nestedTagSearchReleasesOnlyTheOldResultsAndRestoresTheSelectedBook() {
        val results = Catalog("v", listOf(seasons, rain), emptyList())
        val root = Browse(history)
        root.show(results)
        root.open(rain)
        root.leaveForSearch()
        assertEquals(results, root.catalog)
        val search = Browse(history, ShelfSearch("雨"))
        search.show(results)
        search.open(rain)
        search.leaveForSearch()
        assertNull(search.catalog)
        assertTrue(search.cards.isEmpty())
        assertEquals(rain, search.detail)
        search.back()
        assertTrue(search.refresh > 0)
        search.show(results)
        assertEquals(rain.cardId, search.focus)
        assertEquals(results.cards, search.cards)
    }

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
