package com.ulleo.ucm.viewer.reader

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Rect
import android.graphics.drawable.Animatable
import android.graphics.drawable.AnimatedImageDrawable
import android.graphics.drawable.Drawable
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.KeyEvent
import android.view.PixelCopy
import androidx.activity.compose.setContent
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.MainActivity
import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerLibrary
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingStart
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

// 100 × 100 synthetic canvases with one, two and three white bars over red,
// green and blue. Delays 300/400/500 ms. File names indicate total plays
// (GIF stores repeats after the first pass, WebP stores total plays).
class AnimationTest {
    @Test fun gif() = runBlocking { verify("gif") }
    @Test fun webp() = runBlocking { verify("webp") }

    @Test fun staticPageLargerThan24MpxFitsAfterSampling() = runBlocking {
        val encoded = ByteArrayOutputStream()
        val bitmap = Bitmap.createBitmap(5000, 5000, Bitmap.Config.RGB_565)
        try {
            assertTrue(bitmap.compress(Bitmap.CompressFormat.JPEG, 80, encoded))
        } finally {
            bitmap.recycle()
        }
        val page = ViewerBytes(encoded.toByteArray(), contentType = "image/jpeg")
        val picture = checkNotNull(predecode(page, width = 800, available = 8 shl 20, size = PageSize(5000, 5000, 1)))
        assertTrue(picture.first.width in 1..1250)
        assertEquals(picture.first.width, picture.first.height)
    }

    // Enlarge the logical canvas, keeping the three 100x100 patches at its
    // upper left. This crosses both the frame-buffer and long-side thresholds.
    private fun enlarged(type: String, data: ByteArray, width: Int, height: Int) {
        if (type == "gif") {
            data[6] = width.toByte()
            data[7] = (width shr 8).toByte()
            data[8] = height.toByte()
            data[9] = (height shr 8).toByte()
        } else {
            // VP8X stores dimensions minus one in 24-bit little-endian fields.
            for (i in 0..2) {
                data[24 + i] = ((width - 1) shr (8 * i)).toByte()
                data[27 + i] = ((height - 1) shr (8 * i)).toByte()
            }
        }
    }

    @Test fun visibleAnimationsKeepPlayingAcrossGarbageCollection() = runBlocking { checkPlayback(false) }

    @Test fun cachedPostersStartPlayingWhenVisible() = runBlocking { checkPlayback(true) }

    private suspend fun checkPlayback(cached: Boolean) {
        val test = InstrumentationRegistry.getInstrumentation()
        val intent = Intent(test.targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        try {
            val pixel = Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
            val main = Handler(Looper.getMainLooper())
            for (large in listOf(false, true)) for (type in listOf("gif", "webp")) {
                val width = if (large) 512 else 100
                val height = if (large) 8200 else 100
                val book = Session("s", "v", 1, emptyList(), 1, false, listOf(PageSize(width, height, 1)))
                val slice = Slice(Position(Book(Member("a"), book), 1), 0, 0, height, width)
                val data = test.context.assets.open("reader/0.$type").use { it.readBytes() }
                if (large) enlarged(type, data, width, height)
                val page = ViewerBytes(data, contentType = "image/$type")
                val picture = if (cached) checkNotNull(predecode(page, 100, 1 shl 20, slice.pos.size))
                    else decode(page, slice)
                if (cached) {
                    assertTrue(picture.movie == null && picture.replay === page)
                    assertEquals(100, picture.first.width)
                } else if (large) {
                    val movie = picture.movie as AnimatedImageDrawable
                    assertEquals(AnimatedImageDrawable.REPEAT_INFINITE, movie.repeatCount)
                    assertTrue(picture.first.height < height && picture.first.width < width)
                    assertEquals(picture.first.height, movie.intrinsicHeight)
                }
                test.runOnMainSync { activity.setContent { PageTile(Tile(slice, picture), true) } }
                delay(500)
                System.gc()
                System.runFinalization()
                System.gc()
                val colors = mutableSetOf<Int>()
                withTimeout(4000) {
                    repeat(20) {
                        delay(80)
                        val done = CompletableDeferred<Int>()
                        test.runOnMainSync {
                            val window = activity.window
                            val x = (window.decorView.width - width) / 2 + 50
                            PixelCopy.request(window, Rect(x, 50, x + 1, 51), pixel, { done.complete(it) }, main)
                        }
                        assertEquals(PixelCopy.SUCCESS, done.await())
                        colors += pixel.getPixel(0, 0)
                    }
                }
                assertTrue("$width × $height $type 停播，采样颜色 $colors",
                    colors.containsAll(listOf(Color.RED, Color.GREEN, Color.BLUE)))
            }
        } finally {
            test.runOnMainSync { activity.finish() }
        }
    }

    @Test fun updatedAnimationIsRemovedUntilTheReplacementIsShown() = runBlocking {
        val test = InstrumentationRegistry.getInstrumentation()
        val intent = Intent(test.targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        val wasInTouchMode = activity.window.decorView.isInTouchMode
        val main = Handler(Looper.getMainLooper())
        val pixel = Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
        suspend fun colors(): Set<Int> = buildSet {
            repeat(12) {
                delay(90)
                val done = CompletableDeferred<Int>()
                test.runOnMainSync {
                    val window = activity.window
                    val view = window.decorView
                    val x = view.width / 2
                    val y = view.height / 2 - minOf(view.width, view.height) / 3
                    PixelCopy.request(window, Rect(x, y, x + 1, y + 1), pixel, { done.complete(it) }, main)
                }
                assertEquals(PixelCopy.SUCCESS, done.await())
                add(pixel.getPixel(0, 0))
            }
        }
        try {
            // Direct dispatchKeyEvent calls bypass Android's switch to D-pad focus.
            test.setInTouchMode(false)
            for (type in listOf("gif", "webp")) {
                val data = test.context.assets.open("reader/0.$type").use { it.readBytes() }
                val member = Member("rain", "book", readable = true)
                val scans = CopyOnWriteArrayList<Long>()
                val changed = CompletableDeferred<Unit>()
                val prefetched = CompletableDeferred<Unit>()
                val failed = CompletableDeferred<Unit>()
                val reading = CompletableDeferred<Unit>()
                val allow = CompletableDeferred<Unit>()
                val remote = object : ViewerRemote {
                    override val computerId = "test"
                    override val library = ViewerLibrary("work", "target", "current", false)
                    override val cacheDir: File get() = error("正文不可写入磁盘")
                    var opens = 0
                    override suspend fun post(path: String, body: String): String {
                        if (path == "close") return "{}"
                        check(path == "open")
                        if (++opens == 2) {
                            failed.complete(Unit)
                            throw ViewerFailure("retry", "稍后重试")
                        }
                        val version = if (opens == 1) "old" else "new"
                        return Json.encodeToString(Session(version, version, if (opens == 1) 1 else 2, listOf(member), 2, false,
                            List(2) { PageSize(100, 100, 1) }))
                    }
                    override suspend fun fetch(path: String, body: String): ViewerBytes {
                        val request = JSONObject(body)
                        val version = request.getString("packageVersion")
                        if (version == "old" && request.getInt("page") == 2) {
                            if (request.getBoolean("prefetch")) {
                                changed.await()
                                prefetched.complete(Unit)
                            }
                            throw ViewerFailure("updated", "漫画已更新")
                        }
                        if (version == "new") {
                            reading.complete(Unit)
                            allow.await()
                        }
                        return ViewerBytes(data, version, version, request.getString("operation"), "image/$type")
                    }
                }
                test.runOnMainSync {
                    activity.setContent {
                        ReaderScreen(remote, type == "webp", ReadingStart("", member), { scans += it.scan }, {})
                    }
                }
                withTimeout(15000) {
                    while (scans.isEmpty()) delay(20)
                    assertTrue("$type 首次显示应播放", colors().size > 1)
                    changed.complete(Unit)
                    prefetched.await()
                    assertTrue("$type 后台预取失败不应打断播放", colors().size > 1)
                    assertEquals(listOf(1L), scans)
                    test.runOnMainSync {
                        activity.dispatchKeyEvent(KeyEvent(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_RIGHT))
                        activity.dispatchKeyEvent(KeyEvent(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_RIGHT))
                    }
                    for (step in listOf(failed, reading)) {
                        do {
                            delay(250)
                            if (!step.isCompleted) test.runOnMainSync {
                                activity.dispatchKeyEvent(KeyEvent(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER))
                                activity.dispatchKeyEvent(KeyEvent(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER))
                            }
                        } while (!step.isCompleted)
                    }
                    delay(150)
                    val waiting = colors()
                    assertTrue("$type 重开失败后再次等待新图时仍显示旧页 $waiting",
                        waiting.none { it == Color.RED || it == Color.GREEN || it == Color.BLUE })
                    assertEquals(listOf(1L), scans)
                    allow.complete(Unit)
                    while (scans.last() != 2L) delay(20)
                    assertTrue("$type 新版显示后应播放", colors().size > 1)
                    assertEquals(listOf(1L, 2L), scans)
                }
            }
        } finally {
            test.setInTouchMode(wasInTouchMode)
            test.runOnMainSync { activity.finish() }
        }
    }

    private suspend fun verify(type: String) {
        val assets = InstrumentationRegistry.getInstrumentation().context.assets
        val book = Session("s", "v", 1, emptyList(), 1, false, listOf(PageSize(100, 100, 1)))
        val slice = Slice(Position(Book(Member("a"), book), 1), 0, 0, 100, 100)
        for (plays in listOf(1, 2, 0)) {
            val data = assets.open("reader/$plays.$type").use { it.readBytes() }
            val picture = decode(ViewerBytes(data, contentType = "image/$type"), slice)
            val animation = checkNotNull(picture.movie)
            check(animation is Animatable)
            val frames = mutableListOf<Int>()
            val times = mutableListOf<Long>()
            val screen = Bitmap.createBitmap(100, 100, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(screen)
            withContext(Dispatchers.Main) {
                val callback = object : Drawable.Callback {
                    override fun invalidateDrawable(who: Drawable) {
                        who.draw(canvas)
                        frames += screen.getPixel(50, 50)
                        times += SystemClock.uptimeMillis()
                    }
                    override fun scheduleDrawable(who: Drawable, what: Runnable, time: Long) {}
                    override fun unscheduleDrawable(who: Drawable, what: Runnable) {}
                }
                try {
                    animation.callback = callback
                    animation.start()
                    delay(if (plays == 0) 2640L else plays * 1200L + 500L)
                    val expected = if (plays == 0) 7 else plays * 3
                    val source = listOf(Color.RED, Color.GREEN, Color.BLUE)
                    val label = "$plays.$type"
                    if (plays == 0) assertTrue(label, frames.size >= expected)
                    else assertEquals(label, expected, frames.size)
                    assertEquals(label, List(expected) { source[it % 3] }, frames.take(expected))
                    for (i in 1 until expected) {
                        val millis = times[i] - times[i - 1]
                        val interval = listOf(300, 400, 500)[(i - 1) % 3]
                        assertTrue("$label frame $i took $millis ms", millis in interval - 100L..interval + 130L)
                    }
                    if (plays != 0) {
                        animation.draw(canvas)
                        assertEquals(label, Color.BLUE, screen.getPixel(50, 50))
                    }
                } finally {
                    if (animation.callback === callback) animation.callback = null
                    animation.stop()
                }
            }
        }
    }
}
