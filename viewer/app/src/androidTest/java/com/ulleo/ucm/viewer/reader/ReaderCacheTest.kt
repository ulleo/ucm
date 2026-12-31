package com.ulleo.ucm.viewer.reader

import android.graphics.Bitmap
import androidx.compose.ui.unit.IntSize
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingStart
import com.ulleo.ucm.viewer.shelf.ShelfCache
import java.io.ByteArrayOutputStream
import java.io.File
import kotlin.math.sqrt
import kotlinx.coroutines.*
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class ReaderCacheTest {
    private val prefs = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-cache-test", 0)
    private val entry = ReadingStart("", Member("book", "path", readable = true), page = 3)

    private fun animatedPage(desktop: Desktop, type: String, pages: IntRange = 4..4): ViewerRemote {
        val assets = InstrumentationRegistry.getInstrumentation().context.assets
        val data = assets.open("reader/1.$type").use { it.readBytes() }
        return object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val result = desktop.fetch(path, body)
                return if (JSONObject(body).getInt("page") in pages) result.copy(bytes = data, contentType = "image/$type")
                    else result
            }
        }
    }

    @Test fun preparedAnimationNeverExposesThePlaceholderOnEntryOrReturn() = runBlocking {
        for (type in listOf("gif", "webp")) for (tv in listOf(false, true)) withTimeout(5000) {
            val desktop = Desktop(null, pageSize = IntSize(100, 100))
            val state = ReaderState(this, animatedPage(desktop, type), prefs, entry, tv) {}
            try {
                state.resume()
                state.resize(IntSize(100, 160))
                awaitWork()
                state.shown(state.page(3))
                awaitWork()
                desktop.calls.clear()
                fun press(direction: Int) {
                    state.readingKey(direction, true, 0)
                    state.readingKey(direction, false, 0)
                    assertNull("$type tv=$tv", state.placeholder)
                }
                press(1)
                val first = state.page(4).tiles.single().picture.first
                press(-1)
                state.page(3)
                if (!tv) {
                    state.beginGesture()
                    for (distance in listOf(-40f, 60f, -60f)) {
                        state.swipe(distance)
                        assertEquals(0f, state.gap, 0f)
                        if (distance < 0) assertSame(first, state.preview?.tiles?.single()?.picture?.first)
                    }
                } else {
                    press(1)
                    assertSame(first, state.page(4).tiles.single().picture.first)
                }
                assertTrue(desktop.calls.isEmpty())
            } finally {
                state.close()
            }
        }
    }

    @Test fun playbackFailureOnlyRetriesTheVisiblePosterAndAllowsRetryOnError() = runBlocking(
        androidx.compose.ui.platform.AndroidUiDispatcher.Main
    ) {
        withTimeout(5000) {
            val desktop = Desktop(null, pageSize = IntSize(100, 100))
            val state = ReaderState(this, animatedPage(desktop, "gif"), prefs, entry, false) {}
            try {
                state.resume()
                state.resize(IntSize(100, 160))
                awaitWork()
                state.shown(state.page(3))
                awaitWork()
                state.tapPage(1)
                val poster = state.page(4).tiles.single().picture
                state.tapPage(-1)
                desktop.calls.clear()
                state.recoverPlayback(poster)
                awaitWork()
                state.page(3)
                assertTrue(desktop.calls.isEmpty())
                state.tapPage(1)
                desktop.holdNext = true
                launch { state.recoverPlayback(poster) }
                assertEquals(Call("page", 4, false), desktop.pending.await())
                // A cancelled peek interrupts the transfer but leaves this poster visible.
                state.beginGesture()
                state.swipe(12f)
                state.settle(false)
                desktop.reply.complete("bad_page")
                awaitWork()
                assertEquals(2, desktop.calls.count { it == Call("page", 4, false) })
                assertEquals("bad_page", state.problem?.code)
                desktop.holdNext = false
                state.retry()
                awaitWork()
                assertNotNull(state.page(4).tiles.single().picture.movie)
            } finally {
                state.close()
            }
        }
    }

    @Test fun restoringOneStripPlayerKeepsTheOtherRunningAcrossTheChapterSeam() = runBlocking {
        val desktop = Desktop(null, total = 4, strip = true, pageSize = IntSize(100, 100))
        val next = Member("next", "next-path", readable = true)
        val remote = object : ViewerRemote by animatedPage(desktop, "gif", 3..4) {
            override suspend fun post(path: String, body: String): String {
                if (path != "open") return desktop.post(path, body)
                val id = JSONObject(body).getString("bookId")
                return Json.encodeToString(Session(id, "v", 1, listOf(entry.member, next),
                    4, id != next.bookId, List(4) { PageSize(100, 100, 1) }))
            }
        }
        val state = ReaderState(this, remote, prefs, entry.copy(page = 2), false) {}
        try {
            state.resume()
            state.resize(IntSize(100, 150))
            awaitWork()
            state.shown(checkNotNull(state.scene))
            awaitWork()
            state.scroll(175f)
            awaitWork()
            val (running, poster, neighbour) = checkNotNull(state.scene).tiles
            assertEquals(next, neighbour.slice.pos.book.member)
            assertNotNull(running.picture.movie)
            assertNotNull(poster.picture.replay)
            desktop.calls.clear()
            state.recoverPlayback(poster.picture)
            awaitWork()
            val after = checkNotNull(state.scene).tiles
            assertSame(running.picture, after.first().picture)
            assertNotNull(after[1].picture.movie)
            assertSame(neighbour.picture, after.last().picture)
            assertEquals(listOf(Call("check", 3, false), Call("check", 1, false), Call("page", 4, false)), desktop.calls)
        } finally {
            state.close()
        }
    }

    @Test fun brokenStripPosterKeepsTheReadableTailAndDoesNotBlockReversal() = runBlocking {
        for (reverse in listOf(false, true)) withTimeout(5000) {
            val desktop = Desktop(null, strip = true, pageSize = IntSize(100, 100))
            val state = ReaderState(this, animatedPage(desktop, "gif"), prefs, entry, false) {}
            try {
                state.resume()
                state.resize(IntSize(100, 100))
                awaitWork()
                state.shown(state.page(3))
                awaitWork()
                state.scroll(60f)
                awaitWork()
                val poster = checkNotNull(state.scene).tiles.last().picture
                desktop.holdNext = true
                launch { state.recoverPlayback(poster) }
                assertEquals(Call("page", 4, false), desktop.pending.await())
                if (reverse) {
                    desktop.holdNext = false
                    state.scroll(-60f)
                    while (state.scene?.offset != 0) yield()
                } else state.scroll(10f)
                desktop.reply.complete("bad_page")
                awaitWork()
                assertEquals(0, state.page(3).offset)
                if (reverse) assertNull(state.scene?.blocked)
                else {
                    assertEquals(4, state.scene?.blocked?.page)
                    state.scroll(10f)
                    awaitWork()
                    state.page(3)
                    state.beginGesture()
                    state.scroll(20f)
                    awaitWork()
                    assertEquals("bad_page", state.problem?.code)
                }
            } finally {
                state.close()
            }
        }
    }

    @Test fun remoteCanPassPendingPagesAndKeepsWidthNavigation() = runBlocking {
        withTimeout(5000) {
            val desktop = Desktop(null)
            val modes = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-tv-width", 0)
            modes.edit().clear().apply()
            val state = ReaderState(this, desktop, modes, entry, true, prefetchAhead = 0) {}
            try {
                state.resume()
                state.resize(IntSize(100, 100))
                awaitWork()
                desktop.holdNext = true
                fun press(direction: Int, vertical: Boolean) {
                    state.readingKey(direction, true, 0, vertical)
                    state.readingKey(direction, false, 0, vertical)
                }
                state.readingKey(1, true, 0)
                assertEquals(4, desktop.pending.await().page)
                assertEquals(4, state.placeholder?.page)
                state.readingKey(1, true, 1)
                assertEquals(4, state.placeholder?.page)
                desktop.holdNext = false
                while (state.scene?.pos?.page != 5) delay(5)
                state.readingKey(1, false, 0)
                press(1, true)
                awaitWork()
                state.page(6)
                assertNull(state.placeholder)
                state.layout()
                awaitWork()
                press(1, true)
                awaitWork()
                assertEquals(60, state.page(6).offset)
                press(1, true)
                awaitWork()
                assertEquals(0, state.page(7).offset)
                press(-1, false)
                awaitWork()
                assertEquals(60, state.page(6).offset)
            } finally {
                state.close()
            }
        }
    }

    @Test fun changingPrefetchUsesTheExistingBookAndKeepsTheVisibleScene() = runBlocking {
        for (tv in listOf(false, true)) withTimeout(5000) {
            val desktop = Desktop(null)
            var opens = 0
            val remote = object : ViewerRemote by desktop {
                override suspend fun post(path: String, body: String): String {
                    if (path == "open") opens++
                    return desktop.post(path, body)
                }
            }
            val state = ReaderState(this, remote, prefs, entry, tv, prefetchAhead = 0) {}
            try {
                state.resume()
                state.resize(IntSize(100, 160))
                awaitWork()
                val visible = state.page(3)
                desktop.calls.clear()
                state.shown(visible)
                awaitWork()
                assertTrue(desktop.calls.isEmpty())
                state.setPrefetchAhead(1)
                awaitWork()
                assertEquals(listOf(Call("page", 4, true), Call("page", 2, true)), desktop.calls)
                state.setPrefetchAhead(3)
                awaitWork()
                assertEquals(listOf(4, 2, 5, 6), desktop.calls.map { it.page })
                assertSame(visible, state.scene)
                state.setPrefetchAhead(0)
                state.step(1)
                awaitWork()
                state.shown(state.page(4))
                awaitWork()
                assertEquals(4, desktop.calls.size)
                assertEquals(1, opens)
            } finally {
                state.close()
            }
        }
    }

    @Test fun firstFrameFallbackNotifiesOnlyOnDisplayAndAllowsFurtherTurns() = runBlocking {
        val desktop = Desktop(null)
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val page = desktop.fetch(path, body)
                return if (JSONObject(body).getInt("page") == 4)
                    page.copy(contentType = "image/png; ucm-first-frame=1") else page
            }
        }
        val state = ReaderState(this, remote, prefs, entry, false) {}
        try {
            state.resume()
            state.resize(IntSize(100, 160))
            awaitWork()
            state.shown(state.page(3))
            awaitWork()
            assertNull(state.firstFramePage)
            state.tapPage(1)
            val next = state.page(4)
            assertTrue(next.tiles.single().picture.firstFrameOnly)
            state.shown(next)
            assertEquals(next.pos, state.firstFramePage)
            assertFalse(state.onErrorPage)
            state.tapPage(1)
            withTimeout(3000) { while (state.scene?.pos?.page != 5) delay(5) }
            assertNull(state.firstFramePage)
            assertNull(state.problem)
        } finally {
            state.close()
        }
    }

    @Test fun jumpingBackStillPrefetchesHigherPageNumbersFirst() = runBlocking {
        for (tv in listOf(false, true)) withTimeout(5000) {
            val desktop = Desktop(null)
            val state = ReaderState(this, desktop, prefs, entry.copy(page = 8), tv) {}
            try {
                state.resume()
                state.resize(IntSize(100, 160))
                awaitWork()
                state.jump(3)
                awaitWork()
                desktop.calls.clear()
                state.shown(state.page(3))
                awaitWork()
                assertEquals(listOf(4, 2, 5, 6).map { Call("page", it, true) }, desktop.calls)
            } finally {
                state.close()
            }
        }
    }

    @Test fun smallStripReversalsKeepTheSamePrefetchInFlight() = runBlocking {
        withTimeout(5000) {
            val desktop = Desktop(null, total = 15, strip = true)
            val started = CompletableDeferred<Unit>()
            val release = CompletableDeferred<Unit>()
            val requests = mutableListOf<Int>()
            val remote = object : ViewerRemote by desktop {
                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    val request = JSONObject(body)
                    if (request.getBoolean("prefetch")) {
                        requests += request.getInt("page")
                        started.complete(Unit)
                        release.await()
                    }
                    return desktop.fetch(path, body)
                }
            }
            val state = ReaderState(this, remote, prefs, entry.copy(page = 8), false) {}
            try {
                state.resume()
                state.resize(IntSize(100, 100))
                awaitWork()
                state.shown(state.page(8))
                started.await()
                suspend fun move(delta: Int, offset: Int) {
                    state.scroll(delta.toFloat())
                    while (state.scene?.offset != offset) yield()
                    state.shown(state.page(8))
                }
                state.beginGesture()
                move(25, 25)
                state.beginGesture()
                move(-5, 20)
                move(5, 25)
                release.complete(Unit)
                awaitWork()
                assertEquals(listOf(9, 7, 10, 11), requests)
            } finally {
                state.close()
            }
        }
    }

    @Test fun prefetchExtendsOnlyTowardHigherPageNumbersOrStopsEntirely() = runBlocking {
        suspend fun requests(ahead: Int): List<Call> {
            val desktop = Desktop(null, total = 15)
            val reader = Reader(desktop, entry.copy(page = 8))
            val window = ReadingWindow(reader) { Viewport(100, 160, Layout.Whole) }
            try {
                val scene = window.load(reader.start())
                desktop.calls.clear()
                window.prepare(scene, ahead)
                return desktop.calls.toList()
            } finally {
                window.close()
            }
        }
        fun expected(vararg pages: Int) = pages.map { Call("page", it, true) }
        assertEquals(expected(), requests(0))
        assertEquals(expected(9, 7), requests(1))
        assertEquals(expected(9, 7, 10, 11), requests(3))
        assertEquals(expected(9, 7, 10, 11, 12, 13), requests(5))
    }

    @Test fun stripPrefetchStartsBeyondBothVisibleEdges() = runBlocking {
        for (tv in listOf(false, true)) {
            val desktop = Desktop(null, total = 12)
            val reader = Reader(desktop, entry.copy(page = 5), tv)
            val window = ReadingWindow(reader) { Viewport(100, 240, Layout.Strip) }
            try {
                val scene = window.load(reader.start(), offset = 40)
                reader.visibleBook = scene.pos.book
                assertEquals(listOf(5, 6), scene.tiles.map { it.slice.pos.page })
                desktop.calls.clear()
                window.prepare(scene)
                assertEquals(listOf(7, 4, 8, 9).map { Call("page", it, true) }, desktop.calls)
                assertTrue("预取后两张可见图片不应重复复核 tv=$tv", reader.ready(scene))
            } finally {
                window.close()
            }
        }
    }

    @Test fun longPrefetchKeepsBothNeighboursHotAndUsesDiskForDistantTvPages() = runBlocking {
        val cache = InstrumentationRegistry.getInstrumentation().targetContext.cacheDir
        for (tv in listOf(false, true)) {
            val desktop = Desktop(null, total = 15)
            val dir = kotlin.io.path.createTempDirectory(cache.toPath()).toFile()
            val remote = object : ViewerRemote by desktop { override val cacheDir = dir }
            val reader = Reader(remote, entry.copy(page = 6), tv, PageCache(ShelfCache(remote, 1L shl 20)))
            val window = ReadingWindow(reader) { Viewport(100, 160, Layout.Whole) }
            try {
                val start = reader.start()
                reader.visibleBook = start.book
                val scene = window.load(start)
                desktop.calls.clear()
                window.prepare(scene, ahead = 8)
                val pages = listOf(7, 5, 8, 9, 10, 11, 12, 13, 14)
                assertEquals(pages.map { Call("page", it, true) }, desktop.calls)
                desktop.calls.clear()
                assertSame(scene.tiles.single().picture, window.load(start).tiles.single().picture)
                for (page in listOf(7, 5)) window.load(start.copy(page = page))
                assertTrue("预读挤掉了邻页 tv=$tv ${desktop.calls}", desktop.calls.isEmpty())
                if (tv) {
                    assertEquals("image-14", window.load(start.copy(page = 14)).tiles.single().picture.imageId)
                    assertEquals(listOf(Call("check", 14, false)), desktop.calls)
                }
            } finally {
                window.close()
                dir.deleteRecursively()
            }
        }
    }

    @Test fun phonePreparesNextBeforePreviousWhenOnlyOneNeighbourFits() = runBlocking {
        val budget = minOf(48L shl 20, Runtime.getRuntime().maxMemory() / 6)
        // Two recent pages and one neighbour fit, a fourth bitmap would displace the third.
        val side = sqrt(budget * .30 / 4).toInt()
        val desktop = Desktop(null, pageSize = IntSize(side, side))
        val state = ReaderState(this, desktop, prefs, entry.copy(page = 1), false) {}
        try {
            state.resume()
            state.resize(IntSize(side, side))
            awaitWork()
            val bytes = state.page(1).tiles.single().picture.first.allocationByteCount.toLong()
            assertTrue(bytes * 3 <= budget && bytes * 4 > budget)
            state.jump(3)
            awaitWork()
            state.shown(state.page(3))
            awaitWork()
            state.tapPage(1)
            assertNull("预读上一页挤掉了下一页", state.placeholder)
            assertEquals(4, state.scene?.pos?.page)
        } finally {
            state.close()
        }
    }

    @Test fun tvPrefetchKeepsNextPictureWhenOnlyOneBitmapFits() = runBlocking {
        // One ARGB bitmap consumes about 60% of the TV allowance. Solid
        // synthetic PNGs leave enough space for all five compressed pages.
        val budget = minOf(24L shl 20, Runtime.getRuntime().maxMemory() / 12)
        val side = sqrt(budget * .6 / 4).toInt()
        val desktop = Desktop(null, pageSize = IntSize(side, side))
        val reader = Reader(desktop, entry, tv = true)
        val window = ReadingWindow(reader) { Viewport(side, side, Layout.Whole) }
        try {
            val start = reader.start()
            reader.visibleBook = start.book
            val current = window.load(start)
            val next = reader.jump(start, 4)
            val warmed = window.load(next).tiles.single().picture
            assertTrue(warmed.first.allocationByteCount > budget / 2)
            window.prepare(current)
            assertTrue("当前页仍应能在授权期内复用", reader.ready(current))
            assertSame("预读上一页挤掉了已解码的下一页", warmed, window.load(next).tiles.single().picture)
        } finally {
            window.close()
        }
    }

    @Test fun tvRetainsTwoRecentTurnsWithoutAnotherDiskCheck() = runBlocking {
        val desktop = Desktop(null)
        val cache = InstrumentationRegistry.getInstrumentation().targetContext.cacheDir
        val dir = kotlin.io.path.createTempDirectory(cache.toPath()).toFile()
        val remote = object : ViewerRemote by desktop { override val cacheDir = dir }
        val disk = PageCache(ShelfCache(remote, 1L shl 20))
        var time = 0L
        val reader = Reader(remote, entry, tv = true, pageCache = disk) { time }
        val window = ReadingWindow(reader) { Viewport(100, 160, Layout.Whole) }
        try {
            val start = reader.start()
            reader.visibleBook = start.book
            for (page in 3..5) window.prepare(window.load(reader.jump(start, page)))
            assertTrue("第三张预取应保留在磁盘", disk.contains(start.copy(page = 8), 0))
            desktop.calls.clear()
            // Two quick reverse turns before any new prefetch finishes.
            for (page in 4 downTo 3) window.load(reader.jump(start, page))
            assertTrue("回看刚读过的两页又访问了电脑 ${desktop.calls}", desktop.calls.isEmpty())
            time += 31_000_000_000L
            window.load(start)
            assertEquals(listOf(Call("check", 3, false)), desktop.calls)
        } finally {
            window.close()
            dir.deleteRecursively()
        }
    }

    @Test fun diskNeedsANewSessionCheckAndCorruptPicturesAreFetchedOnce() = runBlocking {
        val desktop = Desktop(null)
        val cache = InstrumentationRegistry.getInstrumentation().targetContext.cacheDir
        val dir = kotlin.io.path.createTempDirectory(cache.toPath()).toFile()
        var denied = false
        var session = 0
        val remote = object : ViewerRemote by desktop {
            override val cacheDir = dir
            override suspend fun post(path: String, body: String): String {
                val data = desktop.post(path, body)
                if (path == "open") return JSONObject(data).put("session", "s${++session}").toString()
                if (path == "check") {
                    assertEquals("s$session", JSONObject(body).getString("session"))
                    if (denied) throw ViewerFailure("updated", "漫画已更新")
                }
                return data
            }
        }
        val page = Call("page", 3, false)
        val check = Call("check", 3, false)
        suspend fun load(corrupt: Boolean = false, tv: Boolean = false, prefetch: Boolean = false): String {
            desktop.calls.clear()
            val disk = PageCache(ShelfCache(remote, 1L shl 20))
            val reader = Reader(remote, entry, tv, disk)
            val window = ReadingWindow(reader) { Viewport(100, 160, Layout.Whole) }
            try {
                val pos = reader.start()
                reader.visibleBook = pos.book
                if (corrupt) disk.store(pos, 0, ViewerBytes(byteArrayOf(1), "v", "bad", contentType = "image/png"))
                if (prefetch) reader.prefetch(pos, 0, 100)
                return window.load(pos).tiles.single().picture.imageId
            } finally {
                window.close()
            }
        }
        try {
            assertEquals("image-3", load())
            assertEquals(listOf(page), desktop.calls)
            assertEquals("image-3", load())
            assertEquals(listOf(check), desktop.calls)
            assertEquals("image-3", load(prefetch = true))
            assertEquals(listOf(Call("check", 3, true)), desktop.calls)
            denied = true
            assertEquals("updated", (runCatching { load() }.exceptionOrNull() as? ViewerFailure)?.code)
            assertEquals(listOf(check), desktop.calls)
            denied = false
            assertEquals("image-3", load(corrupt = true))
            assertEquals(listOf(check, page), desktop.calls)
            assertEquals("image-3", load())
            assertEquals(listOf(check), desktop.calls)
            assertEquals("image-3", load(tv = true))
            assertEquals(listOf(check), desktop.calls)
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun phoneRetainsTheLastTwoTurnsAndCompressedPagesOfASmallBook() = runBlocking {
        val desktop = Desktop(null)
        var time = 0L
        val reader = Reader(desktop, entry) { time }
        val window = ReadingWindow(reader) { Viewport(100, 160, Layout.Whole) }
        try {
            val start = reader.start()
            reader.visibleBook = start.book
            suspend fun show(page: Int): Picture {
                val scene = window.load(reader.jump(start, page))
                window.prepare(scene)
                return scene.tiles.single().picture
            }
            val first = show(3)
            val second = show(4)
            show(5)
            // Exceed five decoded images even with tiny synthetic pages.
            for (page in listOf(1, 2, 6, 7, 8)) reader.prefetch(start.copy(page = page), 0, 100)
            val warmed = desktop.calls.toList()
            assertSame(second, window.load(start.copy(page = 4)).tiles.single().picture)
            assertSame(first, window.load(start).tiles.single().picture)
            assertEquals(warmed, desktop.calls)

            for (page in 1..8) show(page)
            val fetched = desktop.calls.toList()
            for (page in 8 downTo 1) window.load(start.copy(page = page))
            assertEquals(fetched, desktop.calls)
            time += 31_000_000_000L
            window.load(start)
            assertEquals(fetched + Call("check", 3, false), desktop.calls)
        } finally {
            window.close()
        }
    }

    @Test fun warmTurnsReuseBothPagesUntilTheReaderLeavesTheForeground() = withReader { state, desktop ->
        val pages = desktop.calls.filter { it.path == "page" && it.prefetch }.map { it.page }
        assertEquals(4, pages.first())
        assertTrue("预加载页 $pages", pages.containsAll(listOf(4, 5, 2)))
        val warmed = desktop.calls.toList()

        state.step(1)
        awaitWork()
        state.shown(state.page(4))
        state.step(-1)
        awaitWork()
        val original = state.page(3)
        assertEquals(warmed, desktop.calls)

        desktop.holdNext = true
        state.pause()
        state.resume()
        state.step(1)
        val pending = desktop.pending.await()
        assertEquals(4, pending.page)
        assertFalse(pending.prefetch)
        assertSame(original, state.scene)
        assertNull(state.preview)
        desktop.reply.complete(null)
        awaitWork()
        state.page(4)
    }

    @Test fun cancellingAPeekRestartsInterruptedPreloading() = runBlocking {
        withContext(androidx.compose.ui.platform.AndroidUiDispatcher.Main) {
            withTimeout(5000) {
                val desktop = Desktop(null)
                val loading = CompletableDeferred<Unit>()
                val remote = object : ViewerRemote by desktop {
                    override suspend fun fetch(path: String, body: String): ViewerBytes {
                        val request = JSONObject(body)
                        if (request.getBoolean("prefetch")) {
                            if (loading.complete(Unit)) awaitCancellation()
                        } else if (request.getInt("page") == 4) awaitCancellation()
                        return desktop.fetch(path, body)
                    }
                }
                val state = ReaderState(this, remote, prefs, entry, false) {}
                try {
                    state.resume()
                    state.resize(IntSize(100, 160))
                    awaitWork()
                    state.shown(state.page(3))
                    loading.await()
                    state.beginGesture()
                    state.swipe(-12f)
                    state.settle(false)
                    awaitWork()
                    state.page(3)
                    assertTrue(desktop.calls.contains(Call("page", 4, true)))
                } finally {
                    state.close()
                }
            }
        }
    }

    @Test fun pullingBackFromABrokenPreviewDoesNotInterruptTheCurrentPage() = runBlocking {
        withContext(androidx.compose.ui.platform.AndroidUiDispatcher.Main) {
            withTimeout(5000) {
                val desktop = Desktop("busy")
                val state = ReaderState(this, desktop, prefs, entry, false) {}
                try {
                    state.resume()
                    state.resize(IntSize(100, 160))
                    awaitWork()
                    state.shown(state.page(3))
                    awaitWork()
                    desktop.holdNext = true
                    desktop.reply.complete("bad_page")
                    for (distance in listOf(-12f, -50f)) {
                        state.beginGesture()
                        state.swipe(distance)
                        awaitWork()
                        state.page(3)
                        assertNull(state.preview)
                        state.settle(false)
                        awaitWork()
                        if (distance == -12f) state.page(3)
                    }
                    assertEquals("bad_page", state.problem?.code)
                    assertEquals(3, desktop.calls.count { it == Call("page", 4, false) })
                } finally {
                    state.close()
                }
            }
        }
    }

    @Test fun aBusyPrefetchCanRecoverOnTheFirstRealTurn() = retryPrefetch("busy", null)

    @Test fun aBadPageIsReportedOnlyIfTheRealTurnFailsToo() = retryPrefetch("bad_page", "bad_page")

    @Test fun aReplacementIsReportedOnlyAfterForegroundConfirmation() = retryPrefetch("updated", "updated")

    private fun retryPrefetch(failure: String, result: String?) = withReader(failure) { state, desktop ->
        assertTrue(desktop.calls.contains(Call("page", 4, true)))
        val original = state.page(3)
        desktop.holdNext = true
        state.step(1)
        assertEquals(Call("page", 4, false), desktop.pending.await())
        assertSame(original, state.page(3))
        assertNull(state.preview)
        desktop.reply.complete(result)
        awaitWork()
        assertEquals(result, state.problem?.code)
        when (result) {
            null -> state.page(4)
            "updated" -> assertNull(state.scene)
            else -> assertSame(original, state.scene)
        }
    }

    private fun ReaderState.page(number: Int): Scene {
        assertNull(problem)
        assertEquals("", notice)
        val current = checkNotNull(scene)
        assertEquals(number, current.pos.page)
        assertEquals("image-$number", current.tiles.single().picture.imageId)
        return current
    }

    // The scoped jobs include the decode after fetch returns. Wait for the
    // operation launched by shown/step to finish, not just its first request.
    private suspend fun CoroutineScope.awaitWork() = coroutineContext.job.children.toList().joinAll()

    private fun withReader(
        failure: String? = null, test: suspend CoroutineScope.(ReaderState, Desktop) -> Unit,
    ) = runBlocking {
        for (tv in listOf(false, true)) withTimeout(5000) {
            val desktop = Desktop(failure)
            val state = ReaderState(this, desktop, prefs, entry, tv) {}
            try {
                state.resume()
                state.resize(IntSize(100, 160))
                awaitWork()
                state.shown(state.page(3))
                awaitWork()
                test(state, desktop)
            } finally {
                state.close()
            }
        }
    }

    private data class Call(val path: String, val page: Int, val prefetch: Boolean)

    private inner class Desktop(
        private val failure: String?, private val total: Int = 8, private val strip: Boolean = false,
        private val pageSize: IntSize = IntSize(100, 160),
    ) : ViewerRemote {
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "current", false)
        override val cacheDir: File get() = error("正文不可写入磁盘")
        val calls = mutableListOf<Call>()
        var holdNext = false
        val pending = CompletableDeferred<Call>()
        val reply = CompletableDeferred<String?>()
        private val png = ByteArrayOutputStream().apply {
            val bitmap = Bitmap.createBitmap(pageSize.width, pageSize.height, Bitmap.Config.ARGB_8888)
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, this)
            bitmap.recycle()
        }.toByteArray()

        private suspend fun record(path: String, request: JSONObject) {
            val call = Call(path, request.getInt("page"), request.getBoolean("prefetch"))
            calls += call
            if (call == Call("page", 4, true) && failure != null) throw ViewerFailure(failure, failure)
            if (holdNext && !call.prefetch && (path == "page" || failure == null)) {
                pending.complete(call)
                reply.await()?.let { throw ViewerFailure(it, it) }
            }
        }

        override suspend fun post(path: String, body: String): String {
            when (path) {
                "open" -> return Json.encodeToString(Session("session", "v", 1, listOf(entry.member),
                    total, strip, List(total) { PageSize(pageSize.width, pageSize.height, 1) }))
                "check" -> record(path, JSONObject(body))
                "close" -> Unit
                else -> error(path)
            }
            return body
        }

        override suspend fun fetch(path: String, body: String): ViewerBytes {
            val request = JSONObject(body)
            record(path, request)
            return ViewerBytes(png, "v", "image-${request.getInt("page")}", request.getString("operation"), "image/png")
        }
    }
}
