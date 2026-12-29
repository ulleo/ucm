package com.ulleo.ucm.viewer.reader

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.drawable.Drawable
import android.os.SystemClock
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.shelf.Member
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

// 100 × 100 synthetic canvases with one, two and three white bars over red,
// green and blue. Delays 300/400/500 ms. File names indicate total plays
// (GIF stores repeats after the first pass, WebP stores total plays).
class AnimationTest {
    @Test fun gif() = runBlocking { verify("gif") }
    @Test fun webp() = runBlocking { verify("webp") }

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
                animation.callback = object : Drawable.Callback {
                    override fun invalidateDrawable(who: Drawable) {
                        who.draw(canvas)
                        frames += screen.getPixel(50, 50)
                        times += SystemClock.uptimeMillis()
                    }
                    override fun scheduleDrawable(who: Drawable, what: Runnable, time: Long) {}
                    override fun unscheduleDrawable(who: Drawable, what: Runnable) {}
                }
                try {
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
                    animation.callback = null
                    animation.stop()
                }
            }
        }
    }
}
