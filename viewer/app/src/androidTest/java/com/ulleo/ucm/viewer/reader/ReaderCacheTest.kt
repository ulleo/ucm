package com.ulleo.ucm.viewer.reader

import android.graphics.Bitmap
import androidx.compose.ui.unit.IntSize
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingStart
import java.io.ByteArrayOutputStream
import java.io.File
import kotlinx.coroutines.*
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class ReaderCacheTest {
    private val prefs = InstrumentationRegistry.getInstrumentation().context.getSharedPreferences("reader-cache-test", 0)
    private val entry = ReadingStart("", Member("book", "path", readable = true), page = 3)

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

    private inner class Desktop(private val failure: String?) : ViewerRemote {
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "current", false)
        override val cacheDir: File get() = error("正文不可写入磁盘")
        val calls = mutableListOf<Call>()
        var holdNext = false
        val pending = CompletableDeferred<Call>()
        val reply = CompletableDeferred<String?>()
        private val png = ByteArrayOutputStream().apply {
            val bitmap = Bitmap.createBitmap(100, 160, Bitmap.Config.ARGB_8888)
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
                    8, false, List(8) { PageSize(100, 160, 1) }))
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
