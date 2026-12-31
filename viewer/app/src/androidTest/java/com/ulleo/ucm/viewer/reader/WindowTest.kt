package com.ulleo.ucm.viewer.reader

import android.content.Intent
import android.graphics.Bitmap
import android.os.SystemClock
import android.view.MotionEvent
import androidx.activity.compose.setContent
import androidx.compose.foundation.gestures.FlingBehavior
import androidx.compose.foundation.gestures.ScrollScope
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.unit.IntSize
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.*
import java.io.ByteArrayOutputStream
import java.io.File
import kotlinx.coroutines.*
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class WindowTest {
    private class TestClock : () -> Long {
        private var nanos = 0L
        override fun invoke() = nanos
        fun expire() { nanos += 31_000_000_000L }
    }

    private val prefs = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-test", 0)
    private val chapters = listOf("spring", "summer", "fall").map { Member(it, "id-$it", readable = true) }
    private val entry = ReadingStart("seasons", chapters.first())
    private val reader = Reader(Desktop(), entry)
    private val window = ReadingWindow(reader) { Viewport(100, 400, Layout.Strip) }

    @Test fun reversingBeforeTheNextPartArrivesDoesNotReloadTheVisiblePart() = runBlocking {
        val desktop = Desktop()
        val state = ReaderState(this, desktop, prefs, entry, false) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 200))
                while (state.scene == null) delay(5)
                val first = state.scene!!.tiles.single().picture
                state.beginGesture()
                state.scroll(550f)
                while (desktop.pages < 2) yield()
                state.scroll(-500f)
                while (state.scene!!.offset != 50 && state.problem == null) delay(5)
                assertNull(state.problem)
                assertEquals(2, desktop.pages)
                assertSame(first, state.scene!!.tiles.single().picture)
            }
        } finally {
            state.close()
        }
    }

    @Test fun stillsAndAnimationPostersShareTheRemainingBudget() = runBlocking {
        val bitmap = Bitmap.createBitmap(100, 100, Bitmap.Config.ARGB_8888)
        val data = ByteArrayOutputStream().apply {
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, this)
            bitmap.recycle()
        }
        val still = ViewerBytes(data.toByteArray(), contentType = "image/png")
        val size = PageSize(100, 100, 1)
        assertNull(predecode(still, 100, 39_999, size))
        assertNotNull(predecode(still, 100, 40_000, size))
        for (type in listOf("gif", "webp")) {
            val bytes = InstrumentationRegistry.getInstrumentation().context.assets.open("reader/0.$type").use { it.readBytes() }
            val page = ViewerBytes(bytes, contentType = "image/$type")
            assertNull(predecode(page, 100, 39_999, size))
            val poster = checkNotNull(predecode(page, 100, 40_000, size))
            assertNull(poster.movie)
            assertSame(page, poster.replay)
            assertEquals(android.graphics.Color.RED, poster.first.getPixel(50, 50))
        }
    }

    @Test fun stripFollowsTouchWithoutAdvancingHistoryOrShowingAnUncheckedPage() = runBlocking {
        val desktop = StripDesktop(listOf(500), pages = 2)
        val checking = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path == "check") {
                    checking.complete(Unit)
                    release.await()
                    throw ViewerFailure("updated", "漫画已更新")
                }
                return desktop.post(path, body)
            }
        }
        val marks = mutableListOf<ReadingProgress>()
        val clock = TestClock()
        val state = ReaderState(this, remote, prefs, ReadingStart("", desktop.members.first()), false, clock = clock, onProgress = marks::add)
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                val original = state.scene!!
                state.shown(original)
                desktop.prefetched.await()
                clock.expire()
                state.beginGesture()
                state.scrollByTouch(80f)
                assertTrue(state.highRefreshRequested)
                checking.await()
                assertEquals(80f, state.stripPreview, 0f)
                state.scrollByTouch(90f)
                assertEquals(70f, state.gap, 0f)
                while (state.highRefreshRequested) delay(10)
                assertSame(original, state.scene)
                assertNull(state.preview)
                state.shown(original)
                release.complete(Unit)
                while (state.problem == null) delay(5)
                assertEquals("updated", state.problem?.code)
                assertNull(state.scene)
                assertNull(state.preview)
                assertEquals(listOf(original.progress), marks)
            }
        } finally {
            state.close()
        }
    }

    @Test fun queuedSwipesNeverBypassRejectionOfTheFirstTurn() = runBlocking {
        val desktop = Desktop(total = 4)
        val clock = TestClock()
        val state = ReaderState(this, desktop, prefs, entry.copy(member = chapters.last()), false, clock = clock) {}
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 100))
                while (state.scene == null) delay(5)
                state.shown(state.scene!!)
                desktop.ready.complete(Unit)
                desktop.prepared.await()
                clock.expire()
                repeat(3) {
                    state.beginGesture()
                    state.swipe(-60f)
                    val held = state.translation
                    assertTrue("拖动越过整屏", held in -100f..0f)
                    state.settle(true)
                    assertEquals("松手时反跳", held, state.translation, 0f)
                }
                while (state.problem == null) delay(5)
                assertEquals("expired", state.problem?.code)
                assertEquals(1, state.scene!!.pos.page)
                assertNull(state.preview)
                assertEquals(0f, state.translation, 0f)
                assertEquals(2, desktop.pages)
            }
        } finally {
            state.close()
        }
    }

    @Test fun aReversedSwipeNeverCountsTheHiddenChapterAsRead() = runBlocking {
        checkReversal(fail = false)
        checkReversal(fail = true)
    }

    private suspend fun CoroutineScope.checkReversal(fail: Boolean) {
        val desktop = StripDesktop(listOf(500, 500))
        val waiting = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        lateinit var state: ReaderState
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                // Simulate a draw if a stale seam is committed before rechecking.
                if (path == "check" && release.isCompleted) state.shown(state.scene!!)
                return desktop.post(path, body)
            }

            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val data = desktop.fetch(path, body)
                if (data.imageId == "image-1") {
                    waiting.complete(Unit)
                    release.await()
                    if (fail) throw ViewerFailure("busy", "电脑正在打包")
                }
                return data
            }
        }
        val marks = mutableListOf<ReadingProgress>()
        val worker = CoroutineScope(coroutineContext + Job())
        state = ReaderState(worker, remote, prefs, ReadingStart("", desktop.members.first()), false, onProgress = marks::add)
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                val original = state.scene!!
                state.beginGesture()
                state.scroll(170f)
                waiting.await()
                state.beginGesture()
                state.scroll(-170f)
                release.complete(Unit)
                worker.coroutineContext.job.children.toList().joinAll()
                assertNull(state.problem)
                state.shown(state.scene!!)
                state.flush()
                assertSame(original, state.scene)
                assertEquals(listOf(original.progress), marks)
            }
        } finally {
            release.complete(Unit)
            state.close()
            worker.cancel()
        }
    }

    @Test fun unreadableChaptersDoNotExtendFlingBounds() = runBlocking {
        val desktop = StripDesktop(listOf(500, 500, 500)) { it == 1 }
        for (end in listOf(false, true)) {
            val start = ReadingStart("", desktop.members[1], 1, "image-1", if (end) .2f else 0f)
            val state = ReaderState(this, desktop, prefs, start, false) {}
            try {
                withTimeout(3000) {
                    state.resume()
                    state.resize(IntSize(100, 400))
                    while (state.scene == null) delay(5)
                    val moved = CompletableDeferred<Float>()
                    state.fling(if (end) 1000f else -1000f, object : FlingBehavior {
                        override suspend fun ScrollScope.performFling(initialVelocity: Float): Float {
                            moved.complete(scrollBy(initialVelocity * .04f))
                            return 0f
                        }
                    })
                    assertEquals(0f, moved.await(), 0f)
                }
            } finally {
                state.close()
            }
        }
    }

    @Test fun brakingDropsOnlyTheInertialRequestAtASlowSeam() = runBlocking {
        val desktop = StripDesktop(listOf(500, 500))
        val waiting = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val data = desktop.fetch(path, body)
                if (data.imageId == "image-0") {
                    waiting.complete(Unit)
                    release.await()
                }
                return data
            }
        }
        val start = ReadingStart("", desktop.members.last(), 1, "image-1", .1f)
        val worker = CoroutineScope(coroutineContext + Job())
        val state = ReaderState(worker, remote, prefs, start, false) {}
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                state.beginGesture()
                state.scroll(-20f)
                while (state.scene!!.offset != 30) yield()
                val held = state.scene!!
                state.fling(-1000f, object : FlingBehavior {
                    override suspend fun ScrollScope.performFling(initialVelocity: Float): Float {
                        scrollBy(-60f)
                        return 0f
                    }
                })
                waiting.await()
                val braking = state.beginGesture()
                release.complete(Unit)
                worker.coroutineContext.job.children.toList().joinAll()
                assertSame(held, state.scene)
                assertEquals(0f, state.stripPreview, 0f)
                assertTrue(braking)
                assertNull(state.problem)
            }
        } finally {
            release.complete(Unit)
            state.close()
            worker.cancel()
        }
    }

    @Test fun inertiaCrossesAnUnloadedScreenAndReversalRestoresTheSameStrip() = runBlocking {
        val desktop = StripDesktop(listOf(500), pages = 5)
        val calls = mutableListOf<Int>()
        val ready = CompletableDeferred<Unit>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val request = JSONObject(body)
                if (!request.getBoolean("prefetch")) {
                    val page = request.getInt("page")
                    calls += page
                    if (page == 2) awaitCancellation()
                    if (page == 3) ready.await()
                }
                return desktop.fetch(path, body)
            }
        }
        val marks = mutableListOf<ReadingProgress>()
        val state = ReaderState(this, remote, prefs, ReadingStart("", desktop.members.single()), false,
            onProgress = marks::add)
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                val first = state.scene!!
                state.shown(first)
                state.beginGesture()
                state.scroll(170f)
                while (calls.last() != 2) yield()
                val stopped = CompletableDeferred<Unit>()
                state.fling(1200f, object : FlingBehavior {
                    override suspend fun ScrollScope.performFling(initialVelocity: Float): Float {
                        repeat(8) { assertEquals(100f, scrollBy(100f), .01f) }
                        stopped.complete(Unit)
                        return 0f
                    }
                })
                stopped.await()
                assertEquals(3, state.placeholder?.page)
                assertEquals(70f, state.placeholderOffset, .01f)
                assertEquals(listOf(1, 2, 3), calls)
                state.shown(first)
                assertEquals(listOf(first.progress), marks)
                state.beginGesture()
                state.scroll(-970f)
                assertNull(state.placeholder)
                assertSame(first, state.scene)
                assertEquals(0f, state.stripPreview, 0f)
                state.scroll(970f)
                ready.complete(Unit)
                while (state.scene?.pos?.page != 3) delay(5)
                assertEquals(70, state.scene!!.offset)
                state.shown(state.scene!!)
                assertEquals(listOf(1, 3), marks.map { it.page })
            }
        } finally {
            state.close()
        }
    }

    @Test fun aNarrowPageMustIntersectTheViewportBeforePlaybackOrProgress() = runBlocking {
        val marks = mutableListOf<ReadingProgress>()
        val start = entry.copy(member = chapters.last())
        val state = ReaderState(this, Desktop(total = 2), prefs, start, false, onProgress = marks::add)
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(1000, 400))
                while (state.scene == null) delay(5)
                val frame = state.scene!!
                val slice = frame.tiles.single().slice
                assertEquals(400, slice.width)
                state.beginGesture()
                state.swipe(-750f)
                state.shown(frame)
                assertTrue(marks.isEmpty())
                assertFalse(state.tileVisible(frame, slice))
                state.swipe(100f)
                assertTrue(state.tileVisible(frame, slice))
                state.shown(frame)
                assertEquals(listOf(frame.progress), marks)

                // Zoom to 1200px. Only actual pan and drag move the picture,
                // with no extra pull or scale while the next page loads.
                state.zoom = 3f
                state.pan = Offset(-100f, 0f)
                assertTrue(state.tileVisible(frame, slice))
                state.swipe(-350f)
                assertFalse(state.tileVisible(frame, slice))
            }
        } finally {
            state.close()
        }
    }

    @Test fun movieVisibilityFollowsTheStripEvenWhileAwaitingACheck() = runBlocking {
        val desktop = StripDesktop(listOf(500, 500))
        val start = ReadingStart("", desktop.members.first(), page = 1, imageId = "image-0", offset = .9f)
        val state = ReaderState(this, desktop, prefs, start, false) {}
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                val frame = state.scene!!
                assertEquals(2, frame.tiles.size)
                val first = frame.tiles.first().slice
                assertTrue(state.tileVisible(frame, first))
                state.beginGesture()
                state.scroll(100f)
                assertFalse(state.tileVisible(frame, first))
                assertTrue(state.tileVisible(frame, frame.tiles.last().slice))
                state.scroll(-100f)
                assertTrue(state.tileVisible(frame, first))
            }
        } finally {
            state.close()
        }
    }

    private fun ReaderState.pressVolume(direction: Int = 1) {
        volume = true
        readingKey(direction, true, 0)
        readingKey(direction, false, 0)
    }

    @Test fun volumeAndRemoteStepsScrollPastPendingStripPages() = runBlocking {
        for (tv in listOf(false, true)) scrollPastPendingPages(tv)
    }

    private suspend fun CoroutineScope.scrollPastPendingPages(tv: Boolean) {
        val desktop = StripDesktop(listOf(500), pages = 5)
        val requests = mutableListOf<Int>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val page = JSONObject(body).getInt("page")
                requests += page
                if (page == 2) awaitCancellation()
                return desktop.fetch(path, body)
            }
        }
        val state = ReaderState(this, remote, prefs, ReadingStart("", desktop.members.single()), tv,
            prefetchAhead = 0) {}
        fun press() {
            if (!tv) return state.pressVolume()
            state.readingKey(1, true, 0, vertical = true)
            state.readingKey(1, false, 0, vertical = true)
        }
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) yield()
                press()
                while (requests.last() != 2) yield()
                assertEquals(320f, state.stripPreview, .01f)
                press()
                assertEquals(2, state.placeholder?.page)
                assertEquals(140f, state.placeholderOffset, .01f)
                press()
                while (state.scene?.pos?.page != 3) yield()
                assertEquals(60, state.scene!!.offset)
                assertEquals(listOf(1, 2, 3), requests)
            }
        } finally {
            state.close()
        }
    }

    @Test fun preparedNeighbourDoesNotBlockSkippingASlowerPageBeyondIt() = runBlocking {
        for (direction in listOf(1, -1)) withTimeout(3000) {
            val desktop = StripDesktop(listOf(400), pages = 5)
            val pending = CompletableDeferred<Unit>()
            val remote = object : ViewerRemote by desktop {
                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    if (JSONObject(body).getInt("page") == 3) {
                        pending.complete(Unit)
                        awaitCancellation()
                    }
                    return desktop.fetch(path, body)
                }
            }
            val start = ReadingStart("", desktop.members.single(), page = 3 - 2 * direction)
            val state = ReaderState(this, remote, prefs, start, false, prefetchAhead = 1) {}
            try {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) yield()
                state.shown(state.scene!!)
                desktop.prefetched.await()
                yield()
                state.beginGesture()
                state.scroll(if (direction > 0) 940f else -800f)
                pending.await()
                state.scroll(400f * direction)
                while (state.scene?.pos?.page != 3 + direction) yield()
                assertEquals(if (direction > 0) 140 else 0, state.scene!!.offset)
            } finally {
                state.close()
            }
        }
    }

    @Test fun pendingSizeCanBeSkippedWithinAChapterWithANeighbour() = runBlocking {
        val desktop = Desktop(total = 12, partial = true)
        val checks = mutableListOf<Int>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path != "check") return desktop.post(path, body)
                val request = JSONObject(body)
                val page = request.getInt("page")
                checks += page
                if (page == 7) awaitCancellation()
                return request.put("size", JSONObject().put("width", 100).put("height", 1000).put("parts", 2)).toString()
            }
        }
        val state = ReaderState(this, remote, prefs, entry.copy(page = 6), false, prefetchAhead = 0) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) yield()
                state.beginGesture()
                state.scroll(1140f)
                while (7 !in checks) yield()
                assertEquals(7, state.placeholder?.page)
                state.scroll(400f)
                while (state.scene?.pos?.page != 8) yield()
                assertEquals(140, state.scene!!.offset)
                assertTrue(8 in checks)
            }
        } finally {
            state.close()
        }
    }

    @Test fun finalDragIsNotLostDuringAVolumeStep() = runBlocking {
        val desktop = Desktop()
        val clock = TestClock()
        val state = ReaderState(this, desktop, prefs, entry, false, clock = clock) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                clock.expire()
                state.pressVolume()
                desktop.checking.await()
                state.beginGesture()
                state.scroll(40f)
                state.scroll(-10f)
                while (state.scene!!.offset != 350 && state.problem == null) delay(5)
                assertEquals(350, state.scene!!.offset)
            }
        } finally {
            state.close()
        }
    }

    @Test fun stripTouchIncludesMovementBeforeSlopAndAtFingerUp() = runBlocking {
        val test = InstrumentationRegistry.getInstrumentation()
        val intent = Intent(test.targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        try {
            val remote = StripDesktop(listOf(500))
            val start = ReadingStart("", remote.members.single())
            val opened = CompletableDeferred<Unit>()
            val moved = CompletableDeferred<Float>()
            test.runOnMainSync {
                activity.setContent {
                    ReaderScreen(remote, false, start, {
                        if (it.offset == 0f) opened.complete(Unit) else moved.complete(it.offset)
                    }, {})
                }
            }
            withTimeout(5000) {
                opened.await()
                val view = activity.window.decorView
                val distance = minOf(view.height, view.width) / 3
                test.runOnMainSync {
                    val time = SystemClock.uptimeMillis()
                    fun touch(action: Int, delta: Int) {
                        val event = MotionEvent.obtain(time, SystemClock.uptimeMillis(), action,
                            view.width / 2f, view.height / 2f - delta, 0)
                        try { activity.dispatchTouchEvent(event) } finally { event.recycle() }
                    }
                    touch(MotionEvent.ACTION_DOWN, 0)
                    touch(MotionEvent.ACTION_MOVE, 5)
                    touch(MotionEvent.ACTION_MOVE, distance / 2)
                    touch(MotionEvent.ACTION_UP, distance)
                }
                assertEquals(distance / (view.width * 5f), moved.await(), .001f)
            }
        } finally {
            test.runOnMainSync { activity.finish() }
        }
    }

    @Test fun retryingTheSecondChapterCannotRestoreAReplacedFirstChapter() = runBlocking {
        val desktop = StripDesktop(listOf(200, 200))
        val reader = Reader(desktop, ReadingStart("", desktop.members.first()))
        val window = ReadingWindow(reader) { Viewport(100, 300, Layout.Strip) }
        try {
            val scene = window.load(reader.start())
            assertTrue(scene.acrossChapters)
            reader.clearPrepared()
            desktop.replaced = 0
            val failure = runCatching { window.reload(scene, scene.tiles.last()) }.exceptionOrNull()
            assertEquals("updated", (failure as? ViewerFailure)?.code)
            assertEquals(scene.pos, window.requested)
        } finally {
            window.close()
        }
    }

    @Test fun aSlowSecondChapterCannotExtendTheFirstChaptersConfirmation() = runBlocking {
        val desktop = StripDesktop(listOf(200, 200))
        var time = 0L
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path == "check" && desktop.sessions[JSONObject(body).getString("session")] == 1) {
                    time += 10_000_000_000L
                }
                return desktop.post(path, body)
            }
        }
        val reader = Reader(remote, ReadingStart("", desktop.members.first())) { time }
        val window = ReadingWindow(reader) { Viewport(100, 300, Layout.Strip) }
        try {
            val scene = window.load(reader.start())
            assertTrue(scene.acrossChapters)
            window.authorize(scene)
            reader.visibleBook = scene.pos.book
            time += 25_000_000_000L
            assertFalse(reader.ready(scene.copy(tiles = scene.tiles.take(1))))
        } finally {
            window.close()
        }
    }

    @Test fun aDragDuringTheInitialDelayResumesPreloadingAfterTheStripStops() = runBlocking {
        val desktop = StripDesktop(listOf(1000), pages = 2)
        val state = ReaderState(this, desktop, prefs, ReadingStart("", desktop.members.single()), false) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                val start = state.scene!!
                state.shown(start)
                state.beginGesture()
                state.scroll(30f)
                while (state.scene === start) yield()
                state.shown(state.scene!!)
                desktop.prefetched.await()
                assertNull(state.problem)
                assertEquals(30, state.scene!!.offset)
            }
        } finally {
            state.close()
        }
    }

    @Test fun movingAcrossAlreadyVisiblePartsRechecksTheBookOnlyOnce() = runBlocking {
        val desktop = Desktop()
        val checks = mutableListOf<String>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path == "check") checks += JSONObject(body).getString("session")
                return desktop.post(path, body)
            }
        }
        val clock = TestClock()
        val state = ReaderState(this, remote, prefs, entry, false, clock = clock) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 700))
                while (state.scene == null) delay(5)
                assertEquals(2, state.scene!!.tiles.size)
                clock.expire()
                state.beginGesture()
                state.scroll(100f)
                while (state.scene!!.offset == 0) yield()
                state.beginGesture()
                state.scroll(10f)
                while (state.scene!!.offset != 110) yield()
                assertEquals(listOf("spring"), checks)
                clock.expire()
                state.beginGesture()
                state.scroll(10f)
                while (state.scene!!.offset != 120) yield()
                assertEquals(listOf("spring", "spring"), checks)
            }
        } finally {
            state.close()
        }
    }

    @Test fun draggingWithinTwoVisibleChaptersChecksEachOnceAndKeepsTheFinalOffset() = runBlocking {
        val desktop = StripDesktop(listOf(1000, 1000))
        val checks = mutableListOf<String>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path == "check") checks += JSONObject(body).getString("session")
                return desktop.post(path, body)
            }
        }
        val marks = mutableListOf<ReadingProgress>()
        val start = ReadingStart("seasons", desktop.members.first(), 1, "image-0", .8f)
        val state = ReaderState(this, remote, prefs, start, false, onProgress = marks::add)
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                state.beginGesture()
                state.scroll(10f)
                while (state.scene!!.offset == 800) yield()
                state.scroll(30f)
                state.scroll(-15f)
                while (state.scene!!.offset != 825) yield()
                assertEquals(2, checks.size)
                assertEquals(2, checks.distinct().size)
                val frame = state.scene!!
                assertEquals(listOf(-825, 175), frame.tiles.map { it.slice.top })
                state.shown(frame)
                state.flush()
                assertEquals(.825f, marks.last().offset, .001f)
            }
        } finally {
            state.close()
        }
    }

    @Test fun releaseKeepsThePendingTurnButRetryWaitsForANewCheck() = runBlocking {
        val desktop = Desktop(total = 2)
        val waiting = CompletableDeferred<Unit>()
        val ready = CompletableDeferred<Unit>()
        val retrying = CompletableDeferred<Unit>()
        val retry = CompletableDeferred<Unit>()
        var checks = 0
        var turns = 0
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path == "check") {
                    if (++checks == 1) throw ViewerFailure("busy", "正在打包")
                    retrying.complete(Unit)
                    retry.await()
                }
                return desktop.post(path, body)
            }

            override suspend fun fetch(path: String, body: String): ViewerBytes {
                if (JSONObject(body).getInt("page") == 2) {
                    turns++
                    waiting.complete(Unit)
                    ready.await()
                }
                return desktop.fetch(path, body)
            }
        }
        withContext(androidx.compose.ui.platform.AndroidUiDispatcher.Main) {
            val clock = TestClock()
            val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last()), false, clock = clock) {}
            try {
                withTimeout(3000) {
                    state.resume()
                    state.resize(IntSize(100, 100))
                    while (state.scene == null) delay(10)
                    state.beginGesture()
                    state.swipe(-50f)
                    waiting.await()
                    state.settle(true)
                    ready.complete(Unit)
                    while (state.scene!!.pos.page == 1 && state.problem == null) delay(10)
                    assertNull(state.problem)
                    assertEquals(1, turns)
                    state.beginGesture()
                    state.swipe(50f)
                    while (state.preview == null) delay(10)
                    clock.expire()
                    state.settle(true)
                    while (state.problem == null) delay(10)
                    assertEquals("busy", state.problem!!.code)
                    assertEquals(2, state.scene!!.pos.page)
                    state.retry()
                    retrying.await()
                    assertNull(state.preview)
                    retry.complete(Unit)
                    while (state.scene!!.pos.page == 2 && state.problem == null) delay(10)
                    assertNull(state.problem)
                }
            } finally {
                state.close()
            }
        }
    }

    @Test fun hidingSystemBarsOpensAndDownloadsASinglePageOnlyOnce() = runBlocking {
        val desktop = Desktop()
        val state = ReaderState(this, desktop, prefs, entry.copy(member = chapters.last()), false) {}
        try {
            state.resume()
            state.resize(IntSize(100, 110))
            withTimeout(3000) {
                while (desktop.opened.isEmpty()) yield()
                state.resize(IntSize(100, 120))
                while (desktop.pages == 0) yield()
                state.resize(IntSize(100, 130))
                while (state.scene?.view?.height != 130) delay(10)
                state.shown(state.scene!!)
                state.resize(IntSize(100, 140))
                while (state.scene?.view?.height != 140) delay(10)
            }
            assertEquals(20, state.scene!!.tiles.single().slice.top)
            // The previous chapter can now preload independently of resizing.
            assertEquals(1, desktop.opened.count { it == chapters.last().bookId })
            assertEquals(1, desktop.downloaded.count { it == chapters.last().bookId })
        } finally {
            state.close()
        }
    }

    @Test fun jumpingToAnUnmeasuredPageLoadsItsDimensionsBeforeDrawing() = runBlocking {
        val desktop = Desktop(total = 4, partial = true)
        val state = ReaderState(this, desktop, prefs, entry.copy(member = chapters.last()), false) {}
        try {
            state.resume()
            state.resize(IntSize(100, 400))
            withTimeout(3000) {
                while (state.scene == null && state.problem == null) delay(10)
                assertNull(state.problem)
                state.jump(4)
                while (state.scene!!.pos.page == 1 && state.problem == null) delay(10)
                assertNull(state.problem)
                assertEquals(4, state.scene!!.pos.page)
                assertEquals(150, state.scene!!.tiles.single().slice.top)
                assertEquals(2, desktop.pages)
                assertTrue(desktop.checking.isCompleted)
            }
        } finally {
            state.close()
        }
    }

    @Test fun keysTurnFromFailedPagesBeforeAnyPictureHasLoaded() = runBlocking {
        for (tv in listOf(false, true)) {
            val desktop = Desktop(total = 3)
            var broken = true
            val remote = object : ViewerRemote by desktop {
                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    if (broken) throw ViewerFailure("bad_page", "无法显示这一页")
                    return desktop.fetch(path, body)
                }
            }
            val marks = mutableListOf<Int>()
            val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last()), tv,
                prefetchAhead = 0) { marks += it.page }
            fun press(direction: Int) {
                state.readingKey(direction, true, 0)
                state.readingKey(direction, false, 0)
            }
            try {
                withTimeout(3000) {
                    state.volume = !tv
                    state.resume()
                    state.resize(IntSize(100, 200))
                    while (state.problem == null) delay(5)
                    assertEquals(1, state.page?.page)
                    assertNull(state.scene)
                    press(1)
                    while (state.problem == null || state.page?.page != 2) delay(5)
                    assertEquals("bad_page", state.problem?.code)
                    assertNull(state.scene)
                    assertTrue(marks.isEmpty())
                    broken = false
                    press(-1)
                    while (state.scene == null) delay(5)
                    assertNull(state.problem)
                    assertEquals(1, state.scene!!.pos.page)
                    state.shown(state.scene!!)
                    assertEquals(listOf(1), marks)
                }
            } finally {
                state.close()
            }
        }
    }

    @Test fun turningAwayFromAPendingRetryRejectsLatePixelsAndProgress() = runBlocking {
        for (tv in listOf(false, true)) withTimeout(4000) {
            val desktop = Desktop(total = 3)
            val started = CompletableDeferred<Unit>()
            val ready = CompletableDeferred<Unit>()
            var broken = true
            val remote = object : ViewerRemote by desktop {
                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    if (JSONObject(body).getInt("page") == 2) {
                        if (broken) throw ViewerFailure("bad_page", "坏页")
                        started.complete(Unit)
                        return withContext(NonCancellable) {
                            ready.await()
                            desktop.fetch(path, body)
                        }
                    }
                    return desktop.fetch(path, body)
                }
            }
            val marks = mutableListOf<Int>()
            val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last()), tv, prefetchAhead = 0) {
                marks += it.page
            }
            try {
                state.resume()
                state.resize(IntSize(100, 200))
                while (state.scene == null) delay(5)
                state.shown(state.scene!!)
                state.tools = true
                state.step(1)
                while (state.problem == null) delay(5)
                assertTrue(state.tools)
                assertNull(state.chapterIssue)
                state.tools = false
                broken = false
                state.retry()
                started.await()
                assertTrue(state.retrying)
                assertEquals("坏页", state.retryIssue?.message)
                assertEquals(2, state.page?.page)
                state.readingKey(1, true, 0)
                state.readingKey(1, false, 0)
                while (state.scene?.pos?.page != 3) delay(5)
                val current = checkNotNull(state.scene)
                state.shown(current)
                ready.complete(Unit)
                coroutineContext.job.children.toList().joinAll()
                assertSame(current, state.scene)
                assertNull(state.retryIssue)
                assertEquals(listOf(1, 3), marks)
            } finally {
                ready.complete(Unit)
                state.close()
            }
        }
    }

    @Test fun manualChapterRetryKeepsTheOldSceneUntilTheNewChapterOpens() = runBlocking {
        val desktop = Desktop(total = 3)
        var attempts = 0
        var offline = true
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path == "open" && JSONObject(body).getString("bookId") == "summer" && ++attempts <= 2)
                    throw ViewerFailure("unavailable", "暂不可读")
                return desktop.post(path, body)
            }

            override suspend fun fetch(path: String, body: String): ViewerBytes {
                if (offline && JSONObject(body).getString("session") == "summer")
                    throw ViewerFailure("offline", "连接已断开")
                return desktop.fetch(path, body)
            }
        }
        val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last(), page = 3), true,
            prefetchAhead = 0) {}
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 200))
                while (state.scene == null) delay(5)
                val original = state.scene
                state.chapter(chapters[1])
                repeat(2) {
                    while (state.chapterIssue == null) delay(5)
                    assertSame(original, state.scene)
                    assertEquals(3, state.page?.page)
                    assertNull(state.retryIssue)
                    state.retryChapter()
                }
                while (state.problem == null) delay(5)
                assertEquals(3, attempts)
                assertNull(state.chapterIssue)
                assertEquals(chapters[1], state.page?.book?.member)
                assertEquals(1, state.page?.page)
                offline = false
                state.retry()
                while (state.onErrorPage) delay(5)
                assertEquals(chapters[1], state.scene?.pos?.book?.member)
                assertEquals(1, state.page?.page)
            }
        } finally {
            state.close()
        }
    }

    @Test fun unopenedChapterKeepsTheFailedOrPendingPageForRetryAndDirectionKeys() = runBlocking {
        for (pending in listOf(true, false)) for (code in listOf("busy", "offline", "retry")) withTimeout(4000) {
            val desktop = Desktop(total = 3)
            var attempts = 0
            var secondPageReads = 0
            val remote = object : ViewerRemote by desktop {
                override suspend fun post(path: String, body: String): String {
                    if (path == "open" && JSONObject(body).getString("bookId") == "summer" && ++attempts <= 2)
                        throw ViewerFailure(code, "稍后重试")
                    return desktop.post(path, body)
                }

                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    val request = JSONObject(body)
                    if (request.getString("session") == "fall" && request.getInt("page") == 1) {
                        if (pending) awaitCancellation()
                        throw ViewerFailure("bad_page", "坏页")
                    }
                    if (request.getString("session") == "fall" && request.getInt("page") == 2) secondPageReads++
                    return desktop.fetch(path, body)
                }
            }
            val marks = mutableListOf<ReadingProgress>()
            val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last(), page = 3), true,
                prefetchAhead = if (code == "busy") 1 else 0, onProgress = marks::add)
            fun press(direction: Int) {
                state.readingKey(direction, true, 0)
                state.readingKey(direction, false, 0)
            }
            try {
                state.resume()
                state.resize(IntSize(100, 200))
                while (state.scene == null) delay(5)
                state.shown(state.scene!!)
                if (code == "busy") {
                    desktop.ready.complete(Unit)
                    desktop.prepared.await()
                    assertEquals(1, secondPageReads)
                }
                state.jump(1)
                if (pending) assertEquals(1, state.placeholder?.page) else while (state.problem == null) delay(5)
                press(-1)
                repeat(2) { attempt ->
                    while (state.problem?.message?.contains("切换章节失败") != true) delay(5)
                    assertEquals(chapters.last(), state.page?.book?.member)
                    assertEquals(1, state.page?.page)
                    assertNull(state.chapterIssue)
                    assertEquals(listOf(3), marks.map { it.page })
                    if (attempt == 0) state.retry()
                }
                if (code == "busy") {
                    press(1)
                    while (state.scene?.pos?.page != 2) delay(5)
                    assertEquals(chapters.last(), state.page?.book?.member)
                    assertEquals("错误占位必须清除之前预取的正文", 2, secondPageReads)
                } else {
                    state.retry()
                    while (state.onErrorPage) delay(5)
                    assertEquals(chapters[1], state.page?.book?.member)
                    assertEquals(3, state.page?.page)
                }
                assertNull(state.retryIssue)
            } finally {
                state.close()
            }
        }
    }

    @Test fun retryKeepsTheChapterReachedFromAPendingPage() = runBlocking {
        val desktop = Desktop(total = 3)
        var broken = true
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val request = JSONObject(body)
                if (request.getString("session") == "fall") {
                    if (request.getInt("page") == 1) awaitCancellation()
                } else if (broken) throw ViewerFailure("offline", "连接已断开")
                return desktop.fetch(path, body)
            }
        }
        val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last(), page = 3), true,
            prefetchAhead = 0) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 200))
                while (state.scene == null) delay(5)
                state.jump(1)
                state.step(-1)
                while (state.problem == null) delay(5)
                assertEquals(chapters[1], state.page?.book?.member)
                broken = false
                state.retry()
                while (state.onErrorPage) delay(5)
                assertEquals(chapters[1], state.page?.book?.member)
                assertEquals(3, state.page?.page)
            }
        } finally {
            state.close()
        }
    }

    @Test fun failedDimensionCheckKeepsTheJumpTargetForRetry() = runBlocking {
        val desktop = Desktop(total = 4, partial = true)
        val checks = mutableListOf<Int>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (path == "check") {
                    checks += JSONObject(body).getInt("page")
                    if (checks.size == 1) throw ViewerFailure("offline", "连接已断开")
                    if (checks.size == 2) awaitCancellation()
                }
                return desktop.post(path, body)
            }
        }
        val marks = mutableListOf<Int>()
        val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last()), false,
            prefetchAhead = 0) { marks += it.page }
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 200))
                while (state.scene == null) delay(5)
                state.shown(state.scene!!)
                state.jump(4)
                while (state.problem == null) delay(5)
                assertEquals("offline", state.problem?.code)
                assertEquals(4, state.page?.page)
                assertEquals(listOf(1), marks)
                state.retry()
                assertEquals(4, state.page?.page)
                while (checks.size < 2) delay(5)
                state.pause()
                state.resume()
                assertEquals("offline", state.problem?.code)
                assertEquals(4, state.page?.page)
                state.retry()
                while (state.scene?.pos?.page != 4 && state.problem == null) delay(5)
                assertNull(state.problem)
                assertEquals(listOf(4, 4, 4), checks)
                state.shown(state.scene!!)
                assertEquals(listOf(1, 4), marks)
            }
        } finally {
            state.close()
        }
    }

    @Test fun leavingTheLastPlaceholderRejectsItsLateResponse() = runBlocking {
        val desktop = Desktop(total = 4, partial = true)
        val started = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val marks = mutableListOf<ReadingProgress>()
        var requests = 0
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val result = desktop.fetch(path, body)
                if (JSONObject(body).getInt("page") == 4) {
                    requests++
                    started.complete(Unit)
                    withContext(NonCancellable) { release.await() }
                }
                return result
            }
        }
        val state = ReaderState(this, remote, prefs, entry.copy(member = chapters.last()), false, onProgress = marks::add)
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 200))
                while (state.scene == null) delay(5)
                state.jump(4)
                started.await()
                state.tapPage(1)
                state.beginGesture()
                state.swipe(-60f)
                state.settle(true)
                assertEquals(4, state.placeholder?.page)
                state.shown(state.scene!!)
                assertTrue(marks.isEmpty())
                state.tapPage(-1)
                while (state.scene?.pos?.page != 3) delay(5)
                release.complete(Unit)
                yield()
                state.shown(state.scene!!)
                assertEquals(1, requests)
                assertNull(state.placeholder)
                assertEquals(listOf(3), marks.map { it.page })
            }
        } finally {
            release.complete(Unit)
            state.close()
        }
    }

    @Test fun aJumpIntoAStripCanScrollBackWithoutWaitingForTheOffscreenTail() = runBlocking {
        val desktop = StripDesktop(listOf(500), pages = 5)
        val release = CompletableDeferred<Unit>()
        val waiting = CompletableDeferred<Unit>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                when (JSONObject(body).getInt("page")) {
                    3 -> release.await()
                    4 -> { waiting.complete(Unit); awaitCancellation() }
                }
                return desktop.fetch(path, body)
            }
        }
        val state = ReaderState(this, remote, prefs, ReadingStart("", desktop.members.single()), false) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                state.jump(3)
                state.pressVolume()
                assertEquals(3, state.placeholder?.page)
                assertEquals(320f, state.placeholderOffset, .01f)
                release.complete(Unit)
                waiting.await()
                state.beginGesture()
                state.scroll(-310f)
                while (state.placeholder != null) delay(5)
                assertEquals(3, state.scene!!.pos.page)
                assertEquals(10, state.scene!!.offset)
            }
        } finally {
            state.close()
        }
    }

    @Test fun backwardScrollEntersThePreviousPlaceholderFromItsBottom() = runBlocking {
        val desktop = StripDesktop(listOf(1000), pages = 5)
        val release = CompletableDeferred<Unit>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                if (JSONObject(body).getInt("page") == 3) release.await()
                return desktop.fetch(path, body)
            }
        }
        val state = ReaderState(this, remote, prefs, ReadingStart("", desktop.members.single(), page = 4), false) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                state.beginGesture()
                state.scroll(-420f)
                assertEquals(3, state.placeholder?.page)
                release.complete(Unit)
                while (state.placeholder != null) delay(5)
                assertEquals(3, state.scene!!.pos.page)
                assertEquals(580, state.scene!!.offset)
            }
        } finally {
            state.close()
        }
    }

    @Test fun resizingDuringPrefetchDoesNotRepeatItOrSkipAuthorizationOnTurn() = runBlocking {
        val desktop = Desktop(total = 2)
        val clock = TestClock()
        val state = ReaderState(this, desktop, prefs, entry.copy(member = chapters.last()), false, clock = clock) {}
        try {
            state.resume()
            state.resize(IntSize(100, 110))
            withTimeout(3000) {
                while (state.scene == null) delay(10)
                state.shown(state.scene!!)
                while (desktop.pages < 2) yield()
                state.resize(IntSize(100, 140))
                while (state.scene?.view?.height != 140) delay(10)
                state.shown(state.scene!!)
                desktop.ready.complete(Unit)
                desktop.prepared.await()
                clock.expire()
                state.step(1)
                while (state.problem == null && state.scene!!.pos.page == 1) delay(10)
            }
            assertEquals(2, desktop.pages)
            assertEquals("expired", state.problem?.code)
            assertEquals(1, state.scene!!.pos.page)
        } finally {
            state.close()
        }
    }

    @Test fun unavailableNextChapterPrefetchLeavesTheCurrentPageReadable() = runBlocking {
        val desktop = Desktop(rejectPrefetch = true)
        val state = ReaderState(this, desktop, prefs, entry, false) {}
        try {
            state.resume()
            state.resize(IntSize(100, 1000))
            withTimeout(3000) {
                while (state.scene == null) delay(10)
                state.shown(state.scene!!)
                desktop.ready.complete(Unit)
                desktop.prepared.await()
                yield()
            }
            assertNull(state.problem)
            assertEquals(chapters.first(), state.scene!!.pos.book.member)
        } finally {
            state.close()
        }
    }

    @Test fun aDragKeepsItsImagePositionWhenTheWidthChangesDuringAuthorization() = runBlocking {
        val desktop = Desktop()
        val clock = TestClock()
        val state = ReaderState(this, desktop, prefs, entry.copy(imageId = "spring", offset = .2f), false, clock = clock) {}
        try {
            state.resume()
            state.resize(IntSize(100, 200))
            withTimeout(3000) {
                while (state.scene == null) delay(10)
                clock.expire()
                state.beginGesture()
                state.scroll(80f)
                desktop.checking.await()
                state.resize(IntSize(200, 400))
                while (state.scene?.view?.width != 200) delay(10)
            }
            assertEquals(.28f, state.scene!!.progress.offset, .001f)
            assertEquals(560, state.scene!!.offset)
        } finally {
            state.close()
        }
    }

    @Test fun visibleStripChaptersAreReadButResumeKeepsTheTopImageAndOffset() = runBlocking {
        val history = History()
        val state = ReaderState(this, Desktop(), prefs, entry, false, onProgress = history::displayed)
        try {
            state.resume()
            state.resize(IntSize(100, 400))
            withTimeout(3000) {
                while (state.scene == null) delay(10)
                state.shown(state.scene!!)
                delay(50)
                state.beginGesture()
                state.scroll(900f)
                while (state.scene?.offset != 900 && state.problem == null) delay(10)
                assertNull(state.problem)
                state.shown(state.scene!!)
            }
            state.flush()
            assertTrue(history.isRead(chapters[0]))
            assertTrue(history.isRead(chapters[1]))
            assertFalse(history.isRead(chapters[2]))
            val plan = history.plan(Card("series", "四季", chapters, "seasons"))
            assertEquals(chapters[0].bookId, plan.lastRead?.bookId)
            assertEquals(entry.copy(imageId = "spring", offset = .9f), plan.resume)
        } finally {
            state.close()
        }
    }

    @Test fun interruptedReopenRejectsLatePicturesAndProgress() = runBlocking {
        val desktop = StripDesktop(listOf(1000))
        val waiting = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val returned = CompletableDeferred<Unit>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val page = desktop.fetch(path, body)
                if (page.version == "new" && waiting.complete(Unit)) {
                    withContext(NonCancellable) { release.await() }
                    returned.complete(Unit)
                    return page.copy(imageId = "late")
                }
                return page
            }
        }
        val marks = mutableListOf<ReadingProgress>()
        val clock = TestClock()
        val state = ReaderState(this, remote, prefs, ReadingStart("", desktop.members.single()), false, clock = clock, onProgress = marks::add)
        try {
            withTimeout(5000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(10)
                val old = state.scene!!
                clock.expire()
                desktop.replaced = 0
                desktop.replaceImage = true
                state.step(1)
                while (state.problem == null) delay(10)
                assertEquals("updated", state.problem?.code)
                assertNull(state.scene)
                assertNull(state.preview)
                assertTrue(desktop.sessions.isEmpty())
                state.retry()
                waiting.await()
                assertNull(state.scene)
                state.shown(old) // The old draw callback arrived after the rejection.
                state.flush()
                assertTrue(marks.isEmpty())
                state.pause()
                state.resume()
                assertEquals("updated", state.problem?.code)
                assertNull(state.scene)
                state.retry()
                while (state.scene == null && state.problem == null) delay(10)
                assertNull(state.problem)
                val fresh = state.scene!!
                state.shown(fresh)
                release.complete(Unit)
                returned.await()
                yield()
                state.shown(old)
                state.flush()
                assertSame(fresh, state.scene)
                assertEquals(listOf("new-0"), marks.map { it.imageId })
            }
        } finally {
            release.complete(Unit)
            state.close()
        }
    }

    @Test fun reopeningAnUpdatedVisibleChapterRestoresTheTopStripImage() = runBlocking {
        for (changed in listOf(0, 1)) {
            for (changeImage in listOf(false, true)) {
                checkReopen(changed, changeImage, tv = true)
                checkReopen(changed, changeImage, tv = false)
            }
        }
    }

    private suspend fun CoroutineScope.checkReopen(changed: Int, replaceImage: Boolean, tv: Boolean) {
        val desktop = StripDesktop(listOf(1000, 1000), pages = 2)
        val start = ReadingStart("seasons", desktop.members[0], 2, "image-0", .9f)
        val history = History()
        val card = Card("series", "四季", desktop.members, "seasons")
        val state = ReaderState(this, desktop, prefs, start, tv, onProgress = history::displayed)
        try {
            state.resume()
            state.resize(IntSize(100, 400))
            withTimeout(3000) {
                while (state.scene == null && state.problem == null) delay(10)
                assertNull(state.problem)
                val before = state.scene!!
                assertEquals(desktop.members, before.tiles.map { it.slice.pos.book.member })
                state.shown(before)
                desktop.replaced = changed
                desktop.replaceImage = replaceImage
                if (tv) state.step(1) else {
                    state.beginGesture()
                    state.scroll(-20f)
                }
                while (state.problem == null && state.scene === before) delay(10)
                assertEquals("updated", state.problem?.code)
                assertNull(state.scene)
                assertEquals(start, history.plan(card).resume)
                state.retry()
                while (state.scene == null && state.problem == null) delay(10)
                assertNull(state.problem)
                val restored = state.scene!!
                assertEquals(start.member, restored.pos.book.member)
                assertEquals(2, restored.pos.page)
                val topChanged = changed == 0 && replaceImage
                assertEquals(if (topChanged) 0 else 900, restored.offset)
                if (!topChanged) assertEquals(desktop.members, restored.tiles.map { it.slice.pos.book.member })
                state.shown(restored)
                state.flush()
                assertEquals(if (topChanged) start.copy(imageId = "new-0", offset = 0f) else start,
                    history.plan(card).resume)
                if (!tv) {
                    state.beginGesture()
                    state.scroll(40f)
                    while (state.scene === restored && state.problem == null) delay(10)
                    assertNull(state.problem)
                    assertEquals(restored.offset + 40, state.scene!!.offset)
                }
            }
        } finally {
            state.close()
        }
    }

    @Test fun continuousStripsMeetWithoutAGapAndFillTheShortFinalChapter() = runBlocking {
        val first = window.load(reader.start())
        val across = window.scroll(first, 900)
        assertEquals(listOf(0, 100), across.tiles.map { maxOf(0, it.slice.top) })
        assertEquals(listOf("spring", "summer"), across.tiles.map { it.slice.pos.book.member.bookId })
        val next = window.scroll(across, 320)
        assertEquals(chapters[1], next.pos.book.member)
        assertEquals(.22f, next.progress.offset, .001f)
        assertFalse(next.progress.finished)
        val bottom = window.scroll(next, 430)
        assertTrue(bottom.progress.finished)
        assertEquals(chapters[2], bottom.tiles.last().slice.pos.book.member)
        assertEquals(350, bottom.tiles.last().slice.top)
        val end = window.scroll(bottom, 320)
        assertEquals(700, end.offset)
        assertEquals(400, end.tiles.last().slice.bottom)
        assertEquals(chapters[1], end.pos.book.member)
    }

    @Test fun manualStripJoinsOrdinaryChaptersAndIsSavedOnlyForTheSelectedBook() = runBlocking {
        val modes = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-strip-mode", 0)
        for (tv in listOf(false, true)) withTimeout(3000) {
            modes.edit().clear().apply()
            val desktop = StripDesktop(listOf(200, 200), strip = false)
            val start = ReadingStart("series", desktop.members.first())
            val prefix = if (tv) "tv/" else ""
            val first = "${prefix}test/work/target/${desktop.members.first().registration}"
            fun open() = ReaderState(this, desktop, modes, start, tv, prefetchAhead = 0) {}
            val state = open()
            fun move(direction: Int) {
                if (tv) state.step(direction) else {
                    state.beginGesture()
                    state.scroll(120f * direction)
                }
            }
            try {
                state.resume()
                state.resize(IntSize(100, 150))
                while (state.scene == null) delay(5)
                assertFalse(state.scene!!.strip)
                state.layout(ReadingMode.Strip)
                // Pause before the requested layout has had a chance to load.
                state.pause()
                state.resume()
                while (!state.scene!!.strip) delay(5)
                move(1)
                while (!state.scene!!.acrossChapters) delay(5)
                assertEquals(desktop.members, state.scene!!.tiles.map { it.slice.pos.book.member })
                move(1)
                while (state.index != 1) delay(5)
                assertTrue(state.scene!!.strip)
                move(-1)
                while (state.index != 0) delay(5)
                assertTrue(state.scene!!.acrossChapters)
                state.pause()
                state.resume()
                state.chapter(desktop.members.last())
                while (state.index != 1) delay(5)
                assertTrue(state.scene!!.strip)
            } finally {
                state.close()
            }
            assertEquals(mapOf(first to ReadingMode.Strip.name), modes.all)
            val reopened = open()
            try {
                reopened.resume()
                reopened.resize(IntSize(100, 150))
                while (reopened.scene == null) delay(5)
                assertEquals(ReadingMode.Strip, reopened.mode)
                assertTrue(reopened.scene!!.strip)
                reopened.layout(ReadingMode.Auto)
                while (reopened.scene!!.strip) delay(5)
                assertTrue(modes.all.isEmpty())
            } finally {
                reopened.close()
            }
        }
    }

    @Test fun onlyTheOpeningBooksPreferenceAndDetectionApplyUntilExit() = runBlocking {
        val modes = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("tv-reader-modes", 0)
        val first = "tv/test/work/target/${chapters.first().registration}"
        val second = "tv/test/work/target/${chapters[1].registration}"
        val last = "tv/test/work/target/${chapters.last().registration}"
        modes.edit().clear().putString(first, ReadingMode.Pages.name).putString(second, ReadingMode.Strip.name).apply()
        fun reader(tv: Boolean) = ReaderState(this, Desktop(), modes, entry, tv, prefetchAhead = 0) {}
        val state = reader(true)
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                assertFalse(state.scene!!.strip)
                state.step(1)
                while (state.index != 1) delay(5)
                assertFalse(state.scene!!.strip)
                state.chapter(chapters.last())
                while (state.index != 2) delay(5)
                assertFalse(state.scene!!.strip)
                state.layout(ReadingMode.Auto)
                while (!state.scene!!.strip) delay(5)
                state.pause()
                state.resume()
                state.chapter(chapters.first())
                while (state.index != 0) delay(5)
                assertTrue(state.scene!!.strip)
                state.chapter(chapters.last())
                while (state.index != 2) delay(5)
                assertTrue(state.scene!!.strip)
                state.layout(ReadingMode.Pages)
                while (state.scene!!.strip) delay(5)
                state.chapter(chapters[1])
                while (state.index != 1) delay(5)
                assertFalse(state.scene!!.strip)
                assertEquals(ReadingMode.Pages, state.mode)
            }
        } finally {
            state.close()
        }
        assertEquals(mapOf(first to ReadingMode.Pages.name, second to ReadingMode.Strip.name,
            last to ReadingMode.Pages.name), modes.all)
        for (tv in listOf(false, true)) withTimeout(3000) {
            val reopened = reader(tv)
            try {
                reopened.resume()
                reopened.resize(IntSize(100, 400))
                while (reopened.scene == null) delay(5)
                assertEquals(if (tv) ReadingMode.Pages else ReadingMode.Auto, reopened.mode)
                assertEquals(!tv, reopened.scene!!.strip)
            } finally {
                reopened.close()
            }
        }
    }

    @Test fun dynamicRefreshFollowsThePhoneAcrossBooksAndNeverEnablesOnTV() = runBlocking {
        val options = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-refresh", 0)
        options.edit().clear().apply()
        val original = ReaderState(this, Desktop(), options, entry, false) {}
        assertTrue(original.dynamicRefresh)
        original.selectRefresh(false)
        original.close()
        val other = ReaderState(this, Desktop(), options, entry.copy(member = chapters.last()), false) {}
        assertFalse(other.dynamicRefresh)
        other.selectRefresh(true)
        other.close()
        val tv = ReaderState(this, Desktop(), options, entry, true) {}
        assertFalse(tv.dynamicRefresh)
        tv.selectRefresh(false)
        tv.close()
        val reopened = ReaderState(this, Desktop(), options, entry, false) {}
        assertTrue(reopened.dynamicRefresh)
        reopened.close()
    }

    @Test fun smoothVolumeIsAnOptInPhonePreferenceAcrossBooksAndReaderSessions() = runBlocking {
        val options = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-volume-mode", 0)
        options.edit().clear().apply()
        val original = ReaderState(this, Desktop(), options, entry, false) {}
        assertFalse(original.smoothVolume)
        original.toggleVolume()
        original.toggleSmoothVolume()
        original.toggleVolume()
        original.close()
        val next = ReaderState(this, Desktop(), options, entry.copy(member = chapters.last()), false) {}
        assertFalse(next.volume)
        assertTrue(next.smoothVolume)
        assertFalse(ReaderState(this, Desktop(), options, entry, true) {}.smoothVolume)
        next.toggleVolume()
        assertTrue(next.smoothVolume)
        next.toggleSmoothVolume()
        next.close()
        assertFalse(ReaderState(this, Desktop(), options, entry, false) {}.smoothVolume)
    }

    @Test fun phoneWidthScrollStaysOnOnePageAndRemembersOnlyTheInterfacePreference() = runBlocking {
        val modes = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-width", 0)
        modes.edit().clear().apply()
        val state = ReaderState(this, Desktop(total = 2), modes, entry, false, prefetchAhead = 0) {}
        try {
            withTimeout(4000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                state.tools = true
                state.layout(ReadingMode.Pages)
                while (state.scene?.view?.layout != Layout.Whole) delay(5)
                state.layout()
                while (state.scene?.view?.layout != Layout.Width) delay(5)
                assertTrue(state.tools)
                state.tools = false
                state.beginGesture()
                state.scroll(900f)
                while (state.scene?.offset != 600) delay(5)
                assertEquals(1, state.page?.page)
                state.scroll(-200f)
                while (state.scene?.offset != 400) delay(5)
                state.layout(ReadingMode.Strip)
                while (state.scene?.strip != true) delay(5)
                assertTrue(ReaderState(this, Desktop(), modes, entry.copy(member = chapters.last()), false) {}.wide)
                assertFalse(ReaderState(this, Desktop(), modes, entry, true) {}.wide)
            }
        } finally {
            state.close()
        }
    }

    @Test fun automaticStripKeepsItsLayoutThroughAnOrdinaryChapterForAllInputs() = runBlocking {
        for (input in listOf("volume", "touch", "overshoot", "tv")) withTimeout(3000) {
            val tv = input == "tv"
            val start = entry.copy(member = chapters[1])
            val state = ReaderState(this, Desktop(stripHeight = 180), prefs, start, tv) {}
            suspend fun settle() {
                coroutineContext.job.children.toList().joinAll()
                assertNull(state.problem)
                assertFalse("可读的下一章不应提示等更新", state.notice.contains("等待更新"))
            }
            try {
                state.resume()
                state.resize(IntSize(100, 100))
                settle()
                repeat(if (input == "overshoot") 1 else 3) { step ->
                    when (input) {
                        "touch", "overshoot" -> {
                            state.beginGesture()
                            state.scroll(if (input == "touch") 80f else 250f)
                        }
                        "volume" -> state.pressVolume()
                        else -> state.step(1)
                    }
                    settle()
                    if (input != "overshoot" && step < 2) {
                        assertEquals(input, chapters[1], state.page!!.book.member)
                        assertEquals(input, 80 * (step + 1), state.scene!!.offset)
                        assertEquals(input, step == 1, state.scene!!.acrossChapters)
                    }
                }
                assertEquals(chapters[2], state.scene!!.pos.book.member)
                assertTrue(state.scene!!.strip)
                assertEquals(0, state.scene!!.offset)
            } finally {
                state.close()
            }
        }
    }

    @Test fun reopeningFromTheFirstChapterIgnoresTheSecondChaptersMode() = runBlocking {
        for (tv in listOf(false, true)) withTimeout(3000) {
            val desktop = StripDesktop(listOf(200, 200), pages = 2, strip = false)
            val modes = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-reopen", 0)
            val prefix = if (tv) "tv/" else ""
            val second = "${prefix}test/work/target/${desktop.members.last().registration}"
            modes.edit().clear().apply()
            fun open(index: Int) = ReaderState(this, desktop, modes, ReadingStart("series", desktop.members[index]),
                tv, prefetchAhead = 0) {}
            val original = open(1)
            try {
                original.resume()
                original.resize(IntSize(100, 150))
                while (original.scene == null) yield()
                original.layout(ReadingMode.Strip)
                while (original.scene?.strip != true) yield()
            } finally {
                original.close()
            }
            assertEquals(mapOf(second to ReadingMode.Strip.name), modes.all)
            val reopened = open(0)
            try {
                reopened.resume()
                reopened.resize(IntSize(100, 150))
                while (reopened.scene == null) yield()
                for (page in 1..3) {
                    reopened.step(1)
                    while (reopened.index != page / 2 || reopened.page?.page != page % 2 + 1) yield()
                    assertEquals(ReadingMode.Auto, reopened.mode)
                    assertFalse(reopened.scene!!.strip)
                }
                assertEquals(ReadingMode.Strip.name, modes.getString(second, null))
                // Explicitly choosing the inherited Auto clears only this chapter.
                val before = reopened.scene
                reopened.layout(ReadingMode.Auto)
                assertTrue(modes.all.isEmpty())
                assertSame(before, reopened.scene)
            } finally {
                reopened.close()
            }
        }
    }

    @Test fun openingOrdinaryPagesKeepsPageTurnsAcrossStripChapters() = runBlocking {
        for (tv in listOf(false, true)) for (wide in listOf(false, true)) withTimeout(3000) {
            val options = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-pages", 0)
            options.edit().clear().putBoolean(if (tv) "tv/width" else "width", wide).apply()
            val start = entry.copy(member = chapters.last())
            val state = ReaderState(this, Desktop(total = 3), options, start, tv, prefetchAhead = 0) {}
            try {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                state.step(-1)
                while (state.index != 1) delay(5)
                assertEquals(3, state.page!!.page)
                assertEquals(if (wide) Layout.Width else Layout.Whole, state.scene!!.view.layout)
                assertEquals(if (wide) 600 else 0, state.scene!!.offset)
                state.layout(ReadingMode.Strip)
                while (!state.scene!!.strip) delay(5)
                state.chapter(chapters.first())
                while (state.index != 0) delay(5)
                assertEquals(1, state.page!!.page)
                assertTrue(state.scene!!.strip)
                state.layout(ReadingMode.Auto)
                while (state.scene!!.strip) delay(5)
                assertEquals(if (wide) Layout.Width else Layout.Whole, state.scene!!.view.layout)
                state.chapter(chapters[1])
                while (state.index != 1) delay(5)
                assertEquals(1, state.page!!.page)
                assertEquals(0, state.scene!!.offset)
                assertFalse(state.scene!!.strip)
            } finally {
                state.close()
            }
        }
    }

    @Test fun stripCanResumeReverseAndRejectAnOffsetFromADifferentImage() = runBlocking {
        val page = reader.start()
        val same = entry.copy(imageId = "spring", offset = .4f)
        assertEquals(400, window.load(page, resume = same).offset)
        assertEquals(0, window.load(page, resume = same.copy(imageId = "old")).offset)
        val bottom = window.load(page, offset = 600)
        val next = window.scroll(bottom, 320)
        assertEquals(920, next.offset)
        assertTrue(next.progress.finished)
        assertEquals(600, window.scroll(next, -320).offset)
    }

    @Test fun shortLastStripPageMustReachTheBottomBeforeFinishing() = runBlocking {
        checkShortLastPage(tv = false)
        checkShortLastPage(tv = true)
    }

    private suspend fun CoroutineScope.checkShortLastPage(tv: Boolean) {
        val history = History()
        val card = Card("series", "四季", chapters, "seasons")
        val start = ReadingStart("seasons", chapters[1], 2, "summer", if (tv) .38f else .699f)
        val state = ReaderState(this, Desktop(total = 3, shortLast = true), prefs, start, tv, onProgress = history::displayed)
        try {
            state.resume()
            state.resize(IntSize(100, 400))
            withTimeout(3000) {
                while (state.scene == null) delay(10)
                state.shown(state.scene!!)
                state.flush()
                assertEquals(start, history.plan(card).resume)
                if (tv) state.step(1) else {
                    state.beginGesture()
                    state.scroll(1f)
                }
                while (state.scene?.offset != 700 && state.problem == null) delay(10)
                assertNull(state.problem)
                state.shown(state.scene!!)
                state.flush()
            }
            assertEquals(ReadingStart("seasons", chapters[2]), history.plan(card).resume)
            val waiting = history.plan(card.copy(members = chapters.take(2) + chapters[2].copy(readable = false)))
            assertNull(waiting.resume)
            assertEquals(3, waiting.lastRead?.page)
            assertEquals(entry, history.plan(card.copy(members = chapters.take(2))).resume)
        } finally {
            state.close()
        }
    }

    @Test fun chapterPreloadTraversesBothEdgesAndReusesVerifiedBytes() = runBlocking {
        for (tv in listOf(false, true)) for ((start, expected) in listOf(
            (0 to 19) to listOf(0 to 20, 0 to 18, 1 to 1, 1 to 2),
            (0 to 20) to listOf(1 to 1, 0 to 19, 1 to 2, 1 to 3),
            (1 to 1) to listOf(1 to 2, 0 to 20, 1 to 3, 1 to 4),
        )) {
            val desktop = StripDesktop(listOf(100, 100), pages = 20, strip = false)
            val entry = ReadingStart("series", desktop.members[start.first], start.second)
            val reader = Reader(desktop, entry, tv)
            val window = ReadingWindow(reader) { Viewport(100, 100, Layout.Whole) }
            try {
                val scene = window.load(reader.start())
                reader.visibleBook = scene.pos.book
                window.prepare(scene, 0)
                assertEquals(listOf(start), desktop.downloads)
                window.prepare(scene)
                assertEquals(listOf(start) + expected, desktop.downloads)
                assertEquals(1, desktop.foregroundPages)
                val neighbour = if (start.first == 0) reader.turn(scene.pos.copy(page = 20), 1)!!
                    else reader.turn(scene.pos, -1)!!
                val next = window.load(neighbour)
                assertEquals(expected.first { it.first != start.first }, desktop.members.indexOf(next.pos.book.member) to next.pos.page)
                assertEquals(1, desktop.foregroundPages)
                assertEquals(listOf(1 - start.first), desktop.checks)
                assertEquals(1, window.chapter(desktop.members.first()).page)
            } finally {
                window.close()
            }
            assertTrue(desktop.sessions.isEmpty())
        }
    }

    @Test fun phoneKeepsNearestChaptersWhenCompressedPagesExceedBudget() = runBlocking {
        val budget = minOf(32L shl 20, Runtime.getRuntime().maxMemory() / 8)
        val priority = listOf(1, 2, 0, 3, 4)
        for ((fraction, capacity) in listOf(.22 to 4, .30 to 3, .36 to 2)) {
            val desktop = StripDesktop(List(5) { 100 }, strip = false)
            val remote = object : ViewerRemote by desktop {
                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    val png = desktop.fetch(path, body)
                    return png.copy(bytes = png.bytes.copyOf((budget * fraction).toInt()))
                }
            }
            val reader = Reader(remote, ReadingStart("series", desktop.members[1]))
            val window = ReadingWindow(reader) { Viewport(100, 100, Layout.Whole) }
            try {
                val scene = window.load(reader.start())
                reader.visibleBook = scene.pos.book
                window.prepare(scene)
                assertEquals(priority, desktop.downloads.map { it.first })
                assertSame(scene.tiles.single().picture, window.load(scene.pos).tiles.single().picture)
                for (index in priority.take(capacity).drop(1)) {
                    window.load(window.chapter(desktop.members[index]))
                    assertEquals("capacity=$capacity chapter=$index", 1, desktop.foregroundPages)
                }
                assertEquals(2, desktop.checks.first())
                window.load(window.chapter(desktop.members[priority[capacity]]))
                assertEquals(2, desktop.foregroundPages)
            } finally {
                window.close()
            }
        }
    }

    @Test fun extendedPreloadReleasesDistantChaptersAndChecksTheirVersions() = runBlocking {
        for (tv in listOf(false, true)) {
            val desktop = StripDesktop(List(13) { 100 }) { it != 5 }
            val reader = Reader(desktop, ReadingStart("series", desktop.members[2]), tv)
            val window = ReadingWindow(reader) { Viewport(100, 100, Layout.Strip) }
            try {
                val scene = window.load(reader.start())
                window.prepare(scene, 8)
                assertEquals(listOf(2, 3, 1, 4, 6, 7, 8, 9, 10, 11), desktop.downloads.map { it.first })
                assertEquals(listOf(1, 2, 3), desktop.sessions.values.sorted())
                val fourth = window.chapter(desktop.members[4])
                desktop.replaced = 4
                val stale = runCatching { window.load(fourth) }.exceptionOrNull()
                assertEquals("updated", (stale as? ViewerFailure)?.code)
                desktop.replaced = -1
                assertEquals("image-4", window.load(fourth).tiles.single().picture.imageId)
                assertTrue(4 in desktop.checks)
                assertEquals(1, desktop.foregroundPages)
            } finally {
                window.close()
            }
            assertTrue(desktop.sessions.isEmpty())
        }
    }

    @Test fun cancelledDistantPreloadKeepsBothNeighboursAndProtectsNewRequests() = runBlocking {
        for (tv in listOf(false, true)) for (takeOver in listOf(false, true)) withTimeout(5000) {
            val desktop = StripDesktop(List(5) { 100 }, strip = false)
            val fetching = CompletableDeferred<String>()
            val lateReply = CompletableDeferred<Unit>()
            val checking = CompletableDeferred<String>()
            val allowCheck = CompletableDeferred<Unit>()
            val remote = object : ViewerRemote by desktop {
                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    val request = JSONObject(body)
                    val session = request.getString("session")
                    if (request.getBoolean("prefetch") && desktop.sessions[session] == 3 && fetching.complete(session)) {
                        if (!takeOver) awaitCancellation()
                        withContext(NonCancellable) { lateReply.await() }
                    }
                    return desktop.fetch(path, body)
                }

                override suspend fun post(path: String, body: String): String {
                    if (takeOver && path == "check") {
                        checking.complete(JSONObject(body).getString("session"))
                        allowCheck.await()
                    }
                    return desktop.post(path, body)
                }
            }
            val start = ReadingStart("series", desktop.members[1])
            val state = ReaderState(this, remote, prefs, start, tv) {}
            try {
                state.resume()
                state.resize(IntSize(100, 100))
                while (state.scene == null) delay(5)
                state.shown(state.scene!!)
                val distant = fetching.await()
                val original = state.scene!!.pos.book
                assertEquals(listOf(0, 1, 2, 3), desktop.sessions.values.sorted())
                state.setPrefetchAhead(0)
                if (takeOver) {
                    // This foreground request now owns the very session a
                    // late, cancelled prefetch would otherwise retire.
                    state.chapter(desktop.members[3])
                    assertEquals(distant, checking.await())
                    lateReply.complete(Unit)
                    yield()
                    allowCheck.complete(Unit)
                    while (state.index != 3 && state.problem == null) delay(5)
                    assertNull(state.problem)
                    assertEquals(distant, state.scene!!.pos.book.data.session)
                } else {
                    while (distant in desktop.sessions) delay(5)
                    assertEquals(listOf(0, 1, 2), desktop.sessions.values.sorted())
                    state.step(1)
                    while (state.index != 2) delay(5)
                    state.shown(state.scene!!)
                    state.setPrefetchAhead(1)
                    while (desktop.sessions.values.sorted() != listOf(1, 2, 3)) delay(5)
                    state.step(-1)
                    while (state.index != 1) delay(5)
                    assertSame(original, state.scene!!.pos.book)
                    assertEquals(1, desktop.foregroundPages)
                }
                assertTrue(desktop.sessions.size <= 3)
            } finally {
                lateReply.complete(Unit)
                allowCheck.complete(Unit)
                state.close()
            }
            assertTrue(desktop.sessions.isEmpty())
        }
    }

    @Test fun reversingMultiChapterScrollRetiresAbandonedSessions() = runBlocking {
        for (direction in listOf(1, -1)) withTimeout(3000) {
            val desktop = StripDesktop(listOf(500, 50, 50, 50, 500))
            val first = if (direction > 0) 0 else 4
            val distance = if (direction > 0) 650f else -250f
            val waiting = CompletableDeferred<Unit>()
            val remote = object : ViewerRemote by desktop {
                override suspend fun post(path: String, body: String): String {
                    if (path == "open" && JSONObject(body).getString("bookId") == desktop.members[4 - first].bookId) {
                        waiting.complete(Unit)
                        awaitCancellation()
                    }
                    return desktop.post(path, body)
                }
            }
            val start = ReadingStart("series", desktop.members[first], 1, "image-$first", .1f)
            val state = ReaderState(this, remote, prefs, start, false, prefetchAhead = 0) {}
            try {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                val original = state.scene
                state.beginGesture()
                state.scroll(distance)
                waiting.await()
                assertEquals(4, desktop.sessions.size)
                state.scroll(-distance)
                while (desktop.sessions.size > 3) delay(5)
                assertSame(original, state.scene)
                assertTrue(first in desktop.sessions.values)
                assertTrue(first + direction in desktop.sessions.values)
                assertNull(state.problem)
            } finally {
                state.close()
            }
            assertTrue(desktop.sessions.isEmpty())
        }
    }

    @Test fun openingAShortFinalChapterAndScrollingBackKeepsTheActualDistance() = runBlocking {
        for (tv in listOf(false, true)) {
            val desktop = StripDesktop(listOf(200, 25))
            val reader = Reader(desktop, ReadingStart("series", desktop.members.last()), tv)
            val window = ReadingWindow(reader) { Viewport(100, 100, Layout.Strip) }
            try {
                val start = window.load(reader.start())
                val one = window.scroll(start, -1)
                assertEquals(199, one.offset)
                assertEquals(1, one.tiles.last().slice.top)
                val two = window.scroll(one, -1)
                assertEquals(198, two.offset)
                assertEquals(2, two.tiles.last().slice.top)
                assertEquals(198, window.scroll(two, 80).offset)
                assertEquals(118, window.scroll(two, -80).offset)
            } finally {
                window.close()
            }
        }
    }

    @Test fun shortFinalChapterAtScreenBottomIsTheEndOfTheSeries() = runBlocking {
        for (tv in listOf(false, true)) withTimeout(3000) {
            val desktop = StripDesktop(listOf(200, 25))
            val state = ReaderState(this, desktop, prefs, ReadingStart("series", desktop.members.first()), tv) {}
            try {
                state.resume()
                state.resize(IntSize(100, 100))
                while (state.scene == null) yield()
                for (offset in listOf(80, 125)) {
                    state.step(1)
                    while (state.scene?.offset != offset) yield()
                }
                assertEquals(0, state.index)
                assertEquals(desktop.members.last(), state.scene!!.tiles.last().slice.pos.book.member)
                state.step(1)
                while (state.notice.isEmpty()) yield()
                assertEquals("已读完", state.notice)
            } finally {
                state.close()
            }
        }
    }

    @Test fun tvStepsThroughShortChaptersAtTheirActualHeight() = runBlocking {
        val desktop = StripDesktop(listOf(140, 55, 100))
        val reader = Reader(desktop, ReadingStart("series", desktop.members.first()), tv = true)
        val window = ReadingWindow(reader) { Viewport(100, 100, Layout.Strip) }
        try {
            val first = window.scroll(window.load(reader.start()), 80)
            val tail = window.scroll(first, 80)
            assertEquals(20, tail.offset)
            assertEquals(desktop.members.drop(1), tail.tiles.map { it.slice.pos.book.member })
            assertEquals(35, tail.tiles.last().slice.top)
            val next = window.scroll(tail, 80)
            assertEquals(desktop.members.last(), next.pos.book.member)
            assertTrue(next.strip)
            assertEquals(0, next.offset)
            assertEquals(115, window.scroll(next, -80).offset)
        } finally {
            window.close()
        }
    }

    private suspend fun ReaderState.flingBy(pixels: Float) {
        val moved = CompletableDeferred<Float>()
        fling(pixels, object : FlingBehavior {
            override suspend fun ScrollScope.performFling(initialVelocity: Float): Float {
                moved.complete(scrollBy(initialVelocity))
                return 0f
            }
        })
        assertEquals(pixels, moved.await(), .01f)
    }

    @Test fun flingCrossesUnpreparedPagesInBothDirections() = runBlocking {
        data class Trip(val height: Int, val drag: Float, val fling: Float, val page: Int = 1, val offset: Int = 50)
        val trips = listOf(
            Trip(100, 0f, 250f), Trip(100, 0f, -250f),
            Trip(130, 140f, 170f), Trip(130, -110f, -230f),
            // Only ten pixels of the previous chapter are visible.
            Trip(130, -110f, -30f, page = 2, offset = 120),
        )
        for (trip in trips) withTimeout(3000) {
            val desktop = StripDesktop(List(2) { trip.height }, pages = 2)
            val origin = if (trip.fling > 0) 0 else 1
            val start = ReadingStart("series", desktop.members[origin], page = origin + 1)
            val remote = object : ViewerRemote by desktop {
                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    // Hold the unprepared page until the seam has been crossed.
                    if (desktop.sessions.size == 1 && JSONObject(body).getInt("page") != start.page) awaitCancellation()
                    return desktop.fetch(path, body)
                }
            }
            val state = ReaderState(this, remote, prefs, start, false, prefetchAhead = 0) {}
            try {
                state.resume()
                state.resize(IntSize(100, 100))
                while (state.scene == null) yield()
                val original = state.scene
                state.beginGesture()
                if (trip.drag != 0f) {
                    state.scroll(trip.drag)
                    assertEquals(2 - origin, state.placeholder?.page)
                }
                state.flingBy(trip.fling)
                assertTrue(state.highRefreshRequested)
                while (state.scene === original && state.problem == null) yield()
                assertNull(state.problem)
                assertEquals(1 - origin, state.index)
                assertEquals(trip.page, state.scene!!.pos.page)
                assertEquals(trip.offset, state.scene!!.offset)
            } finally {
                state.close()
            }
        }
    }

    @Test fun shortChaptersKeepFlingDistanceAndFillTheFinalScreen() = runBlocking {
        for (tv in listOf(false, true)) withTimeout(5000) {
            val desktop = StripDesktop(List(9) { 100 } + 70)
            val marks = mutableListOf<ReadingProgress>()
            val state = ReaderState(this, desktop, prefs, ReadingStart("series", desktop.members.first()), tv,
                onProgress = marks::add)
            suspend fun at(line: Int) {
                while (state.scene == null || state.index * 100 + state.scene!!.offset != line) {
                    assertNull(state.problem)
                    delay(5)
                }
                val frame = state.scene!!
                assertEquals(-frame.offset, frame.tiles.first().slice.top)
                for ((a, b) in frame.tiles.zipWithNext()) assertEquals(a.slice.bottom, b.slice.top)
                assertTrue(frame.tiles.last().slice.bottom >= frame.view.height)
                state.shown(frame)
                state.flush()
                assertEquals(frame.pos.book.member.bookId, marks.last().bookId)
            }
            suspend fun fling(pixels: Float) {
                state.beginGesture()
                state.flingBy(pixels)
            }
            try {
                state.resume()
                state.resize(IntSize(100, 250))
                at(0)
                while (desktop.downloads.size < 6) delay(5)
                assertEquals(listOf(1, 2, 0), marks.map { mark -> desktop.members.indexOfFirst { it.bookId == mark.bookId } })
                if (tv) {
                    for (line in listOf(200, 400, 600, 720)) {
                        state.step(1)
                        at(line)
                    }
                    state.step(-1)
                    at(520)
                } else {
                    fling(450f)
                    at(450)
                    fling(-345f)
                    at(105)
                    fling(900f)
                    at(720)
                    fling(-720f)
                    at(0)
                }
            } finally {
                state.close()
            }
            assertTrue(desktop.sessions.isEmpty())
        }
    }

    @Test fun reversingAcrossASlowChapterDoesNotWaitForTheOffscreenRequest() = runBlocking {
        for (direction in listOf(-1, 1)) for (delayOpen in listOf(false, true)) withTimeout(3000) {
            val desktop = StripDesktop(List(3) { 500 })
            val waiting = CompletableDeferred<Unit>()
            val remote = object : ViewerRemote by desktop {
                override suspend fun post(path: String, body: String): String {
                    if (delayOpen && path == "open" &&
                        JSONObject(body).getString("bookId") == desktop.members[1 + direction].bookId) {
                        waiting.complete(Unit)
                        awaitCancellation()
                    }
                    return desktop.post(path, body)
                }

                override suspend fun fetch(path: String, body: String): ViewerBytes {
                    if (desktop.sessions[JSONObject(body).getString("session")] == 1 + direction) {
                        waiting.complete(Unit)
                        awaitCancellation()
                    }
                    return desktop.fetch(path, body)
                }
            }
            val start = ReadingStart("series", desktop.members[1], 1, "image-1", .1f)
            val state = ReaderState(this, remote, prefs, start, false, prefetchAhead = 0) {}
            try {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null) delay(5)
                state.beginGesture()
                state.scroll(direction * 100f)
                waiting.await()
                state.scroll(direction * -120f)
                while (state.scene!!.offset != 50 - direction * 20) delay(5)
                assertEquals(1, state.index)
                assertEquals(1, desktop.foregroundPages)
                assertNull(state.problem)
            } finally {
                state.close()
            }
        }
    }

    @Test fun activeStripChaptersSurviveAssemblyAndAdjacentPrefetch() = runBlocking {
        for (height in listOf(200, 150)) {
            val desktop = StripDesktop(listOf(50, 50, 50, 100) + List(12) { 100 })
            val start = ReadingStart("seasons", desktop.members.first())
            val state = ReaderState(this, desktop, prefs, start, true) {}
            try {
                state.resume()
                state.resize(IntSize(100, height))
                withTimeout(5000) {
                    while (state.scene == null && state.problem == null) delay(10)
                    assertNull(state.problem)
                    assertEquals(if (height == 200) 4 else 3, state.scene!!.tiles.size)
                    state.shown(state.scene!!)
                    desktop.prefetched.await()
                    repeat(6) {
                        val before = state.scene
                        state.step(1)
                        while (before === state.scene && state.problem == null) delay(10)
                        assertNull(state.problem)
                        state.shown(state.scene!!)
                    }
                    assertTrue(desktop.sessions.size <= state.scene!!.tiles.size + 3)
                    val before = state.scene
                    state.step(-1)
                    while (before === state.scene && state.problem == null) delay(10)
                    assertNull(state.problem)
                }
            } finally {
                state.close()
            }
            assertTrue(desktop.sessions.isEmpty())
        }
    }

    @Test fun shortStripEndsBeforeAnOfflineChapter() = runBlocking {
        val desktop = StripDesktop(listOf(100, 500))
        var offline = true
        val remote = object : ViewerRemote by desktop {
            override suspend fun post(path: String, body: String): String {
                if (offline && path == "open" && JSONObject(body).getString("bookId") == desktop.members.last().bookId)
                    throw ViewerFailure("offline", "连接已断开")
                return desktop.post(path, body)
            }
        }
        val state = ReaderState(this, remote, prefs, ReadingStart("s", desktop.members.first()), true) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null && state.problem == null) delay(5)
                assertEquals(desktop.members.first(), state.scene?.pos?.book?.member)
                val original = state.scene
                state.step(1)
                while (state.chapterIssue == null) delay(5)
                assertNull(state.problem)
                assertEquals(desktop.members.first(), state.page?.book?.member)
                assertSame(original, state.scene)
                offline = false
                state.retryChapter()
                while (state.scene === original) delay(5)
                assertNull(state.chapterIssue)
                assertEquals(desktop.members.last(), state.page?.book?.member)
            }
        } finally {
            state.close()
        }
    }

    @Test fun shortStripPageRemainsReadableWhenTheNextPageIsOffline() = runBlocking {
        val desktop = StripDesktop(listOf(100), pages = 3).apply { failure = "offline" }
        val state = ReaderState(this, desktop, prefs, ReadingStart("", desktop.members.first()), true) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(100, 400))
                while (state.scene == null && state.problem == null) delay(5)
                assertEquals(1, state.scene?.pos?.page)
                assertEquals(2, state.scene?.blocked?.page)
                state.step(1)
                while (state.problem == null) delay(5)
                assertEquals(2, state.page?.page)
                state.step(-1)
                while (state.placeholder != null) delay(5)
                assertNull(state.problem)
                assertEquals(1, state.page?.page)
            }
        } finally {
            state.close()
        }
    }

    @Test fun oneStepPastAnAlreadyVisibleStripTailShowsTheFailedPage() = runBlocking {
        for (tv in listOf(false, true)) {
            val desktop = StripDesktop(listOf(1000), pages = 3).apply { failure = "bad_page" }
            val start = ReadingStart("seasons", desktop.members.first(), 1, "image-0", .6f)
            val state = ReaderState(this, desktop, prefs, start, tv) {}
            try {
                withTimeout(3000) {
                    state.resume()
                    state.resize(IntSize(100, 400))
                    while (state.scene == null && state.problem == null) delay(5)
                    val before = state.scene!!
                    assertEquals(600, before.offset)
                    if (tv) state.step(1) else {
                        state.beginGesture()
                        state.scroll(40f)
                    }
                    while (state.scene === before && state.problem == null) delay(5)
                    assertEquals("bad_page", state.problem?.code)
                    assertEquals(2, state.page?.page)
                }
            } finally {
                state.close()
            }
        }
    }

    @Test fun stripReadsTheEntireTailBeforeRetryingOrTurningPastABadPage() = runBlocking {
        for (tv in listOf(false, true)) {
            for (outcome in listOf("turn", "last", "retry", "busy", "offline")) {
                val temporary = outcome == "busy" || outcome == "offline"
                val desktop = StripDesktop(listOf(1000), if (outcome == "last") 2 else 3)
                desktop.failure = if (temporary) outcome else "bad_page"
                val start = ReadingStart("seasons", desktop.members.first())
                val state = ReaderState(this, desktop, prefs, start, tv) {}
                suspend fun advance() {
                    val before = state.scene
                    if (tv) state.step(1) else {
                        state.beginGesture()
                        state.scroll(320f)
                    }
                    while (before === state.scene && state.problem == null) delay(10)
                }
                try {
                    state.resume()
                    state.resize(IntSize(100, 400))
                    withTimeout(3000) {
                        while (state.scene == null) delay(10)
                        advance()
                        assertEquals(320, state.scene!!.offset)
                        advance()
                        if (temporary) {
                            assertEquals(outcome, state.problem?.code)
                            assertEquals(320, state.scene!!.offset)
                            desktop.failure = null
                            state.pause()
                            state.resume()
                            state.retry()
                            while (state.scene!!.offset == 320 && state.problem == null) delay(10)
                            assertNull(state.problem)
                            assertEquals(2, state.scene!!.tiles.last().slice.pos.page)
                        } else {
                            assertNull(state.problem)
                            val tail = state.scene!!
                            assertEquals(1, tail.pos.page)
                            assertTrue(tail.offset in 600..720)
                            assertTrue(tail.tiles.last().slice.bottom <= 400)
                            advance()
                            assertEquals("bad_page", state.problem?.code)
                            if (outcome == "retry") {
                                desktop.failure = null
                                state.retry()
                            } else state.step(1)
                            if (outcome == "last") {
                                assertEquals("bad_page", state.problem?.code)
                                assertEquals("已到末页", state.notice)
                                assertEquals(1, state.scene!!.pos.page)
                                state.step(-1)
                                while (tail === state.scene && state.problem == null) delay(10)
                                assertEquals(600, state.scene!!.offset)
                            } else {
                                while (tail === state.scene && state.problem == null) delay(10)
                                assertEquals(if (outcome == "retry") 2 else 3, state.scene!!.pos.page)
                            }
                            assertNull(state.problem)
                        }
                    }
                } finally {
                    state.close()
                }
            }
        }
    }

    private class StripDesktop(
        private val heights: List<Int>, private val pages: Int = 1, private val strip: Boolean = true,
        readable: (Int) -> Boolean = { true },
    ) : ViewerRemote {
        var failure: String? = null
        var replaced = -1
        var replaceImage = false
        private fun version(index: Int) = if (index == replaced) "new" else "v"
        val members = heights.indices.map { Member("chapter-$it", "id-$it", readable = readable(it)) }
        val sessions = mutableMapOf<String, Int>()
        val downloads = mutableListOf<Pair<Int, Int>>()
        var foregroundPages = 0
        val checks = mutableListOf<Int>()
        val prefetched = CompletableDeferred<Unit>()
        private var sequence = 0
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "current", false)
        override val cacheDir: File get() = error("正文不可写入磁盘")

        private fun chapter(request: JSONObject): Int {
            val index = sessions[request.getString("session")] ?: throw ViewerFailure("expired", "会话已关闭")
            if (request.getString("packageVersion") != version(index)) throw ViewerFailure("updated", "漫画已更新")
            return index
        }

        override suspend fun post(path: String, body: String): String {
            val request = JSONObject(body)
            when (path) {
                "open" -> {
                    val index = members.indexOfFirst { it.bookId == request.getString("bookId") }
                    val id = "session-${++sequence}"
                    sessions[id] = index
                    return Json.encodeToString(Session(id, version(index), 1, members, pages, strip, List(pages) { PageSize(100, heights[index], 1) }))
                }
                "check" -> checks += chapter(request)
                "close" -> sessions.remove(request.getString("session"))
                else -> error(path)
            }
            return body
        }

        override suspend fun fetch(path: String, body: String): ViewerBytes {
            val request = JSONObject(body)
            val index = chapter(request)
            if (request.getInt("page") == 2) failure?.let { throw ViewerFailure(it, it) }
            downloads += index to request.getInt("page")
            if (request.getBoolean("prefetch")) prefetched.complete(Unit) else foregroundPages++
            val bitmap = Bitmap.createBitmap(100, heights[index], Bitmap.Config.ARGB_8888)
            val buffer = ByteArrayOutputStream()
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, buffer)
            val image = if (replaceImage && index == replaced) "new-$index" else "image-$index"
            return ViewerBytes(buffer.toByteArray(), version(index), image, request.getString("operation"), "image/png")
        }
    }

    private inner class Desktop(
        private val total: Int = 1, private val rejectPrefetch: Boolean = false, private val shortLast: Boolean = false,
        private val stripHeight: Int = 1000, private val partial: Boolean = false,
    ) : ViewerRemote {
        val opened = mutableListOf<String>()
        val downloaded = mutableListOf<String>()
        val pages get() = downloaded.size
        val ready = CompletableDeferred<Unit>()
        val prepared = CompletableDeferred<Unit>()
        val checking = CompletableDeferred<Unit>()
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "current", false)
        override val cacheDir: File get() = error("正文不可写入磁盘")
        override suspend fun post(path: String, body: String): String {
            if (path == "check") {
                checking.complete(Unit)
                yield()
                if (prepared.isCompleted) throw ViewerFailure("expired", "会话已过期")
                if (partial) return JSONObject(body).put("size",
                    JSONObject().put("width", 100).put("height", 100).put("parts", 1)).toString()
            }
            if (path != "open") return body
            val id = JSONObject(body).getString("bookId")
            opened += id
            yield()
            val strip = id != "fall"
            val sizes = List(total) {
                if (partial && it >= total / 2) null
                else if (strip && !(shortLast && it == total - 1)) PageSize(100, stripHeight, 2) else PageSize(100, 100, 1)
            }
            return Json.encodeToString(Session(id, "v", 1, chapters, total, strip, sizes))
        }

        override suspend fun fetch(path: String, body: String): ViewerBytes {
            val request = JSONObject(body)
            downloaded += request.getString("session")
            yield()
            if (request.getBoolean("prefetch")) {
                ready.await()
                prepared.complete(Unit)
                if (rejectPrefetch) throw ViewerFailure("unavailable", "下一章未入库")
            }
            val id = request.getString("session")
            val short = id == "fall" || shortLast && request.getInt("page") == total
            val bitmap = Bitmap.createBitmap(100, if (short) 100 else stripHeight / 2, Bitmap.Config.ARGB_8888)
            val buffer = ByteArrayOutputStream()
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, buffer)
            return ViewerBytes(buffer.toByteArray(), "v", id, request.getString("operation"), "image/png")
        }
    }
}
