package com.ulleo.ucm.viewer.reader

import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.*
import java.io.File
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class ReaderTest {
    private val first = Member("1", "spring", readable = true)
    private val combined = Member("2", "summer", chapter = "2-3", readable = true)
    private val fourth = Member("4", reason = "未入库")
    private val special = Member("5", "winter", special = true, readable = true)
    private val series = listOf(first, combined, fourth, special)

    @Test fun continuesWithinChosenSeriesButExplicitChapterAlwaysStartsAtOne() = runBlocking {
        val reader = Reader(Desktop(), ReadingStart("seasons", combined, 18))
        val last = reader.start()
        val extra = reader.turn(last, 1)!!
        assertEquals(special, extra.book.member)
        assertEquals(1, extra.page)
        val previous = reader.turn(extra, -1)!!
        assertEquals(combined, previous.book.member)
        assertEquals(18, previous.page)
        assertEquals(17, reader.turn(previous, -1)!!.page)
        assertEquals(1, reader.chapter(combined).page)
        assertEquals("unavailable", runCatching { reader.chapter(fourth) }.code())
    }

    @Test fun partialLayoutRestoresAndTurnsWithOnlyTheRequiredDimensions() = runBlocking {
        val desktop = Desktop().apply { partial = true }
        val reader = Reader(desktop, ReadingStart("seasons", combined, 14))
        val start = reader.start()
        assertEquals(14, start.page)
        assertEquals(PageSize(600, 800, 1), start.size)
        assertEquals(listOf(14), desktop.targets)
        assertTrue(desktop.checks.isEmpty())
        desktop.problem = "busy"
        assertEquals("busy", runCatching { reader.turn(start, 1, prefetch = true) }.code())
        desktop.problem = null
        val next = reader.turn(start, 1, prefetch = true)!!
        assertEquals(PageSize(600, 800, 1), next.size)
        assertEquals(listOf(15 to true, 15 to true), desktop.checks)
        reader.prefetch(next, 0)
        assertEquals("img-15", reader.page(reader.turn(start, 1)!!, 0).imageId)
        assertEquals(listOf(15 to true, 15 to true, 15 to false), desktop.checks)
        reader.close()

        val back = Reader(desktop, ReadingStart("seasons", special))
        val previous = back.turn(back.start(), -1)!!
        assertEquals(18, previous.page)
        assertEquals(PageSize(600, 800, 1), previous.size)
        assertEquals(listOf(14, 1, -1), desktop.targets)
        assertEquals(3, desktop.checks.size)
    }

    @Test fun onlyAutomaticNavigationSkipsAConfirmedUnavailableVolume() = runBlocking {
        val desktop = Desktop()
        val reader = Reader(desktop, ReadingStart("seasons", first))
        val end = reader.start().copy(page = 4)
        for (failure in listOf("busy", "retry")) {
            desktop.problem = failure
            assertEquals(failure, runCatching { reader.turn(end, 1) }.code())
        }
        desktop.problem = "unavailable"
        assertEquals(special, reader.turn(end, 1)!!.book.member)
        assertEquals(special, Reader(desktop, ReadingStart("seasons", combined, 15)).start().book.member)
        val manual = Reader(desktop, ReadingStart("seasons", combined, manual = true))
        assertEquals("unavailable", runCatching { manual.start() }.code())
    }

    @Test fun preparedPageMustBeReauthorizedForThisOperationAndPackage() = runBlocking {
        val desktop = Desktop()
        val reader = Reader(desktop, ReadingStart("seasons", combined, 15))
        val next = reader.turn(reader.start(), 1)!!
        reader.prefetch(next, 0)
        desktop.problem = "offline"
        assertEquals("offline", runCatching { reader.page(next, 0) }.code())
        desktop.problem = "updated"
        assertEquals("updated", runCatching { reader.page(next, 0) }.code())
        desktop.problem = null
        assertEquals("img-16", reader.page(next, 0).imageId)
        desktop.problem = "late"
        assertEquals("invalid", runCatching { reader.page(next.copy(page = 17), 0) }.code())
    }

    @Test fun reopensWithoutReusingAPreparedPage() = runBlocking {
        val desktop = Desktop()
        val start = ReadingStart("seasons", combined, 15)
        val reader = Reader(desktop, start)
        val now = reader.start()
        val next = reader.turn(now, 1)!!
        reader.prefetch(next, 0)
        desktop.problem = "updated"
        assertEquals("updated", runCatching { reader.page(next, 0) }.code())
        desktop.problem = null
        val reopened = reader.reopen(start)
        assertEquals(15, reopened.page)
        desktop.problem = "bad_page" // check would still pass, only fresh binary fetch fails.
        assertEquals("bad_page", runCatching { reader.page(reader.turn(reopened, 1)!!, 0) }.code())
        reader.close()
    }

    @Test fun reusingTheSamePathForAnotherGidNeverTransfersOrOverwritesProgress() {
        val disk = mutableMapOf<String, String?>()
        val old = first.copy(bookId = "ehv:42")
        val other = first.copy(bookId = "local:42")
        val book = Card("book", "雨", listOf(old))
        val replaced = book.copy(members = listOf(other))
        val history = History(disk, disk::putAll)
        fun read(member: Member, page: Int, scan: Long) {
            val data = Session("s", "pkg", scan, listOf(member), 4, false, List(4) { PageSize(10, 20, 1) })
            val pos = Position(Book(member, data), page)
            history.displayed(Viewport(100, 200, Layout.Whole).progress(pos, 0, ""))
        }
        read(old, 3, 1)
        assertFalse(history.isRead(other))
        assertNull(history.plan(replaced).resume)
        assertTrue(history.recent(listOf(replaced)).isEmpty())
        read(other, 2, 2)
        val restored = History(disk, disk::putAll)
        assertEquals(3, restored.plan(book).resume?.page)
        assertEquals(2, restored.plan(replaced).resume?.page)
        restored.scanned(2, listOf(Removal(first.pathId, 2)))
        assertFalse(History(disk).isRead(old))
        assertTrue(History(disk).isRead(other))
    }

    @Test fun resumeRestoresOnlyTheSameImageAndCompletesOnlyAtTheBottom() = runBlocking {
        val start = ReadingStart("seasons", first, 4, "same", .25f)
        val reader = Reader(Desktop(), start)
        val page = reader.start()
        val view = Viewport(600, 400, Layout.Strip)
        assertEquals(200, view.restore(page, start, "same"))
        assertEquals(0, view.restore(page, start, "new"))
        assertFalse(view.progress(page, 200, "same").finished)
        assertEquals(ReadingProgress("spring", "1", 4, 4, 14, true, "same", .5f),
            view.progress(page, 400, "same"))
        assertEquals(1, reader.reopen(start.copy(page = 15)).page)
        assertEquals(1, Reader(Desktop(), start.copy(page = 15)).start().page)
    }

    @Test fun tvScrollCoversEightyPercentAndWaitsAtTheEdgeBeforeTurning() = runBlocking {
        val reader = Reader(Desktop(), ReadingStart("seasons", combined, 2))
        val page = reader.start()
        val tv = Viewport(600, 400, Layout.Width)
        assertEquals(320, tv.verticalStep(page, 0, 1))
        assertEquals(400, tv.verticalStep(page, 320, 1))
        assertNull(tv.verticalStep(page, 400, 1))
        assertEquals(400, tv.bottom(reader.turn(page, -1)!!))
        assertEquals(80, tv.verticalStep(page, 400, -1))
        assertNull(Viewport(600, 400, Layout.Whole).verticalStep(page, 0, 1))
    }

    @Test fun tallPageCanOpenResolveAndShowItsLastPart() = runBlocking {
        val size = PageSize(1, 65536 * 4096 + 1, 65537)
        val desktop = Desktop().apply { partial = true; customSize = size }
        val reader = Reader(desktop, ReadingStart("seasons", first))
        val firstPage = reader.start()
        assertEquals(size, firstPage.size)
        val page = reader.jump(firstPage, 3)
        assertEquals(size, page.size)
        val view = Viewport(1080, 1920, Layout.Strip)
        val last = view.slices(page, -view.bottom(page)).single()
        assertEquals(65536, last.part)
        assertEquals(view.height, last.bottom)
        assertTrue(last.top < 0)
        assertEquals("img-3", reader.page(page, last.part).imageId)
        val whole = Viewport(1080, 30, Layout.Whole).slices(page, 0)
        assertEquals((0 until 30).toList(), whole.map { it.top })
        assertEquals(30, whole.last().bottom)
        desktop.customSize = PageSize(10, 1, 2)
        assertEquals("invalid", runCatching { reader.jump(firstPage, 4) }.code())
        desktop.customSize = PageSize(0, 0, 1)
        assertEquals(1, reader.jump(firstPage, 4).size.parts)
    }

    @Test fun visibleSlicesFollowServerBoundariesWithoutGaps() = runBlocking {
        val reader = Reader(Desktop().apply { tall = true }, ReadingStart("seasons", combined))
        val page = reader.start()
        val view = Viewport(300, 500, Layout.Strip)
        // [0, 2001), [2001, 4002), [4002, 6003) -> 1001, 2001, 3002.
        val pieces = view.slices(page, -998)
        assertEquals(listOf(0, 1), pieces.map { it.part })
        assertEquals(3, pieces.first().bottom)
        assertEquals(3, pieces.last().top)
        assertEquals(1003, pieces.last().bottom)
        assertEquals(listOf(2), view.slices(page, -2490).map { it.part })
    }

    @Test fun automaticTurnRechecksPreparedChapterAndSkipsOnlyWhenUnavailable() = runBlocking {
        val desktop = Desktop()
        val reader = Reader(desktop, ReadingStart("seasons", first, 4))
        val end = reader.start()
        val prepared = reader.turn(end, 1, prefetch = true)!!
        reader.prefetch(prepared, 0)
        for (failure in listOf("busy", "retry")) {
            desktop.problem = failure
            assertEquals(failure, runCatching { reader.turn(end, 1) }.code())
        }
        desktop.problem = "unavailable"
        assertEquals("unavailable", runCatching { reader.chapter(combined) }.code())
        assertEquals(special, reader.turn(end, 1)!!.book.member)
    }

    @Test fun nearChapterEndCanPrepareButCannotDisplayWithoutANewCheck() = runBlocking {
        val desktop = Desktop()
        val reader = Reader(desktop, ReadingStart("seasons", combined, 18))
        val last = reader.start()
        val pending = reader.turn(last, 1, prefetch = true)!!
        reader.prefetch(pending, 0)
        desktop.problem = "offline"
        assertEquals("offline", runCatching { reader.turn(last, 1) }.code())
        desktop.allowBinary = false
        desktop.problem = null
        val next = reader.turn(last, 1)!!
        assertEquals("img-1", reader.page(next, 0).imageId)
        reader.close()
        assertTrue(desktop.sessions.isEmpty())
    }

    @Test fun chapterEntryChecksOnlyTheExactPreparedPartOnceWithinTheCurrentTurn() = runBlocking {
        for (direction in listOf(1, -1)) {
            val desktop = Desktop().apply { partial = true; tall = true }
            val start = if (direction > 0) ReadingStart("seasons", first, 4) else ReadingStart("seasons", combined)
            var now = 0L
            val reader = Reader(desktop, start) { now }
            val from = reader.start()
            val target = reader.turn(from, direction, prefetch = true)!!
            val part = if (direction > 0) 0 else 2
            reader.prefetch(target, part)
            reader.prefetch(target, 1)
            desktop.allowBinary = false
            suspend fun turn() = reader.turn(from, direction)!!
            val arrived = turn()
            assertEquals("img-${target.page}", reader.page(arrived, part).imageId)
            assertEquals(listOf(part), desktop.checkedParts)

            // An independent read, different slice, expired entry, or a
            // different operation must not inherit that one-time check.
            suspend fun rejected(pos: Position, requested: Int = part) {
                desktop.problem = "updated"
                assertEquals("updated", runCatching { reader.page(pos, requested) }.code())
                desktop.problem = null
            }
            rejected(arrived)
            rejected(turn(), 1)
            rejected(turn().copy())
            val expired = turn()
            now += 30_000_000_000L
            rejected(expired)
            val separate = turn()
            async { rejected(separate) }.await()
            reader.close()
        }
    }

    @Test fun cancelledChapterPrefetchClosesALateOpenWithoutRevivingTheReader() = runBlocking {
        val desktop = Desktop()
        val opened = CompletableDeferred<Unit>()
        val reply = CompletableDeferred<Unit>()
        val slow = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                val result = desktop.post(path, body)
                if (path == "open" && JSONObject(body).optBoolean("prefetch")) {
                    opened.complete(Unit)
                    withContext(NonCancellable) { reply.await() }
                }
                return result
            }
        }
        val reader = Reader(slow, ReadingStart("seasons", first, 4))
        val last = reader.start()
        val pending = async { reader.turn(last, 1, prefetch = true) }
        opened.await()
        pending.cancel()
        reader.close()
        reply.complete(Unit)
        pending.join()
        assertTrue(pending.isCancelled)
        assertTrue(desktop.sessions.isEmpty())
    }

    @Test fun canceledTransferCannotSupplyAStalePageAfterAJump() = runBlocking {
        val desktop = Desktop()
        val reader = Reader(desktop, ReadingStart("seasons", combined, 15))
        val original = reader.start()
        desktop.delaySixteen = true
        val delayed = async { reader.prefetch(original.copy(page = 16), 0) }
        desktop.inFlight.await()
        delayed.cancel()
        val jumped = reader.page(original.copy(page = 4), 0)
        assertEquals("img-4", jumped.imageId)
        desktop.release.complete(Unit)
        delayed.join()
        desktop.problem = "bad_page"
        assertEquals("bad_page", runCatching { reader.page(original.copy(page = 16), 0) }.code())
    }

    private fun Result<*>.code() = (exceptionOrNull() as? ViewerFailure)?.code

    private inner class Desktop : ViewerRemote {
        var problem: String? = null
        var tall = false
        var customSize: PageSize? = null
        private fun size() = JSONObject(kotlinx.serialization.json.Json.encodeToString(
            customSize ?: if (tall) PageSize(600, 6003, 3) else PageSize(600, 800, 1)
        ))
        var partial = false
        val targets = mutableListOf<Int>()
        val checks = mutableListOf<Pair<Int, Boolean>>()
        val checkedParts = mutableListOf<Int>()
        val sessions = mutableSetOf<String>()
        var allowBinary = true
        val inFlight = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        var delaySixteen = false
        override val computerId = "computer"
        override val library = ViewerLibrary("work", "target", "current", false)
        override val cacheDir: File get() = error("正文不可写入磁盘")
        override suspend fun post(path: String, body: String): String {
            val request = JSONObject(body)
            return when (path) {
                "detail" -> JSONObject().put("card", JSONObject()
                    .put("members", JSONArray(kotlinx.serialization.json.Json.encodeToString(series)))).toString()
                "open" -> {
                    assertEquals("seasons", request.getString("seriesId"))
                    val id = request.getString("bookId")
                    if (id == "2") problem?.let { throw ViewerFailure(it, it) }
                    val member = series.single { it.bookId == id }
                    if (!member.readable) throw ViewerFailure("unavailable", member.reason)
                    assertEquals(member.pathId, request.getString("pathId"))
                    sessions.add("session-$id")
                    val pages = if (id == "2") 18 else 4
                    val target = if (partial) {
                        assertEquals("partial", request.optString("operation"))
                        request.getInt("page").also { targets.add(it) }
                    } else 1
                    JSONObject().put("session", "session-$id").put("scan", 14).put("packageVersion", "pkg-$id")
                        .put("total", pages).put("strip", tall)
                        .put("members", JSONArray(kotlinx.serialization.json.Json.encodeToString(series)))
                        .put("pages", JSONArray(List(pages) {
                            if (partial && it >= pages / 2 && it + 1 != (if (target == -1) pages else target)) JSONObject.NULL
                            else size()
                        })).toString()
                }
                "close" -> {
                    sessions.remove(request.getString("session"))
                    "{}"
                }
                "check" -> {
                    checkedParts += request.getInt("part")
                    if (partial) {
                        checks.add(request.getInt("page") to request.optBoolean("prefetch"))
                        request.put("size", size())
                    }
                    problem?.takeUnless { it == "bad_page" }?.let { throw ViewerFailure(it, it) }
                    request.toString()
                }
                else -> error(path)
            }
        }
        override suspend fun fetch(path: String, body: String): ViewerBytes {
            val request = JSONObject(body)
            check(allowBinary)
            val operation = request.getString("operation")
            val page = request.getInt("page")
            if (delaySixteen && page == 16) {
                inFlight.complete(Unit)
                withContext(NonCancellable) { release.await() }
            }
            if (problem == "late") return ViewerBytes(byteArrayOf(1), "pkg-2", "old", "previous")
            problem?.let { throw ViewerFailure(it, it) }
            return ViewerBytes(byteArrayOf(1), request.getString("packageVersion"), "img-$page", operation)
        }
    }
}
