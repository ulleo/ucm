package com.ulleo.ucm.viewer.reader

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Rect
import android.graphics.drawable.Drawable
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.PixelCopy
import androidx.activity.compose.setContent
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.MainActivity
import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.shelf.Member
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

// 100 × 100 synthetic canvases with one, two and three white bars over red,
// green and blue. Delays 300/400/500 ms. File names indicate total plays
// (GIF stores repeats after the first pass, WebP stores total plays).
class AnimationTest {
    @Test fun gif() = runBlocking { verify("gif") }
    @Test fun webp() = runBlocking { verify("webp") }

    @Test fun visibleAnimationsKeepPlayingAcrossGarbageCollection() = runBlocking {
        val test = InstrumentationRegistry.getInstrumentation()
        val intent = Intent(test.targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        try {
            val book = Session("s", "v", 1, emptyList(), 1, false, listOf(PageSize(100, 100, 1)))
            val slice = Slice(Position(Book(Member("a"), book), 1), 0, 0, 100, 100)
            val pixel = Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
            val main = Handler(Looper.getMainLooper())
            for (type in listOf("gif", "webp")) {
                val data = test.context.assets.open("reader/0.$type").use { it.readBytes() }
                val picture = decode(ViewerBytes(data, contentType = "image/$type"), slice)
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
                            val x = window.decorView.width / 2
                            PixelCopy.request(window, Rect(x, 50, x + 1, 51), pixel, { done.complete(it) }, main)
                        }
                        assertEquals(PixelCopy.SUCCESS, done.await())
                        colors += pixel.getPixel(0, 0)
                    }
                }
                assertTrue("$type 停播，采样颜色 $colors", colors.containsAll(listOf(Color.RED, Color.GREEN, Color.BLUE)))
            }
        } finally {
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
