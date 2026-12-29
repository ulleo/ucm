package com.ulleo.ucm.viewer.reader

import com.ulleo.ucm.viewer.shelf.ReadingProgress
import com.ulleo.ucm.viewer.shelf.ReadingStart
import com.ulleo.ucm.viewer.shelf.registration
import kotlin.math.roundToInt

internal enum class Layout { Whole, Width, Strip }

internal data class Slice(
    val pos: Position, val part: Int, val top: Int, val bottom: Int, val width: Int,
)

internal data class Viewport(val width: Int, val height: Int, val layout: Layout) {
    fun imageHeight(pos: Position): Int {
        val size = pos.size
        if (size.width <= 0 || size.height <= 0) return height
        val full = (width.toDouble() * size.height / size.width).roundToInt().coerceAtLeast(1)
        return if (layout == Layout.Whole) minOf(height, full) else full
    }

    fun imageWidth(pos: Position): Int {
        val size = pos.size
        return if (layout == Layout.Whole && size.height > 0) {
            (imageHeight(pos).toDouble() * size.width / size.height).roundToInt().coerceIn(1, width)
        } else width
    }

    // Both sides of a cut share the exact source row, rounded once in display space.
    fun slices(pos: Position, y: Int): List<Slice> {
        val size = pos.size
        val full = imageHeight(pos)
        val w = imageWidth(pos)
        fun edge(i: Int): Int {
            if (i == size.parts) return y + full
            val row = i.toLong() * size.height / size.parts
            val scale = if (layout == Layout.Whole) full.toDouble() / size.height.coerceAtLeast(1)
                else w.toDouble() / size.width.coerceAtLeast(1)
            return y + (row * scale).roundToInt()
        }
        return buildList {
            for (part in 0 until size.parts) {
                val top = edge(part)
                if (top >= height) break
                val bottom = edge(part + 1)
                if (bottom > 0 && bottom > top) add(Slice(pos, part, top, bottom, w))
            }
        }
    }

    fun bottom(pos: Position) = (imageHeight(pos) - height).coerceAtLeast(0)

    fun verticalStep(pos: Position, offset: Int, direction: Int): Int? {
        val next = (offset + (height * .8f * direction).roundToInt()).coerceIn(0, bottom(pos))
        return next.takeUnless { it == offset }
    }

    fun restore(pos: Position, start: ReadingStart, image: String): Int =
        if (layout == Layout.Strip && pos.book.member.registration == start.member.registration &&
            pos.page == start.page && image.isNotBlank() && image == start.imageId) {
            (imageHeight(pos) * start.offset.coerceIn(0f, 1f)).roundToInt()
        } else 0

    fun progress(pos: Position, offset: Int, image: String): ReadingProgress {
        val data = pos.book.data
        val full = imageHeight(pos)
        val strip = layout == Layout.Strip
        return ReadingProgress(
            pos.book.member.pathId, pos.book.member.bookId, pos.page, data.total, data.scan,
            finished = pos.page == data.total && (!strip || offset >= full - height),
            imageId = if (strip) image else "",
            offset = if (strip) (offset.toFloat() / full).coerceIn(0f, 1f) else 0f,
        )
    }
}
