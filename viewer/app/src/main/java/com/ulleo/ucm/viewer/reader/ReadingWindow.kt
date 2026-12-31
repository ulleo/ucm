package com.ulleo.ucm.viewer.reader

import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingStart
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

internal data class Scene(
    val pos: Position,
    val view: Viewport,
    val offset: Int,
    val tiles: List<Tile>,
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
    val filledHeight get() = minOf(view.height, last.bottom)

    // Stay inside exactly the same authorized, visible parts. Let load handle
    // a part entering/leaving or a broken page.
    fun shifted(delta: Int): Scene? {
        if (view.layout == Layout.Whole || blocked != null) return null
        val first = tiles.first().slice
        val bottom = view.height + delta
        if (delta !in first.top until first.bottom || bottom <= last.top || bottom > last.bottom) return null
        return copy(offset = offset + delta, tiles = tiles.map { (slice, picture) ->
            Tile(slice.copy(top = slice.top - delta, bottom = slice.bottom - delta), picture)
        })
    }
}

// Only verified data from the current session can become a drawable tile.
// Reuse still-visible tiles when rebuilding the window during a scroll.
internal class ReadingWindow(
    private val reader: Reader,
    private val viewport: () -> Viewport,
) {
    var requested: Position? = null
        private set
    var failedToOpenChapter = false
        private set

    // A size check can fail before load gets a chance to set requested.
    // An unopened chapter has no reliable page number yet.
    fun beginRequest() {
        requested = null
        failedToOpenChapter = false
    }

    suspend fun resolve(target: Position): Position {
        requested = target
        return reader.jump(target, target.page)
    }

    suspend fun turn(from: Position, direction: Int): Position? {
        val page = from.page + direction
        if (page in 1..from.book.data.total) return resolve(from.copy(page = page))
        return openChapter(manual = false) { reader.turn(from, direction) }
    }

    suspend fun chapter(member: Member) = openChapter(manual = true) { reader.chapter(member) }

    // Opening a chapter and fetching its first visible page have different
    // retry destinations. Only the former can leave us in the old chapter.
    private suspend fun <T> openChapter(manual: Boolean, open: suspend () -> T): T {
        beginRequest()
        return try {
            open()
        } catch (error: ViewerFailure) {
            currentCoroutineContext().ensureActive()
            failedToOpenChapter = error.code in setOf("offline", "busy", "retry") ||
                manual && error.code == "unavailable"
            throw error
        }
    }

    suspend fun close() {
        beginRequest()
        reader.close()
    }

    suspend fun load(
        page: Position, offset: Int = 0, resume: ReadingStart? = null, previous: Scene? = null,
        joined: MutableMap<Position, Position>? = null,
    ): Scene {
        requested = page
        val view = viewport()
        var scroll = offset
        val strip = view.layout == Layout.Strip
        if (resume != null && strip && resume.imageId.isNotEmpty()) {
            scroll = view.restore(page, resume, resume.imageId).coerceAtMost(view.imageHeight(page) - 1)
        }
        if (!strip) scroll = scroll.coerceIn(0, view.bottom(page))
        val tiles = mutableListOf<Tile>()
        var y = if (strip) -scroll else (view.height - view.imageHeight(page)).coerceAtLeast(0) / 2 - scroll
        var cursor = page
        suspend fun tail(failure: ViewerFailure, firstTile: Int): Scene {
            if (!strip || firstTile == 0) throw failure
            // An initial short page must remain readable even if the next
            // page is offline. A transient scroll failure keeps its retry offset.
            val gap = view.height - y
            // Resuming exactly at the bottom can leave no unread tail. Don't
            // consume a forward step just to realign the same visible rows.
            if (previous?.pos == page && previous.view == view &&
                scroll > previous.offset && scroll - gap <= previous.offset) throw failure
            if (failure.code != "bad_page" &&
                (scroll >= gap || failure.code !in setOf("busy", "retry", "offline"))) throw failure
            // Auto-fill can fail before the next chapter has even opened.
            // Leave the short last image in place until an explicit turn.
            val blocked = requested
            if (blocked == null && joined != null) throw failure
            return alignTail(Scene(page, view, scroll, tiles.take(firstTile), blocked = blocked), gap)
        }
        while (y < view.height) {
            currentCoroutineContext().ensureActive()
            requested = cursor
            val firstTile = tiles.size
            for (slice in view.slices(cursor, y)) {
                val old = previous?.tiles?.find { it.slice.pos == cursor && it.slice.part == slice.part }
                val picture = old?.picture ?: try {
                    reader.picture(slice)
                } catch (failure: ViewerFailure) {
                    return tail(failure, firstTile)
                }
                if (tiles.isEmpty() && resume != null && scroll > 0 && resume.imageId != picture.imageId) {
                    return load(page)
                }
                tiles += Tile(slice, picture)
            }
            y += view.imageHeight(cursor)
            if (!strip || y >= view.height) break
            val next = try {
                joined?.get(cursor) ?: turn(cursor, 1)?.also { joined?.put(cursor, it) }
            } catch (failure: ViewerFailure) {
                return tail(failure, tiles.size)
            }
            if (next == null) {
                // A manually opened short tail can already have empty space.
                // Only correct space introduced by this movement.
                val bottom = if (joined != null && previous != null) previous.filledHeight else view.height
                if (scroll > 0 && y < bottom) return load(page, (scroll - (bottom - y)).coerceAtLeast(0),
                    previous = Scene(page, view, scroll, tiles), joined = joined)
                break
            }
            cursor = next
        }
        if (tiles.isEmpty()) throw ViewerFailure("bad_page", "无法显示这一页")
        return Scene(page, view, scroll, tiles)
    }

    suspend fun scroll(from: Scene, delta: Int): Scene {
        if (delta > 0 && from.blocked != null) return load(resolve(from.blocked))
        var page = from.pos
        var top = from.offset + delta
        val view = from.view
        if (!from.strip) return load(page, top, previous = from)
        // Reuse only the links already visible (authorized by the current
        // gesture) or confirmed while walking this frame. In particular,
        // moving the top over a visible seam must not reopen the lower book.
        val joined = mutableMapOf<Position, Position>()
        for (i in 1 until from.tiles.size) {
            val previous = from.tiles[i - 1].slice.pos
            val next = from.tiles[i].slice.pos
            if (previous != next) joined[previous] = next
        }
        val crossed = mutableListOf<Position>()
        while (top < 0 || top >= view.imageHeight(page)) {
            val direction = if (top < 0) -1 else 1
            val next = if (direction < 0) turn(page, -1) else joined[page] ?: turn(page, 1)
            if (next == null) {
                top = if (direction < 0) 0 else view.bottom(page)
                break
            }
            if (direction < 0) {
                joined[next] = page
                top += view.imageHeight(next)
            } else {
                crossed += page
                joined[page] = next
                top -= view.imageHeight(page)
            }
            page = next
        }
        val result = load(page, top, previous = from, joined = joined)
        val gap = from.filledHeight - result.tiles.last().slice.bottom
        if (crossed.isEmpty() || gap <= 0 || result.blocked != null) return result
        // A large step can reach a final chapter shorter than a screen.
        // Backfill with the actual preceding heights, without pulling in any
        // chapter before an explicit start, jump or manually selected page.
        top = result.offset - gap
        while (top < 0 && crossed.isNotEmpty()) {
            page = crossed.removeAt(crossed.lastIndex)
            top += view.imageHeight(page)
        }
        val visible = from.copy(tiles = from.tiles + result.tiles)
        return load(page, top.coerceAtLeast(0), previous = visible, joined = joined)
    }

    private suspend fun alignTail(visible: Scene, gap: Int): Scene {
        if (visible.offset < gap) return visible
        return load(visible.pos, visible.offset - gap, previous = visible).copy(blocked = visible.blocked)
    }

    // Keep the strip's other players and exact offset across chapters.
    // A manual retry can happen after the other visible books have expired.
    suspend fun reload(scene: Scene, tile: Tile): Scene {
        if (scene.tiles.size > 1) authorize(scene)
        val slice = tile.slice
        requested = slice.pos
        reader.discard(slice.pos, slice.part)
        val replacement = try {
            tile.copy(picture = reader.picture(slice))
        } catch (failure: ViewerFailure) {
            if (failure.code != "bad_page" || !scene.strip || scene.tiles.first() === tile) throw failure
            val tail = scene.copy(tiles = scene.tiles.takeWhile { it !== tile }, blocked = slice.pos)
            return alignTail(tail, scene.view.height - slice.top)
        }
        return scene.copy(tiles = scene.tiles.map { if (it === tile) replacement else it })
    }

    suspend fun authorize(scene: Scene) {
        if (reader.ready(scene)) return
        // The tiles in this scene have already passed individual page/part
        // checks. Revalidate each open book once, even across a long strip.
        val visible = scene.tiles.distinctBy { it.slice.pos.book }
        for (tile in visible) {
            requested = tile.slice.pos
            reader.recheckVisible(scene, tile.slice)
        }
    }

    suspend fun prepare(scene: Scene, ahead: Int = 3) {
        if (ahead <= 0) return
        val order = Reader.PrefetchOrder(scene)
        val visible = scene.tiles.mapTo(mutableSetOf()) { it.slice.pos.book }
        scene.blocked?.let { visible += it.book }
        // Page and part numbers define the order, even after a backward jump.
        suspend fun neighbour(edge: Slice, step: Int, distance: Int = 1): Slice? {
            val immediate = distance == 1
            val part = edge.part + step
            val next = if (part in 0 until edge.pos.size.parts) edge.copy(part = part) else {
                val pos = reader.turn(edge.pos, step, prefetch = true) ?: return null
                if (pos.book !== edge.pos.book) {
                    // The cursor can span many one-page chapters. Only its
                    // current book needs to stay open beyond the neighbours.
                    reader.retain(visible, prefetch = true, cursor = pos.book)
                    currentCoroutineContext().ensureActive()
                }
                edge.copy(pos = pos, part = if (step > 0) 0 else pos.size.parts - 1)
            }
            reader.prefetch(next.pos, next.part, if (immediate) scene.view.imageWidth(next.pos) else 0,
                distant = distance > 3, order = order)
            return next
        }

        // A transient miss in one direction must not prevent the other edge
        // from warming up. Session invalidation is handled by ReaderState.
        suspend fun immediate(edge: Slice, step: Int) = try {
            neighbour(edge, step)
        } catch (e: ViewerFailure) {
            currentCoroutineContext().ensureActive()
            if (e.code !in setOf("busy", "retry", "offline", "bad_page")) throw e
            null
        }
        try {
            var cursor = if (scene.blocked == null) immediate(scene.tiles.last().slice, 1) else null
            immediate(scene.tiles.first().slice, -1)
            for (distance in 2..ahead) cursor = neighbour(cursor ?: return, 1, distance)
        } finally {
            reader.retain(visible, prefetch = true)
        }
    }
}
