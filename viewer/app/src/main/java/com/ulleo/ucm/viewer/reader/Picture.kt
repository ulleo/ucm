package com.ulleo.ucm.viewer.reader

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.graphics.Paint
import android.graphics.Rect
import android.graphics.drawable.Animatable
import android.graphics.drawable.Drawable
import android.os.Handler
import android.os.Looper
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.nativeCanvas
import androidx.core.graphics.drawable.toBitmap
import androidx.core.graphics.withTranslation
import com.github.penfeizhou.animation.gif.GifDrawable
import com.github.penfeizhou.animation.io.ByteBufferReader
import com.github.penfeizhou.animation.loader.Loader
import com.github.penfeizhou.animation.webp.WebPDrawable
import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.ViewerFailure
import java.nio.ByteBuffer
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlin.math.sqrt

internal class Picture(
    val imageId: String, val first: Bitmap, val movie: Drawable? = null,
)

private fun badPage(): Nothing = throw ViewerFailure("bad_page", "无法显示这一页，请重试或跳过")

private fun ViewerBytes.animatedWebP() = bytes.size >= 30 &&
    bytes.decodeToString(12, 16) == "VP8X" && bytes[20].toInt() and 2 != 0

private fun ViewerBytes.animationType() = when (val type = contentType.substringBefore(';')) {
    "image/gif" -> type
    "image/webp" -> type.takeIf { animatedWebP() }
    else -> null
}

// A speculative decode may spend only the bytes left in the prefetch
// budget. Never downsample more aggressively just to fit that budget.
internal suspend fun predecode(bytes: ViewerBytes, width: Int, available: Int): Picture? =
    withContext(Dispatchers.Default) {
        if (bytes.animationType() != null) return@withContext null
        try {
            still(bytes, width, available)?.also { it.first.prepareToDraw() }
        } catch (_: OutOfMemoryError) {
            null
        }
    }

private fun bounds(data: ByteArray): BitmapFactory.Options {
    val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(data, 0, data.size, options)
    if (options.outWidth <= 0 || options.outHeight <= 0) badPage()
    return options
}

private fun still(bytes: ViewerBytes, width: Int, available: Int): Picture? {
    val data = bytes.bytes
    val options = bounds(data)
    options.inJustDecodeBounds = false
    options.inSampleSize = 1
    var w = options.outWidth.toLong()
    var h = options.outHeight.toLong()
    val budget = minOf(4L shl 20, Runtime.getRuntime().maxMemory() / 48)
    while (w * h > budget || maxOf(w, h) > 4096 || w > maxOf(1024L, width * 2L)) {
        options.inSampleSize *= 2
        w = (w + 1) / 2
        h = (h + 1) / 2
    }
    if (w * h * 4 > available) return null
    val bitmap = BitmapFactory.decodeByteArray(data, 0, data.size, options) ?: badPage()
    return Picture(bytes.imageId, bitmap).takeIf { bitmap.allocationByteCount <= available }
}

// GifDrawable always allocates full-size frame buffers, even at smaller bounds.
// Ask Android to scale oversized movies at decode time, keeping the original
// frame sequence, timing and repeat count. A single-frame GIF is a still.
private fun scaledMovie(bytes: ViewerBytes, size: PageSize, budget: Long): Picture {
    // The platform may keep display, decode and restore buffers at source
    // resolution even when the output is smaller. Allow for three RGBA frames.
    if (size.width.toLong() * size.height > Runtime.getRuntime().maxMemory() / 12) badPage()
    val ratio = minOf(sqrt(budget.toDouble() / size.width / size.height), 4096.0 / maxOf(size.width, size.height))
    val w = (size.width * ratio).toInt().coerceAtLeast(1)
    val h = (size.height * ratio).toInt().coerceAtLeast(1)
    val source = ImageDecoder.createSource(ByteBuffer.wrap(bytes.bytes))
    val movie = ImageDecoder.decodeDrawable(source) { decoder, info, _ ->
        if (info.size.width != size.width || info.size.height != size.height) badPage()
        decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        decoder.setTargetSize(w, h)
    }
    movie.setBounds(0, 0, w, h)
    return Picture(bytes.imageId, movie.toBitmap(w, h), movie.takeIf { it is Animatable })
}

internal suspend fun decode(bytes: ViewerBytes, slice: Slice): Picture = withContext(Dispatchers.Default) {
    val data = bytes.bytes
    val loader = Loader { ByteBufferReader(ByteBuffer.wrap(data)) }
    val size = slice.pos.size
    try {
        val type = bytes.animationType() ?: return@withContext still(bytes, slice.width, Int.MAX_VALUE) ?: badPage()
        val header = bounds(data)
        if (header.outWidth != size.width || header.outHeight != size.height) badPage()
        val budget = minOf(4L shl 20, Runtime.getRuntime().maxMemory() / 40)
        if (size.width.toLong() * size.height > budget || maxOf(size.width, size.height) > 8192) {
            return@withContext scaledMovie(bytes, size, budget)
        }
        val movie = if (type == "image/gif") GifDrawable(loader) else WebPDrawable(loader)
        val first = movie.frameSeqDecoder.getFrameBitmap(0) ?: badPage()
        if (first.width != size.width || first.height != size.height) badPage()
        movie.setBounds(0, 0, size.width, size.height)
        Picture(bytes.imageId, first, movie)
    } catch (_: OutOfMemoryError) {
        badPage()
    } catch (_: Exception) {
        badPage()
    }
}

internal data class Tile(val slice: Slice, val picture: Picture)

@Composable
internal fun PageTile(tile: Tile, play: Boolean) {
    val (slice, picture) = tile
    val movie = picture.movie
    val paint = remember { Paint(Paint.FILTER_BITMAP_FLAG) }
    var frame by remember(picture) { mutableIntStateOf(0) }
    if (movie is Animatable && play) {
        // Drawable holds its callback weakly. Keep it for this visible tile.
        val handler = remember { Handler(Looper.getMainLooper()) }
        val callback = remember(picture) {
            object : Drawable.Callback {
                override fun invalidateDrawable(who: Drawable) { frame++ }
                override fun scheduleDrawable(who: Drawable, what: Runnable, time: Long) {
                    handler.postAtTime(what, who, time)
                }
                override fun unscheduleDrawable(who: Drawable, what: Runnable) {
                    handler.removeCallbacks(what, who)
                }
            }
        }
        DisposableEffect(picture) {
            frame = 0
            movie.callback = callback
            movie.start()
            onDispose {
                movie.callback = null
                movie.stop()
                handler.removeCallbacksAndMessages(movie)
            }
        }
    }
    Canvas(Modifier.fillMaxSize()) {
        val left = (size.width.toInt() - slice.width) / 2
        val canvas = drawContext.canvas.nativeCanvas
        if (movie == null || frame == 0) {
            val bounds = Rect(left, slice.top, left + slice.width, slice.bottom)
            canvas.drawBitmap(picture.first, null, bounds, paint)
        } else {
            canvas.withTranslation(left.toFloat(), slice.top.toFloat()) {
                scale(slice.width.toFloat() / picture.first.width,
                    (slice.bottom - slice.top).toFloat() / picture.first.height)
                movie.draw(this)
            }
        }
    }
}
