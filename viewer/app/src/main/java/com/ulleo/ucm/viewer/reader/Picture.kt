package com.ulleo.ucm.viewer.reader

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Paint
import android.graphics.Rect
import android.graphics.drawable.Drawable
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.nativeCanvas
import androidx.core.graphics.withTranslation
import com.github.penfeizhou.animation.FrameAnimationDrawable
import com.github.penfeizhou.animation.gif.GifDrawable
import com.github.penfeizhou.animation.io.ByteBufferReader
import com.github.penfeizhou.animation.loader.Loader
import com.github.penfeizhou.animation.webp.WebPDrawable
import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.ViewerFailure
import java.nio.ByteBuffer
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal class Picture(
    val imageId: String, val first: Bitmap, val movie: FrameAnimationDrawable<*>? = null,
)

private fun badPage(): Nothing = throw ViewerFailure("bad_page", "无法显示这一页，请重试或跳过")

internal suspend fun decode(bytes: ViewerBytes, slice: Slice): Picture = withContext(Dispatchers.Default) {
    val data = bytes.bytes
    val type = bytes.contentType.substringBefore(';')
    val loader = Loader { ByteBufferReader(ByteBuffer.wrap(data)) }
    val size = slice.pos.size
    try {
        // The platform animation API starts at API 28. Use the same incremental
        // decoder on both devices. Keep the original frame delays and play count.
        val movie = when {
            type == "image/gif" -> GifDrawable(loader)
            type == "image/webp" && data.size >= 30 && data.decodeToString(12, 16) == "VP8X" &&
                data[20].toInt() and 2 != 0 -> WebPDrawable(loader)
            else -> null
        }
        if (movie != null) {
            val budget = minOf(4L shl 20, Runtime.getRuntime().maxMemory() / 40)
            if (size.width.toLong() * size.height !in 1..budget || maxOf(size.width, size.height) > 8192) badPage()
            val first = movie.frameSeqDecoder.getFrameBitmap(0) ?: badPage()
            if (first.width != size.width || first.height != size.height) badPage()
            movie.setBounds(0, 0, size.width, size.height)
            Picture(bytes.imageId, first, movie)
        } else {
            val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            BitmapFactory.decodeByteArray(data, 0, data.size, options)
            if (options.outWidth <= 0 || options.outHeight <= 0 ||
                options.outWidth.toLong() * options.outHeight > 24_000_000) badPage()
            options.inJustDecodeBounds = false
            options.inSampleSize = 1
            val pixels = options.outWidth.toLong() * options.outHeight
            val budget = minOf(4L shl 20, Runtime.getRuntime().maxMemory() / 48)
            while (pixels / options.inSampleSize / options.inSampleSize > budget ||
                maxOf(options.outWidth, options.outHeight) / options.inSampleSize > 4096 ||
                options.outWidth / options.inSampleSize > maxOf(1024, slice.width * 2)) {
                options.inSampleSize *= 2
            }
            val bitmap = BitmapFactory.decodeByteArray(data, 0, data.size, options) ?: badPage()
            Picture(bytes.imageId, bitmap)
        }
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
    if (movie != null && play) {
        // Drawable holds its callback weakly. Keep it for this visible tile.
        val callback = remember(picture) {
            object : Drawable.Callback {
                override fun invalidateDrawable(who: Drawable) { frame++ }
                override fun scheduleDrawable(who: Drawable, what: Runnable, time: Long) {}
                override fun unscheduleDrawable(who: Drawable, what: Runnable) {}
            }
        }
        DisposableEffect(picture) {
            frame = 0
            movie.callback = callback
            movie.start()
            onDispose {
                movie.callback = null
                movie.stop()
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
