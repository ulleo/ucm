package com.ulleo.ucm.viewer.reader

import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.shelf.ReadingStart
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

internal data class Scene(
    val pos: Position,
    val view: Viewport,
    val offset: Int,
    val tiles: List<Tile>,
    val boundary: Position? = null,
    val blocked: Position? = null,
) {
    val progress = view.progress(pos, offset, tiles.first().picture.imageId)
    private val last = tiles.last().slice
    val acrossChapters = last.pos.book != pos.book
    // Keep the top image for scrolling and resizing. History can reach the
    // bottom of a short final page while an earlier page is still at the top.
    val anchor = when {
        acrossChapters -> progress.copy(finished = false)
        last.pos.page != pos.page && last.pos.page == progress.total &&
            last.part == last.pos.size.parts - 1 && last.bottom <= view.height ->
            view.progress(last.pos, 0, tiles.last().picture.imageId)
        else -> progress
    }
    val strip get() = view.layout == Layout.Strip

    // Stay inside exactly the same authorized, visible parts. Let load handle
    // a part entering/leaving, a broken page or the next-chapter affordance.
    fun shifted(delta: Int): Scene? {
        if (!strip || blocked != null || boundary != null) return null
        val first = tiles.first().slice
        val bottom = view.height + delta
        if (delta !in first.top until first.bottom || bottom <= last.top || bottom > last.bottom) return null
        if (delta > 0 && bottom == last.bottom && last.part == last.pos.size.parts - 1 &&
            last.pos.page == last.pos.book.data.total) return null
        return copy(offset = offset + delta, tiles = tiles.map { (slice, picture) ->
            Tile(slice.copy(top = slice.top - delta, bottom = slice.bottom - delta), picture)
        })
    }
}

// Assemble the visible window first. A prepared page is never a drawable tile
// until the desktop authorizes this operation. Only still-visible tiles survive a scroll.
internal class ReadingWindow(
    private val reader: Reader,
    private val viewport: (Position) -> Viewport,
) {
    var requested: Position? = null
        private set

    suspend fun close() {
        requested = null
        reader.close()
    }

    suspend fun load(
        page: Position, offset: Int = 0, resume: ReadingStart? = null, previous: Scene? = null,
        offerNext: Boolean = false,
    ): Scene {
        requested = page
        val view = viewport(page)
        var scroll = offset
        val strip = view.layout == Layout.Strip
        if (resume != null && strip && resume.imageId.isNotEmpty()) {
            scroll = view.restore(page, resume, resume.imageId).coerceAtMost(view.imageHeight(page) - 1)
        }
        if (!strip) scroll = scroll.coerceIn(0, view.bottom(page))
        val tiles = mutableListOf<Tile>()
        var y = if (strip) -scroll else (view.height - view.imageHeight(page)).coerceAtLeast(0) / 2 - scroll
        var cursor = page
        var boundary: Position? = null
        while (y < view.height) {
            currentCoroutineContext().ensureActive()
            requested = cursor
            val firstTile = tiles.size
            for (slice in view.slices(cursor, y)) {
                val old = previous?.tiles?.find { it.slice.pos == cursor && it.slice.part == slice.part }
                val picture = old?.picture ?: try {
                    decode(reader.page(cursor, slice.part), slice)
                } catch (failure: ViewerFailure) {
                    if (failure.code != "bad_page" || !strip || firstTile == 0) throw failure
                    // Show the entire preceding tail before the next gesture
                    // attempts the broken page. Drop partial tiles of that page.
                    val tail = Scene(page, view, scroll, tiles.take(firstTile), blocked = cursor)
                    val gap = view.height - y
                    if (scroll < gap) return tail
                    return load(page, scroll - gap, previous = tail).copy(blocked = cursor)
                }
                if (tiles.isEmpty() && resume != null && scroll > 0 && resume.imageId != picture.imageId) {
                    return load(page)
                }
                tiles += Tile(slice, picture)
            }
            y += view.imageHeight(cursor)
            // An exact phone scroll can reach the chapter end without leaving
            // a gap. Offer the ordinary chapter there too, without requiring
            // an extra chapter lookup on first display or a resize.
            val atEnd = offerNext && cursor.page == cursor.book.data.total
            if (!strip || y > view.height || y == view.height && !atEnd) break
            val next = reader.turn(cursor, 1)
            if (next == null || viewport(next).layout != Layout.Strip) {
                boundary = next
                // At the end of a strip keep the bottom aligned with the screen.
                if (scroll > 0 && y < view.height) return load(page, (scroll - (view.height - y)).coerceAtLeast(0),
                    previous = Scene(page, view, scroll, tiles)).copy(boundary = next)
                break
            }
            cursor = next
        }
        if (tiles.isEmpty()) throw ViewerFailure("bad_page", "无法显示这一页")
        return Scene(page, view, scroll, tiles, boundary)
    }

    suspend fun scroll(from: Scene, delta: Int, tv: Boolean): Scene {
        if (delta > 0 && from.blocked != null) return load(from.blocked)
        if (tv && delta > 0 && from.progress.finished && from.boundary != null) {
            return reader.turn(from.pos, 1)?.let { load(it) } ?: from.copy(boundary = null)
        }
        var page = from.pos
        var top = from.offset + delta
        val view = from.view
        if (!from.strip) return load(page, top, previous = from)
        while (top < 0 || top >= view.imageHeight(page)) {
            val direction = if (top < 0) -1 else 1
            val next = reader.turn(page, direction)
            if (next == null || viewport(next).layout != Layout.Strip) {
                if (next != null && (tv || direction < 0)) return load(next)
                top = if (direction < 0) 0 else view.bottom(page)
                if (next != null) return load(page, top, previous = from).copy(boundary = next)
                break
            }
            if (direction < 0) top += view.imageHeight(next) else top -= view.imageHeight(page)
            page = next
        }
        return load(page, top, previous = from, offerNext = !tv && delta > 0)
    }

    suspend fun authorize(scene: Scene) {
        for (tile in scene.tiles) {
            requested = tile.slice.pos
            reader.check(tile.slice.pos, tile.slice.part)
        }
    }

    suspend fun prepare(scene: Scene, direction: Int) {
        if (direction > 0 && scene.blocked != null) return
        val edge = (if (direction > 0) scene.tiles.last() else scene.tiles.first()).slice
        val part = edge.part + direction
        if (part in 0 until edge.pos.size.parts) {
            reader.prefetch(edge.pos, part)
        } else {
            val crossing = edge.pos.page + direction !in 1..edge.pos.book.data.total
            try {
                val next = reader.turn(edge.pos, direction, prefetch = true) ?: return
                reader.prefetch(next, if (direction > 0) 0 else next.size.parts - 1)
            } catch (failure: ViewerFailure) {
                // An adjacent volume never invalidates the visible one.
                // The foreground turn rechecks it and decides whether to skip.
                if (!crossing) throw failure
            }
        }
    }
}
