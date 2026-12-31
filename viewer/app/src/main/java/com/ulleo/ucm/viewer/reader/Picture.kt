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
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlin.math.sqrt

internal class Picture(
    val imageId: String, val first: Bitmap, val movie: Drawable? = null,
    val replay: ViewerBytes? = null,
    val firstFrameOnly: Boolean = false,
) {
    val animated get() = movie != null || replay != null

    // Never keep the decoder's working buffers or loop counter in Prepared.
    fun forCache(bytes: ViewerBytes) = if (movie == null) this else Picture(imageId, first, replay = bytes)
}

private fun badPage(): Nothing = throw ViewerFailure("bad_page", "无法显示这一页")

private fun ViewerBytes.animatedWebP() = bytes.size >= 30 &&
    bytes.decodeToString(12, 16) == "VP8X" && bytes[20].toInt() and 2 != 0

private fun ViewerBytes.animationType() = when (val type = contentType.substringBefore(';')) {
    "image/gif" -> type
    "image/webp" -> type.takeIf { animatedWebP() }
    else -> null
}

// A speculative decode may spend only the bytes left in the prefetch
// budget. Never downsample more aggressively just to fit that budget.
internal suspend fun predecode(bytes: ViewerBytes, width: Int, available: Int, size: PageSize): Picture? =
    withContext(Dispatchers.Default) {
        try {
            val type = bytes.animationType()
            val picture = if (type == null) still(bytes, width, available)
                else animation(bytes, type, size, available, previewWidth = width)?.forCache(bytes)
            picture?.takeIf { it.first.allocationByteCount <= available }?.also { it.first.prepareToDraw() }
        } catch (cancel: CancellationException) {
            throw cancel
        } catch (_: OutOfMemoryError) {
            null
        } catch (_: Exception) {
            // Discard failed speculative data. Only a foreground decode
            // can decide whether to show a static fallback or a page error.
            badPage()
        }
    }

private fun bounds(data: ByteArray): BitmapFactory.Options {
    val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(data, 0, data.size, options)
    if (options.outWidth <= 0 || options.outHeight <= 0) badPage()
    return options
}

private fun still(bytes: ViewerBytes, width: Int, available: Int, fallback: Boolean = false): Picture? {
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
    return Picture(bytes.imageId, bitmap, firstFrameOnly = fallback ||
        bytes.contentType.split(';').drop(1).any { it.trim() == "ucm-first-frame=1" })
}

// GifDrawable always allocates full-size frame buffers, even at smaller bounds.
// Ask Android to scale oversized movies at decode time, keeping the original
// frame sequence, timing and repeat count. A single-frame GIF is a still.
private fun scaledMovie(
    bytes: ViewerBytes, size: PageSize, budget: Long, available: Int, first: Bitmap?, previewWidth: Int,
): Picture? {
    // The platform may keep display, decode and restore buffers at source
    // resolution even when the output is smaller. Allow for three RGBA frames.
    if (size.width.toLong() * size.height > Runtime.getRuntime().maxMemory() / 12) badPage()
    // Only the cached poster is limited to its display width. Playback uses
    // the normal decode resolution, including when the reader zooms in.
    val playbackRatio = minOf(sqrt(budget.toDouble() / size.width / size.height), 4096.0 / maxOf(size.width, size.height))
    val ratio = minOf(playbackRatio, previewWidth.toDouble() / size.width)
    val w = (size.width * ratio).toInt().coerceAtLeast(1)
    val h = (size.height * ratio).toInt().coerceAtLeast(1)
    if (w.toLong() * h * 4 > available) return null
    val source = ImageDecoder.createSource(ByteBuffer.wrap(bytes.bytes))
    val movie = ImageDecoder.decodeDrawable(source) { decoder, info, _ ->
        if (info.size.width != size.width || info.size.height != size.height) badPage()
        decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        decoder.setTargetSize(w, h)
    }
    if (movie !is Animatable && ratio < playbackRatio) return null
    movie.setBounds(0, 0, w, h)
    return Picture(bytes.imageId, first ?: movie.toBitmap(w, h), movie.takeIf { it is Animatable })
}

private fun animation(
    bytes: ViewerBytes, type: String, size: PageSize, available: Int,
    poster: Bitmap? = null, previewWidth: Int = Int.MAX_VALUE,
): Picture? {
    val data = bytes.bytes
    val header = bounds(data)
    if (header.outWidth != size.width || header.outHeight != size.height) badPage()
    val budget = minOf(4L shl 20, Runtime.getRuntime().maxMemory() / 40)
    val pixels = size.width.toLong() * size.height
    if (pixels > budget || maxOf(size.width, size.height) > 8192) {
        return scaledMovie(bytes, size, budget, available, poster, previewWidth)
    }
    if (pixels * 4 > available) return null
    val loader = Loader { ByteBufferReader(ByteBuffer.wrap(data)) }
    val movie = if (type == "image/gif") GifDrawable(loader) else WebPDrawable(loader)
    val first = poster ?: movie.frameSeqDecoder.getFrameBitmap(0) ?: badPage()
    if (first.width != size.width || first.height != size.height) badPage()
    movie.setBounds(0, 0, size.width, size.height)
    // A failed decoder allocation can return empty bounds instead of throwing.
    val decoded = movie.frameSeqDecoder.bounds
    if (decoded.width() != size.width || decoded.height() != size.height) badPage()
    return Picture(bytes.imageId, first, movie)
}

private inline fun tryDecode(decode: () -> Picture?): Picture? =
    try {
        decode()
    } catch (cancel: CancellationException) {
        throw cancel
    } catch (_: OutOfMemoryError) {
        null
    } catch (_: Exception) {
        null
    }

internal suspend fun decode(bytes: ViewerBytes, slice: Slice, poster: Bitmap? = null): Picture = withContext(Dispatchers.Default) {
    val type = bytes.animationType()
    if (type != null) {
        tryDecode { animation(bytes, type, slice.pos.size, Int.MAX_VALUE, poster) }?.let { return@withContext it }
        // A cached poster is provisional. Let recoverPlayback re-fetch and
        // verify the current package before settling for a still.
        if (poster != null) badPage()
    }
    tryDecode { still(bytes, slice.width, Int.MAX_VALUE, fallback = type != null) } ?: badPage()
}

internal data class Tile(val slice: Slice, val picture: Picture)

@Composable
internal fun PageTile(tile: Tile, play: Boolean, onPlaybackFailure: suspend (Picture) -> Unit = {}) {
    val (slice, picture) = tile
    // A preview uses only the first frame. Build a fresh player off the UI
    // thread on entry, leaving that same frame up until the first callback.
    val movie = if (play && picture.replay != null) {
        var player by remember(picture) { mutableStateOf<Drawable?>(null) }
        LaunchedEffect(picture) {
            try {
                player = decode(picture.replay, slice, picture.first).movie
            } catch (_: ViewerFailure) {
                onPlaybackFailure(picture)
            }
        }
        player
    } else picture.movie
    val paint = remember { Paint(Paint.FILTER_BITMAP_FLAG) }
    var frame by remember(movie) { mutableIntStateOf(0) }
    if (movie is Animatable && play) {
        // Drawable holds its callback weakly. Keep it for this visible tile.
        val handler = remember { Handler(Looper.getMainLooper()) }
        val callback = remember(movie) {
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
        DisposableEffect(movie) {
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
                scale(slice.width.toFloat() / movie.bounds.width(),
                    (slice.bottom - slice.top).toFloat() / movie.bounds.height())
                movie.draw(this)
            }
        }
    }
}
