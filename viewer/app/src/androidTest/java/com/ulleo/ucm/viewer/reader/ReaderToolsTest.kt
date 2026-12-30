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
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.requiredHeight
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingProgress
import com.ulleo.ucm.viewer.shelf.ReadingStart
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.concurrent.CompletableFuture
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CompletableDeferred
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
                            ViewerTheme(tv) { ReaderScreen(remote, tv, ReadingStart("", member), onProgress, onBack) }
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
            assertNotNull(find("1 / 3"))
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            ui.waitForIdle(150, 2000)
            assertNull(find("阅读进度"))
            activity.openTools()
            await("第 1 页")
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            activity.confirm()
            await("2 / 3")
            await("第 2 页")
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
                assertEquals(Color.DKGRAY, pixel.getPixel(0, 0))
                assertEquals(listOf(1), history)
                next()
                await("3 / 3")
                ui.waitForIdle(200, 2000)
                assertNull(find("合成坏页"))
                assertEquals(listOf(1, 3), history)
            }
        }
    }

    @Test fun televisionPageFailureDismissesPreviewAndReturnsOnFirstBack() {
        val ready = CompletableDeferred<Unit>()
        var left = false
        inReader(slowSecondPage(ready), tv = true, onBack = { left = true }) { activity ->
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("2 / 3")
            activity.openTools()
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("第 3 页")
            ready.completeExceptionally(ViewerFailure("offline", "连接已断开"))
            await("重试", focused = true)
            assertNull(find("阅读进度"))
            assertFalse(left)
            test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
            assertTrue(left)
        }
    }

    private fun book(
        total: Int, members: List<Member> = listOf(member), remote: ViewerRemote = desktop,
    ) = object : ViewerRemote by remote {
        override suspend fun post(path: String, body: String): String {
            if (path != "open") return desktop.post(path, body)
            return Json.encodeToString(Session(JSONObject(body).getString("bookId"), "v", 1, members, total,
                false, List(total) { PageSize(300, 100, 1) }))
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
            assertNotNull(find("2 / 60"))
            activity.remoteKey(KeyEvent.KEYCODE_DPAD_LEFT)
            await("第 ${page - 1} 页")
            activity.confirm()
            await("${page - 1} / 60")
        }
    }

    @Test fun televisionModesAndChapterControlsFollowFocus() {
        val second = Member("other", "other-path", "合成第二章", readable = true)
        inReader(book(3, listOf(member, second)), tv = true, short = true) { activity ->
            fun focus(code: Int, label: String) {
                activity.remoteKey(code)
                await(label, focused = true)
            }
            activity.openTools()
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "自动识别")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "适宽")
            activity.confirm()
            activity.openTools()
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "自动识别")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "整页")
            focus(KeyEvent.KEYCODE_DPAD_UP, "自动识别")
            focus(KeyEvent.KEYCODE_DPAD_RIGHT, "左右翻页")
            focus(KeyEvent.KEYCODE_DPAD_RIGHT, "上下连读")
            activity.confirm()
            activity.openTools()
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "自动识别")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "继续阅读")
            focus(KeyEvent.KEYCODE_DPAD_RIGHT, "下一章")
            activity.confirm()
            activity.openTools()
            await(second.title)
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "自动识别")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "适宽")
            activity.confirm()
            activity.openTools()
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "自动识别")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "整页")
            focus(KeyEvent.KEYCODE_DPAD_RIGHT, "上一章")
            activity.confirm()
            activity.openTools()
            await(member.title)
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "自动识别")
            focus(KeyEvent.KEYCODE_DPAD_DOWN, "继续阅读")
        }
    }

    @Test fun holdingVolumeRepeatsWithoutAndroidKeyRepeatsAndStopsOnRelease() {
        val ready = CompletableDeferred<Unit>()
        inReader(slowSecondPage(ready)) { activity ->
            fun key(code: Int, action: Int) {
                test.runOnMainSync { assertTrue(activity.window.superDispatchKeyEvent(KeyEvent(action, code))) }
            }
            key(KeyEvent.KEYCODE_MENU, KeyEvent.ACTION_DOWN)
            key(KeyEvent.KEYCODE_MENU, KeyEvent.ACTION_UP)
            click("阅读设置")
            click("音量键翻页")
            key(KeyEvent.KEYCODE_VOLUME_DOWN, KeyEvent.ACTION_DOWN)
            await("2 / 3")
            await("3 / 3")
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
            assertNotNull(find("音量键翻页"))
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
        key(KeyEvent.KEYCODE_VOLUME_DOWN, consumed = false)
        click("音量键翻页")
        key(KeyEvent.KEYCODE_VOLUME_DOWN)
        await("2 / 3")
        assertNotNull(find("音量键翻页"))
        test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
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
