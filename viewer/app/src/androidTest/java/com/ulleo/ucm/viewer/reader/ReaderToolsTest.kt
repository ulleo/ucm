package com.ulleo.ucm.viewer.reader

import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Rect
import android.os.SystemClock
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.PixelCopy
import android.view.WindowManager
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.requiredHeight
import androidx.compose.runtime.BroadcastFrameClock
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingProgress
import com.ulleo.ucm.viewer.shelf.ReadingStart
import com.ulleo.ucm.viewer.shelf.registration
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.concurrent.CompletableFuture
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.*
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class ReaderToolsTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val ui = test.uiAutomation
    private val member = Member("item", "path", "合成测试", readable = true)
    private val image = ByteArrayOutputStream().apply {
        val stripes = intArrayOf(Color.RED, Color.GREEN, Color.BLUE)
        val pixels = IntArray(300 * 100) { stripes[it % 300 / 100] }
        Bitmap.createBitmap(pixels, 300, 100, Bitmap.Config.ARGB_8888).compress(Bitmap.CompressFormat.PNG, 100, this)
    }.toByteArray()
    private val desktop = object : ViewerRemote {
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "epoch", false)
        override val cacheDir: File get() = error("正文不应写盘")
        override suspend fun post(path: String, body: String) = when (path) {
            "open" -> Json.encodeToString(Session("s", "v", 1, listOf(member), 3, false,
                List(3) { PageSize(300, 100, 1) }))
            "check" -> body
            "close" -> "{}"
            else -> error(path)
        }
        override suspend fun fetch(path: String, body: String): ViewerBytes {
            val request = JSONObject(body)
            return ViewerBytes(image, "v", request.getString("page"), request.getString("operation"), "image/png")
        }
    }

    private fun find(name: String, root: AccessibilityNodeInfo? = ui.rootInActiveWindow): AccessibilityNodeInfo? {
        if (root == null || !root.refresh()) return null
        if (root.text?.toString() == name || root.contentDescription?.toString() == name) return root
        return (0 until root.childCount).firstNotNullOfOrNull { find(name, root.getChild(it)) }
    }

    private fun await(name: String, focused: Boolean = false): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + 5000
        while (SystemClock.uptimeMillis() < deadline) {
            find(name)?.let { node ->
                if (!focused || generateSequence(node) { it.parent }.any { it.isFocused }) return node
            }
            SystemClock.sleep(50)
        }
        error(if (focused) "焦点未到达 $name" else "未显示 $name")
    }

    private fun click(name: String) {
        val label = await(name)
        val control = if (label.isClickable) label else label.parent
        assertTrue(name, control.performAction(AccessibilityNodeInfo.ACTION_CLICK))
    }

    private fun inReader(
        remote: ViewerRemote = desktop, tv: Boolean = false, total: Int = 3, short: Boolean = false,
        onProgress: (ReadingProgress) -> Unit = {}, onBack: () -> Unit = {}, verify: (MainActivity) -> Unit,
    ) {
        val intent = Intent(test.targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        val wasInTouchMode = activity.window.decorView.isInTouchMode
        val prefs = test.context.getSharedPreferences("reader-tools-test", 0)
        prefs.edit().clear().apply()
        val prefetch = mutableIntStateOf(3)
        val context = object : ContextWrapper(activity) {
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        try {
            // Dispatching keys directly bypasses Android's switch to D-pad focus.
            if (tv) test.setInTouchMode(false)
            test.runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalContext provides context) {
                        // The host connection form can still be dismissing its IME.
                        val bounds = if (short) Modifier.requiredHeight(210.dp) else Modifier
                        Box(bounds.consumeWindowInsets(WindowInsets.ime)) {
                            ViewerTheme(tv) {
                                ReaderScreen(remote, tv, ReadingStart("", member), onProgress, onBack,
                                    prefetchAhead = prefetch.intValue, selectPrefetch = { prefetch.intValue = it })
                            }
                        }
                    }
                }
            }
            await("1 / $total")
            verify(activity)
        } finally {
            if (tv) test.setInTouchMode(wasInTouchMode)
            test.runOnMainSync { activity.finish() }
        }
    }

    @Test fun zoomedPagePansBeforeAnOutwardSwipeTurnsInEitherDirection() = inReader { activity ->
        val view = activity.window.decorView
        fun gesture(start: Float, end: Float = start) {
            val down = SystemClock.uptimeMillis()
            fun send(action: Int, x: Float) {
                val event = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, view.width * x, view.height / 2f, 0)
                test.sendPointerSync(event)
                event.recycle()
            }
            send(MotionEvent.ACTION_DOWN, start)
            if (start != end) for (i in 1..8) {
                SystemClock.sleep(32)
                send(MotionEvent.ACTION_MOVE, start + (end - start) * i / 8)
            }
            send(MotionEvent.ACTION_UP, end)
        }
        for (forward in listOf(true, false)) {
            gesture(.5f)
            gesture(.5f)
            val start = if (forward) .88f else .12f
            gesture(start, 1 - start)
            ui.waitForIdle(200, 3000)
            val pixel = Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
            val result = CompletableFuture<Int>()
            val x = view.width / 2
            val y = view.height / 2
            PixelCopy.request(activity.window, Rect(x, y, x + 1, y + 1), pixel, { result.complete(it) }, view.handler)
            assertEquals(PixelCopy.SUCCESS, result.get(3, TimeUnit.SECONDS))
            assertEquals(if (forward) Color.BLUE else Color.RED, pixel.getPixel(0, 0))
            await(if (forward) "1 / 3" else "2 / 3")
            gesture(start, 1 - start)
            await(if (forward) "2 / 3" else "1 / 3")
        }
    }

    private fun slowSecondPage(ready: CompletableDeferred<Unit>) = object : ViewerRemote by desktop {
        override suspend fun fetch(path: String, body: String): ViewerBytes {
            if (JSONObject(body).getInt("page") == 2) ready.await()
            return desktop.fetch(path, body)
        }
    }

    private fun MainActivity.remoteKey(code: Int, action: Int? = null) {
        val actions = if (action == null) listOf(KeyEvent.ACTION_DOWN, KeyEvent.ACTION_UP) else listOf(action)
        for (event in actions) test.runOnMainSync { window.superDispatchKeyEvent(KeyEvent(event, code)) }
    }

    private fun MainActivity.openTools() {
        remoteKey(KeyEvent.KEYCODE_DPAD_CENTER)
        await("阅读进度", focused = true)
    }

    private fun MainActivity.confirm() {
        remoteKey(KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle(150, 2000)
        assertNull(find("阅读进度"))
    }

    @Test fun phoneToolbarsBlockTapsThroughTheirLabelsAndEmptySpace() {
        val next = member.copy(bookId = "next", pathId = "next", title = "下一本")
        inReader(book(3, listOf(member, next))) { activity ->
            fun bounds(name: String) = Rect().also { await(name).getBoundsInScreen(it) }
            fun tap(x: Float, y: Float) {
                val now = SystemClock.uptimeMillis()
                for (action in listOf(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP)) {
                    val e = MotionEvent.obtain(now, SystemClock.uptimeMillis(), action, x, y, 0)
                    try { test.sendPointerSync(e) } finally { e.recycle() }
                }
                SystemClock.sleep(android.view.ViewConfiguration.getDoubleTapTimeout() + 100L)
            }
            activity.remoteKey(KeyEvent.KEYCODE_MENU)
            val title = bounds(member.title)
            val page = bounds("1 / 3")
            val nextButton = bounds("下一章")
            tap(title.exactCenterX(), title.exactCenterY())
            assertNotNull(find("阅读进度"))
            click("阅读设置")
            await("关闭设置")
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            await("阅读进度")
            assertNull(find("关闭设置"))
            assertNotNull(find("1 / 3"))
            tap(page.exactCenterX(), page.exactCenterY())
            assertNotNull(find("阅读进度"))
            if (page.top > bounds("阅读进度").bottom) {
                tap((nextButton.right + page.left) / 2f, page.exactCenterY())
                assertNotNull(find("阅读进度"))
            }
            tap(nextButton.exactCenterX(), nextButton.exactCenterY())
            await(next.title)
            assertNotNull(find("阅读进度"))
            val view = activity.window.decorView
            tap(view.width * .9f, view.height * .5f)
            assertNull(find("阅读进度"))
            assertNotNull(find("1 / 3"))
        }
    }

    @Test fun televisionSliderPreviewsCancelsAndJumpsPastPendingPages() {
        val ready = CompletableDeferred<Unit>()
        val history = CopyOnWriteArrayList<Int>()
        inReader(slowSecondPage(ready), tv = true, onProgress = { history += it.page }) { activity ->
            activity.openTools()
            assertNull(find("音量键翻页"))
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_LEFT)
            await("第 1 页")
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("第 2 页")
            assertEquals(listOf(1), history)
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            ui.waitForIdle(150, 2000)
            assertNull(find("阅读进度"))
            activity.openTools()
            await("1 / 3")
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            activity.confirm()
            await("2 / 3")
            await("第 2 页")
            // After the delayed indicator appears, the verified page is still visible behind it.
            val view = activity.window.decorView
            val pixel = Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
            val result = CompletableFuture<Int>()
            val x = view.width / 4
            val y = view.height / 2
            PixelCopy.request(activity.window, Rect(x, y, x + 1, y + 1), pixel, { result.complete(it) }, view.handler)
            assertEquals(PixelCopy.SUCCESS, result.get(3, TimeUnit.SECONDS))
            assertEquals(Color.RED, pixel.getPixel(0, 0))
            assertEquals(listOf(1), history)
            activity.openTools()
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("第 3 页")
            activity.confirm()
            await("3 / 3")
            ready.complete(Unit)
            ui.waitForIdle(250, 3000)
            assertNotNull(find("3 / 3"))
            assertEquals(listOf(1, 3), history)
        }
    }

    @Test fun failedPageReplacesThePictureAndStillAcceptsPageTurns() {
        val broken = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                if (JSONObject(body).getInt("page") == 2) throw ViewerFailure("bad_page", "合成坏页")
                return desktop.fetch(path, body)
            }
        }
        for (tv in listOf(false, true)) {
            val history = CopyOnWriteArrayList<Int>()
            inReader(broken, tv, onProgress = { history += it.page }) { activity ->
                val view = activity.window.decorView
                fun next() {
                    if (tv) return activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
                    val down = SystemClock.uptimeMillis()
                    for (action in listOf(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP)) {
                        val event = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action,
                            view.width * .88f, view.height / 2f, 0)
                        test.sendPointerSync(event)
                        event.recycle()
                    }
                }
                next()
                await("合成坏页")
                await("2 / 3")
                await("重试", focused = tv)
                ui.waitForIdle(150, 2000)
                val pixel = Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
                val result = CompletableFuture<Int>()
                val x = view.width / 12
                val y = view.height / 2
                PixelCopy.request(activity.window, Rect(x, y, x + 1, y + 1), pixel, { result.complete(it) }, view.handler)
                assertEquals(PixelCopy.SUCCESS, result.get(3, TimeUnit.SECONDS))
                val background = pixel.getPixel(0, 0)
                assertTrue(Color.red(background) < 40 && Color.green(background) < 50 && Color.blue(background) < 60)
                assertNull(find("跳过此页"))
                assertNull(find("返回详情"))
                assertEquals(listOf(1), history)
                next()
                await("3 / 3")
                ui.waitForIdle(200, 2000)
                assertNull(find("合成坏页"))
                assertEquals(listOf(1, 3), history)
            }
        }
    }

    @Test fun televisionPageFailureKeepsTheActivePreviewUntilBack() {
        val ready = CompletableDeferred<Unit>()
        var left = false
        inReader(slowSecondPage(ready), tv = true, onBack = { left = true }) { activity ->
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("2 / 3")
            activity.openTools()
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("第 3 页")
            ready.completeExceptionally(ViewerFailure("offline", "连接已断开"))
            await("连接已断开")
            await("阅读进度", focused = true)
            await("第 3 页")
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            await("重试", focused = true)
            assertNull(find("阅读进度"))
            assertFalse(left)
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            assertTrue(left)
        }
    }

    private fun book(
        total: Int, members: List<Member> = listOf(member), remote: ViewerRemote = desktop,
        stripBook: String? = null,
    ) = object : ViewerRemote by remote {
        override suspend fun post(path: String, body: String): String {
            if (path != "open") return desktop.post(path, body)
            val id = JSONObject(body).getString("bookId")
            return Json.encodeToString(Session(id, "v", 1, members, total,
                id == stripBook, List(total) { PageSize(300, 100, 1) }))
        }
    }

    @Test fun televisionSliderAcceleratesAndStopsOnRelease() {
        val ready = CompletableDeferred<Unit>()
        val shown = CompletableFuture<Unit>()
        inReader(book(60, remote = slowSecondPage(ready)), tv = true, total = 60,
            onProgress = { if (it.page == 2) shown.complete(Unit) }) { activity ->
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("2 / 60")
            activity.openTools()
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT, KeyEvent.ACTION_DOWN)
            await("第 3 页")
            // The first repeat advances by three pages. Some Android
            // versions only expose the target through its visible label.
            fun accelerated() = (6 until 60 step 3).firstOrNull { find("第 $it 页") != null }
            val deadline = SystemClock.uptimeMillis() + 3000
            while (accelerated() == null && SystemClock.uptimeMillis() < deadline) SystemClock.sleep(50)
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT, KeyEvent.ACTION_UP)
            ui.waitForIdle(150, 2000)
            val page = requireNotNull(accelerated())
            ready.complete(Unit)
            shown.get(3, TimeUnit.SECONDS)
            SystemClock.sleep(400)
            assertNotNull(find("第 $page 页"))
            assertNull(find("2 / 60"))
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_LEFT)
            await("第 ${page - 1} 页")
            activity.confirm()
            await("${page - 1} / 60")
        }
    }

    @Test fun televisionModesAndChapterControlsFollowFocus() {
        val first = Member("before", "before-path", "合成第一章", readable = true)
        val last = Member("other", "other-path", "合成末章", readable = true)
        inReader(book(3, listOf(first, member, last)), tv = true, short = true) { activity ->
            fun focus(code: Int, label: String) {
                activity.remoteKey(code)
                await(label, focused = true)
            }
            focus(KeyEvent.KEYCODE_MENU, "自动识别")
            await("阅读模式")
            assertNull(find("音量键翻页"))
            assertNull(find("长按音量键平滑滚动"))
            assertNull(find("刷新率"))
            assertNull(find("阅读进度"))
            focus(KeyEvent.KEYCODE_DPAD_RIGHT, "左右翻页")
            focus(KeyEvent.KEYCODE_DPAD_RIGHT, "上下连读")
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_CENTER)
            ui.waitForIdle(200, 3000)
            assertNull(find("普通页显示"))
            activity.remoteKey(KeyEvent.KEYCODE_MENU)
            ui.waitForIdle(200, 3000)
            assertNull(find("阅读设置"))
            activity.openTools()
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("第 2 页")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "下一章")
            await("1 / 3")
            await("下一章 · 合成末章")
            focus(KeyEvent.KEYCODE_DPAD_LEFT, "上一章")
            await("上一章 · 合成第一章")
            focus(KeyEvent.KEYCODE_DPAD_UP, "阅读进度")
            focus(KeyEvent.KEYCODE_DPAD_UP, "阅读设置")
            focus(KeyEvent.KEYCODE_DPAD_CENTER, "上下连读")
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            await("阅读设置", focused = true)
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "阅读进度")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "下一章")
            focus(KeyEvent.KEYCODE_MENU, "上下连读")
            focus(KeyEvent.KEYCODE_MENU, "下一章")
            activity.confirm()
            await(last.title)
            focus(KeyEvent.KEYCODE_MENU, "上下连读")
            val prefs = test.context.getSharedPreferences("reader-tools-test", 0)
            val key = "tv/test/work/target/${last.registration}"
            assertFalse(prefs.contains(key))
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_CENTER)
            assertEquals(ReadingMode.Strip.name, prefs.getString(key, null))
            activity.remoteKey(KeyEvent.KEYCODE_MENU)
            ui.waitForIdle(200, 3000)
            activity.openTools()
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "上一章")
            await("已是末章 · 上一章 · 合成测试")
            activity.confirm()
            await(member.title)
        }
    }

    @Test fun singlePageStillAllowsChaptersAndSettingsWithoutAnExtraPage() {
        val last = Member("other", "other-path", "合成末章", readable = true)
        inReader(book(1, listOf(member, last)), tv = true, total = 1) { activity ->
            activity.openTools()
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_DOWN)
            await("下一章", focused = true)
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_LEFT)
            await("下一章", focused = true)
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_UP)
            await("阅读进度", focused = true)
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_UP)
            await("阅读设置", focused = true)
        }
    }

    @Test fun settingsChangePrefetchAndDisplayWithoutReopeningTheBook() = inReader { activity ->
        activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
        await("2 / 3")
        activity.remoteKey(KeyEvent.KEYCODE_MENU)
        click("阅读设置")
        await("阅读模式")
        await("普通页显示")
        await("刷新率")
        val prefs = test.context.getSharedPreferences("reader-tools-test", 0)
        click("跟随系统")
        assertFalse(prefs.getBoolean("dynamicRefresh", true))
        click("适宽")
        click("5 + 1")
        await("后续 5 页，之前 1 页")
        click("动态高刷")
        assertTrue(prefs.getBoolean("dynamicRefresh", false))
        click("页码常显")
        click("时间常显")
        click("关闭设置")
        await("2 / 3")
        assertNull(find("当前时间"))
        test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle(200, 3000)
        assertNull(find("2 / 3"))
        activity.remoteKey(KeyEvent.KEYCODE_MENU)
        await("2 / 3")
        assertNull(find("返回"))
    }

    @Test fun televisionCanOpenSettingsOrTurnWhileRetrying() {
        val retry = CompletableDeferred<Unit>()
        val broken = object : ViewerRemote by desktop {
            var failed = false
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val payload = JSONObject(body)
                if (payload.getInt("page") == 2) {
                    if (failed) retry.await()
                    else {
                        failed = !payload.getBoolean("prefetch")
                        throw ViewerFailure("bad_page", "合成坏页")
                    }
                }
                return desktop.fetch(path, body)
            }
        }
        inReader(broken, tv = true) { activity ->
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("重试", focused = true)
            activity.remoteKey(KeyEvent.KEYCODE_MENU)
            await("自动识别", focused = true)
            activity.remoteKey(KeyEvent.KEYCODE_MENU)
            await("重试", focused = true)
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_CENTER)
            await("重试中")
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("3 / 3")
            retry.complete(Unit)
            ui.waitForIdle(250, 3000)
            assertNotNull(find("3 / 3"))
        }
    }

    private fun stripKeys(remote: ViewerRemote, check: suspend (ReaderState, Boolean, BroadcastFrameClock) -> Unit) = runBlocking {
        for (tv in listOf(true, false)) withTimeout(5000) {
            val prefs = test.context.getSharedPreferences("strip-keys-test", 0)
            prefs.edit().clear().putBoolean("volume", true).putBoolean("smoothVolume", true).apply()
            val frames = BroadcastFrameClock()
            val state = ReaderState(this + frames, remote, prefs, ReadingStart("series", member), tv, prefetchAhead = 0) {}
            try {
                state.resume()
                state.resize(IntSize(300, 100))
                while (state.scene == null) delay(1)
                if (state.scene?.strip != true) state.layout(ReadingMode.Strip)
                while (state.scene?.strip != true) delay(1)
                state.tools = !tv
                check(state, tv, frames)
            } finally {
                state.close()
            }
        }
    }

    private suspend fun BroadcastFrameClock.frame(millis: Long) {
        while (!hasAwaiters) delay(1)
        sendFrame(millis * 1_000_000)
        yield()
    }

    @Test fun stripKeysTapOnReleaseAndHoldAtConstantSpeedAcrossPagesAndChapters() {
        val last = Member("last", "last-path", "合成末章", readable = true)
        stripKeys(book(2, listOf(member, last))) { state, tv, frames ->
            fun key(direction: Int, down: Boolean, repeat: Int = 0) = state.readingKey(direction, down, repeat, vertical = tv)
            assertEquals(!tv, state.dynamicRefresh)
            key(1, true)
            delay(50)
            assertFalse(state.highRefreshRequested)
            assertEquals(0f, state.stripPreview, 0f)
            assertEquals(0, state.scene!!.offset)
            key(1, false)
            while (state.scene!!.offset != 80) delay(1)
            assertFalse(state.highRefreshRequested)
            key(1, true)
            frames.frame(0)
            assertEquals(!tv, state.highRefreshRequested)
            key(1, true, repeat = 1)
            key(1, true)
            // 100 px per screen, 50 ms per frame. No jump at hold onset.
            for (i in 1..35) {
                frames.frame(i * 50L)
                assertEquals(!tv, state.highRefreshRequested)
                while (!frames.hasAwaiters) delay(1)
                val current = state.scene!!
                assertEquals(80 + 4 * i, state.index * 200 + (current.pos.page - 1) * 100 + current.offset)
            }
            key(-1, true)
            key(1, false)
            assertEquals(!tv, state.highRefreshRequested)
            for (i in 0..10) frames.frame(2000 + i * 50L)
            while (!frames.hasAwaiters) delay(1)
            key(-1, false)
            assertEquals(!tv, state.highRefreshRequested)
            val stopped = state.scene!!
            assertEquals(member, stopped.pos.book.member)
            assertEquals(2, stopped.pos.page)
            assertEquals(80, stopped.offset)
            frames.sendFrame(3_000_000_000L)
            yield()
            withTimeout(1000) { while (state.highRefreshRequested) delay(10) }
            assertSame(stopped, state.scene)

            key(-1, true)
            state.releaseKey()
            key(-1, false)
            assertEquals(0f, state.stripPreview, 0f)
            assertSame(stopped, state.scene)
            // Horizontal TV keys and the original phone setting still step on key-down.
            if (!tv) state.toggleSmoothVolume()
            state.readingKey(-1, true, 0)
            while (state.scene!!.offset != 0) delay(1)
            state.readingKey(-1, false, 0)
            assertFalse(state.highRefreshRequested)
        }
    }

    @Test fun refreshResumesForTheSlideAfterHoldingAPageStill() = phonePage { state, frames ->
        state.beginGesture()
        state.swipe(-40f)
        assertTrue(state.highRefreshRequested)
        while (state.highRefreshRequested) delay(10)
        state.settle(false)
        frames.frame(0)
        frames.frame(50)
        assertTrue(state.highRefreshRequested)
        frames.frame(200)
        assertEquals(0f, state.drag, 0f)
        while (state.highRefreshRequested) delay(10)
    }

    @Test fun stationaryPinchDoesNotRequestRefreshButZoomAndPanDo() = phonePage { state, _ ->
        val center = Offset(150f, 50f)
        state.zoom(1f, Offset.Zero, center)
        assertFalse(state.highRefreshRequested)
        state.zoom(2f, Offset.Zero, center)
        assertTrue(state.highRefreshRequested)
        while (state.highRefreshRequested) delay(10)
        state.panZoomed(Offset(10f, 0f), true)
        assertTrue(state.highRefreshRequested)
    }

    private fun phonePage(check: suspend (ReaderState, BroadcastFrameClock) -> Unit) = runBlocking {
        val prefs = test.context.getSharedPreferences("refresh-page", 0)
        val frames = BroadcastFrameClock()
        val state = ReaderState(this + frames, desktop, prefs, ReadingStart("", member), false) {}
        try {
            withTimeout(3000) {
                state.resume()
                state.resize(IntSize(300, 100))
                while (state.scene == null) delay(1)
                check(state, frames)
            }
        } finally {
            state.close()
        }
    }

    @Test fun windowRefreshUsesAnAdvertisedRateAndRestoresOnlyItsOwnHint() {
        val window = WindowManager.LayoutParams()
        val writes = mutableListOf<Float>()
        fun request(vararg rates: Float) = window.preferReadingRate(rates) { writes.add(it.preferredRefreshRate) }
        request()()
        request(59.94f, 60f)()
        window.preferredDisplayModeId = 3
        request(60f, 120f)()
        assertTrue(writes.isEmpty())
        window.preferredDisplayModeId = 0
        window.preferredRefreshRate = 60f
        val restore = request(119.88f, 90f, 60f)
        assertEquals(listOf(119.88f), writes)
        restore()
        assertEquals(listOf(119.88f, 60f), writes)
        val release = request(60f, 144f)
        window.preferredRefreshRate = 90f
        release()
        assertEquals(90f, window.preferredRefreshRate, 0f)
        assertEquals(listOf(119.88f, 60f, 144f), writes)
    }

    @Test fun phoneRefreshRequestStopsImmediatelyWhenDisabledOrPaused() = stripKeys(desktop) { state, tv, frames ->
        if (tv) return@stripKeys
        state.readingKey(1, true, 0)
        frames.frame(0)
        assertTrue(state.highRefreshRequested)
        state.selectRefresh(false)
        assertFalse(state.highRefreshRequested)
        frames.frame(50)
        assertFalse(state.highRefreshRequested)
        state.readingKey(1, false, 0)
        state.selectRefresh(true)
        state.readingKey(1, true, 0)
        frames.frame(100)
        assertTrue(state.highRefreshRequested)
        state.pause()
        assertFalse(state.highRefreshRequested)
    }

    @Test fun automaticStripHoldsCrossOrdinaryChaptersInBothDirections() {
        val first = Member("first", "first-path", readable = true)
        val last = Member("last", "last-path", readable = true)
        val remote = book(1, listOf(first, member, last), stripBook = member.bookId)
        stripKeys(remote) { state, tv, frames ->
            var time = 0L
            suspend fun hold(direction: Int, count: Int) {
                state.readingKey(direction, true, 0, vertical = tv)
                repeat(count + 1) {
                    frames.frame(time)
                    time += 50
                }
                while (!frames.hasAwaiters) delay(1)
                state.readingKey(direction, false, 0, vertical = tv)
            }
            hold(1, 25)
            assertEquals(last, state.page!!.book.member)
            assertTrue(state.scene!!.strip)
            hold(-1, 30)
            assertEquals(first, state.page!!.book.member)
            assertEquals(80, state.scene!!.offset)
            assertTrue(state.scene!!.strip)
        }
    }

    @Test fun failedChapterDuringAHoldRetainsTheLastFrameAndRetriesOnce() {
        val last = Member("last", "last-path", readable = true)
        val books = book(1, listOf(member, last))
        var offline = true
        val remote = object : ViewerRemote by books {
            override suspend fun post(path: String, body: String): String {
                if (offline && path == "open" && JSONObject(body).getString("bookId") == last.bookId)
                    throw ViewerFailure("offline", "连接已断开")
                return books.post(path, body)
            }
        }
        stripKeys(remote) { state, tv, frames ->
            offline = true
            val original = state.scene
            state.readingKey(1, true, 0, vertical = tv)
            frames.frame(0)
            frames.frame(50)
            while (state.chapterIssue == null) delay(1)
            assertSame(original, state.scene)
            assertEquals(0f, state.stripPreview, 0f)
            state.readingKey(1, false, 0, vertical = tv)
            offline = false
            state.retryChapter()
            while (state.scene === original) delay(1)
            assertTrue(state.scene!!.acrossChapters)
            assertEquals(4, state.scene!!.offset)
            assertFalse(frames.hasAwaiters)
        }
    }

    @Test fun releasingAStripKeyWithdrawsOnlyItsPendingFrameAndFailuresStopTheHold() {
        val waiting = mutableListOf<CompletableDeferred<Unit>>()
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                if (JSONObject(body).getInt("page") == 2) CompletableDeferred<Unit>().also { waiting += it }.await()
                return desktop.fetch(path, body)
            }
        }
        stripKeys(remote) { state, tv, frames ->
            val original = state.scene
            for (release in listOf(true, false)) {
                waiting.clear()
                state.readingKey(1, true, 0, vertical = tv)
                frames.frame(if (release) 0 else 1000)
                frames.frame(if (release) 50 else 1050)
                while (waiting.isEmpty()) delay(1)
                assertEquals(0f, state.stripPreview, 0f)
                assertFalse(frames.hasAwaiters)
                if (release) state.readingKey(1, false, 0, vertical = tv)
                waiting.single().completeExceptionally(ViewerFailure("bad_page", "合成坏页"))
                yield()
                if (release) {
                    assertNull(state.problem)
                    assertSame(original, state.scene)
                    assertEquals(0f, state.stripPreview, 0f)
                } else {
                    while (state.problem == null) delay(1)
                    assertEquals("bad_page", state.problem?.code)
                    assertEquals(2, state.page?.page)
                    assertFalse(frames.hasAwaiters)
                }
            }
        }
    }

    @Test fun holdingVolumeRepeatsWithoutAndroidKeyRepeatsAndStopsOnRelease() {
        val ready = CompletableDeferred<Unit>()
        val third = CompletableFuture<Unit>()
        inReader(slowSecondPage(ready), onProgress = { if (it.page == 3) third.complete(Unit) }) { activity ->
            fun key(code: Int, action: Int) {
                test.runOnMainSync { assertTrue(activity.window.superDispatchKeyEvent(KeyEvent(action, code))) }
            }
            key(KeyEvent.KEYCODE_MENU, KeyEvent.ACTION_DOWN)
            key(KeyEvent.KEYCODE_MENU, KeyEvent.ACTION_UP)
            click("阅读设置")
            click("音量键翻页")
            key(KeyEvent.KEYCODE_VOLUME_DOWN, KeyEvent.ACTION_DOWN)
            third.get(5, TimeUnit.SECONDS)
            key(KeyEvent.KEYCODE_VOLUME_DOWN, KeyEvent.ACTION_UP)
            ready.complete(Unit)
            assertNotNull(find("音量键翻页"))
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            key(KeyEvent.KEYCODE_VOLUME_UP, KeyEvent.ACTION_DOWN)
            await("2 / 3")
            key(KeyEvent.KEYCODE_VOLUME_UP, KeyEvent.ACTION_UP)
            SystemClock.sleep(android.view.ViewConfiguration.getLongPressTimeout() + 400L)
            assertNotNull(find("2 / 3"))
            key(KeyEvent.KEYCODE_VOLUME_UP, KeyEvent.ACTION_DOWN)
            await("1 / 3")
            key(KeyEvent.KEYCODE_VOLUME_UP, KeyEvent.ACTION_UP)
        }
    }

    @Test fun volumeTurnsShowThePlaceholderAndCanPassItWithToolsOpen() {
        val ready = CompletableDeferred<Unit>()
        inReader(slowSecondPage(ready)) { activity ->
            fun key(code: Int) {
                for (action in listOf(KeyEvent.ACTION_DOWN, KeyEvent.ACTION_UP)) {
                    test.runOnMainSync { assertTrue(activity.window.superDispatchKeyEvent(KeyEvent(action, code))) }
                }
            }
            key(KeyEvent.KEYCODE_MENU)
            click("阅读设置")
            click("音量键翻页")
            click("关闭设置")
            await("阅读进度")
            key(KeyEvent.KEYCODE_VOLUME_DOWN)
            val ring = Rect().also { await("正在读取").getBoundsInScreen(it) }
            val page = Rect().also { await("2 / 3").getBoundsInScreen(it) }
            assertTrue(ring.right <= page.left && ring.centerY() in page.top..page.bottom)
            key(KeyEvent.KEYCODE_VOLUME_DOWN)
            await("3 / 3")
            ready.complete(Unit)
            ui.waitForIdle(200, 3000)
            assertNotNull(find("3 / 3"))
            assertNull(find("正在读取"))
            assertNotNull(find("阅读进度"))
        }
    }

    @Test fun firstFrameHintWaitsForSettingsAndLeavesWithThePage() {
        val remote = object : ViewerRemote by desktop {
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val page = desktop.fetch(path, body)
                return if (page.imageId == "2") page.copy(contentType = "image/png; ucm-first-frame=1") else page
            }
        }
        val hint = "动图无法播放，已显示静态首帧"
        inReader(remote) { activity ->
            activity.remoteKey(KeyEvent.KEYCODE_MENU)
            click("阅读设置")
            click("音量键翻页")
            activity.remoteKey(KeyEvent.KEYCODE_VOLUME_DOWN)
            SystemClock.sleep(2000)
            assertNull(find(hint))
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            await("2 / 3")
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            await(hint)
            activity.remoteKey(KeyEvent.KEYCODE_VOLUME_DOWN)
            await("3 / 3")
            assertNull(find(hint))
        }
    }

    @Test fun volumeSwitchControlsBothKeysWithSettingsOpenOrClosed() = inReader { activity ->
        // Dispatch to the window only. A key returned to Android must not change the device volume here.
        fun key(code: Int, consumed: Boolean = true) {
            for (action in listOf(KeyEvent.ACTION_DOWN, KeyEvent.ACTION_UP)) {
                var handled = false
                test.runOnMainSync { handled = activity.window.superDispatchKeyEvent(KeyEvent(action, code)) }
                assertEquals("按键 $code 动作 $action", consumed, handled)
            }
        }
        key(KeyEvent.KEYCODE_MENU)
        await("阅读进度")
        assertNull(find("音量键翻页"))
        click("阅读设置")
        await("音量键翻页")
        assertNull(find("长按音量键平滑滚动"))
        key(KeyEvent.KEYCODE_VOLUME_DOWN, consumed = false)
        click("音量键翻页")
        click("长按音量键平滑滚动")
        click("音量键翻页")
        ui.waitForIdle(200, 3000)
        assertNull(find("长按音量键平滑滚动"))
        click("音量键翻页")
        await("长按音量键平滑滚动")
        key(KeyEvent.KEYCODE_VOLUME_DOWN)
        assertNotNull(find("音量键翻页"))
        test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
        await("2 / 3")
        key(KeyEvent.KEYCODE_VOLUME_UP)
        await("1 / 3")
        assertNull(find("音量键翻页"))
        assertNotNull(find("阅读设置"))
        test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
        key(KeyEvent.KEYCODE_VOLUME_DOWN)
        await("2 / 3")
        assertNull(find("阅读设置"))
    }
}
