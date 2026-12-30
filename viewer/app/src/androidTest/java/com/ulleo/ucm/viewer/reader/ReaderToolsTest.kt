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
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingStart
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.concurrent.CompletableFuture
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

    private fun await(name: String): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + 5000
        while (SystemClock.uptimeMillis() < deadline) {
            find(name)?.let { return it }
            SystemClock.sleep(50)
        }
        error("未显示 $name")
    }

    private fun click(name: String) {
        val label = await(name)
        val control = if (label.isClickable) label else label.parent
        assertTrue(name, control.performAction(AccessibilityNodeInfo.ACTION_CLICK))
    }

    private fun inReader(remote: ViewerRemote = desktop, verify: (MainActivity) -> Unit) {
        val intent = Intent(test.targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        val prefs = test.context.getSharedPreferences("reader-tools-test", 0)
        prefs.edit().clear().apply()
        val context = object : ContextWrapper(activity) {
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        try {
            test.runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalContext provides context) {
                        // The host connection form can still be dismissing its IME on API 26.
                        Box(Modifier.consumeWindowInsets(WindowInsets.ime)) {
                            ViewerTheme(false) { ReaderScreen(remote, false, ReadingStart("", member), {}, {}) }
                        }
                    }
                }
            }
            await("1 / 3")
            verify(activity)
        } finally {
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
