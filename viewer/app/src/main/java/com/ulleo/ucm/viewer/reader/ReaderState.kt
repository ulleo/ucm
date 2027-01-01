package com.ulleo.ucm.viewer.reader

import android.content.SharedPreferences
import android.os.SystemClock
import android.view.ViewConfiguration
import androidx.compose.animation.core.animate
import androidx.compose.animation.core.tween
import androidx.compose.foundation.gestures.FlingBehavior
import androidx.compose.foundation.gestures.ScrollScope
import androidx.compose.runtime.*
import androidx.core.content.edit
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.unit.IntSize
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingProgress
import com.ulleo.ucm.viewer.shelf.ReadingStart
import com.ulleo.ucm.viewer.shelf.registration
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first
import kotlin.math.abs
import kotlin.math.roundToInt

internal enum class ReadingMode(val label: String) {
    Auto("自动识别"), Pages("左右翻页"), Strip("上下连读")
}

internal fun Member.caption(): String = when {
    special -> "特典 · $title"
    chapter.isNotBlank() -> "第 ${chapter} 章 · $title"
    else -> title
}

internal class ReaderState(
    private val scope: CoroutineScope,
    private val remote: ViewerRemote,
    private val prefs: SharedPreferences,
    private val start: ReadingStart,
    private val tv: Boolean,
    clock: () -> Long = System::nanoTime,
    pageCache: PageCache? = null,
    prefetchAhead: Int = 3,
    private val onProgress: (ReadingProgress) -> Unit,
) {
    private val reader = Reader(remote, start, tv, pageCache, clock)
    private val window = ReadingWindow(reader, ::viewport)
    private var bounds = IntSize.Zero
    private var targetSize = IntSize.Zero
    private var work: Job? = null
    private var restoring: Slice? = null
    private var ahead: Job? = null
    private var preloadDistance = prefetchAhead
    private var message: Job? = null
    private var retryAction: (suspend () -> Unit)? = null
    private var lastDrawn: Scene? = null
    private data class Failure(val issue: ViewerFailure, val target: Position?, val retrying: Boolean = false)
    private var failure by mutableStateOf<Failure?>(null)
    private class Replacement(val issue: ViewerFailure, val resume: ReadingStart)
    private var replacement: Replacement? = null
    private var forward = 1
    private val widthKey = if (tv) "tv/width" else "width"
    var wide by mutableStateOf(prefs.getBoolean(widthKey, false))
        private set
    private class ChapterFailure(val message: String, val scroll: Float, val retry: suspend () -> Unit)
    private var chapterFailure by mutableStateOf<ChapterFailure?>(null)
    val chapterIssue get() = chapterFailure?.message

    var foreground by mutableStateOf(false)
    var layoutScene by mutableStateOf<Scene?>(null)
        private set
    var scene by mutableStateOf<Scene?>(null)
        private set
    private var showTools by mutableStateOf(false)
    var tools: Boolean
        get() = showTools
        set(value) {
            if (value) chapterFailure = null
            showTools = value
        }
    var loading by mutableStateOf(false)
    val problem get() = failure?.takeUnless { it.retrying }?.issue
    val retryIssue get() = failure?.issue
    val retrying get() = failure?.retrying == true
    val onErrorPage get() = failure != null
    var notice by mutableStateOf("")
    var volume by mutableStateOf(prefs.getBoolean("volume", false))
    var smoothVolume by mutableStateOf(!tv && prefs.getBoolean("smoothVolume", false))
        private set
    var dynamicRefresh by mutableStateOf(!tv && prefs.getBoolean("dynamicRefresh", true))
        private set
    private var refreshTimeout by mutableStateOf<Job?>(null)
    private var refreshUntil = 0L
    val highRefreshRequested get() = refreshTimeout != null
    var zoom by mutableFloatStateOf(1f)
    var pan by mutableStateOf(Offset.Zero)
    var drag by mutableFloatStateOf(0f)
    var preview by mutableStateOf<Scene?>(null)
    var dragging = 0
    private var previewFailed = false
    private var pendingScroll by mutableFloatStateOf(0f)
    // A page number can be reached before its dimensions or pixels arrive.
    // Keep unverified positions out of Scene, playback and reading history.
    var placeholder by mutableStateOf<Position?>(null)
        private set
    // Direct seeks change the logical page immediately. Until its pixels
    // arrive, leave the verified image in place, never a skipped/error page.
    var keepPage by mutableStateOf(false)
        private set
    var placeholderOffset by mutableFloatStateOf(0f)
        private set
    // Keep the distance to the last real tiles while they can still be
    // reached by reversing a scroll. A slider jump has no such origin.
    private var stripTravel: Float? = null
    private var stripLoad: Job? = null
    private var releaseSlide: Job? = null

    // Only translate the tiles already on screen. A check in flight must
    // neither expose the adjacent part nor move the saved reading position.
    val stripPreview: Float get() {
        val current = scene ?: return 0f
        // Releasing a hold can discard the pending frame. Keep the last
        // drawn position while it loads so the strip never snaps back.
        if (problem != null || keyFrameLoad != null) return 0f
        if (current.view.layout == Layout.Width) {
            val min = current.tiles.first().slice.top.coerceAtMost(0)
            val max = (current.tiles.last().slice.bottom - current.view.height).coerceAtLeast(0)
            return pendingScroll.coerceIn(min.toFloat(), max.toFloat())
        }
        if (!current.strip) return 0f
        return current.limitScroll(pendingScroll)
    }

    private fun Scene.limitScroll(distance: Float): Float {
        val first = tiles.first().slice
        val last = tiles.last().slice
        val height = view.height
        val atStart = first.part == 0 && first.pos.page == 1 && first.pos.book.member == members.firstOrNull { it.readable }
        val atEnd = last.part + 1 == last.pos.size.parts && last.pos.page == last.pos.book.data.total &&
            last.pos.book.member == members.lastOrNull { it.readable }
        val lower = if (atStart) first.top.coerceAtMost(0) else first.top - height
        val upper = if (atEnd || blocked != null)
            (last.bottom - height).coerceAtLeast(0) else last.bottom
        return distance.coerceIn(lower.toFloat(), upper.toFloat())
    }

    // Signed amount of empty space at the leading (-) or trailing (+) edge.
    val gap: Float get() {
        val frame = scene ?: return 0f
        if (!frame.strip) return if (preview == null) -translation else 0f
        val shift = stripPreview
        return if (shift < 0f) (shift - frame.tiles.first().slice.top).coerceAtMost(0f)
        else if (shift > 0f) (shift + frame.view.height - frame.tiles.last().slice.bottom).coerceAtLeast(0f)
        else 0f
    }

    // The released turn owns its authorization until it completes. A second
    // finger stroke has its own origin, independent of the settling animation.
    private var turning = false
    private var queuedTurns = 0
    private var followDrag by mutableFloatStateOf(0f)
    // Give a small initial movement visual feedback. No request, page turn
    // or tap decision until Android's normal touch slop has been crossed.
    var initialDrag by mutableFloatStateOf(0f)
    private var committedDrag by mutableFloatStateOf(0f)
    val translation: Float get() {
        val width = bounds.width.toFloat()
        val distance = drag + committedDrag + followDrag
        // At most one adjacent scene can be verified at a time.
        if (preview == null) return distance.coerceIn(-width, width)
        return if (drag < 0) distance.coerceIn(-width, 0f) else distance.coerceIn(0f, width)
    }
    val stroke get() = if (turning) followDrag else drag

    private fun clearTurns() {
        releaseSlide?.cancel()
        turning = false
        queuedTurns = 0
        followDrag = 0f
    }

    private var gesture = 0L
    private var authorizedGesture = -1L
    private var blockedGesture = -1L
    private var savePosition: Job? = null
    private var pendingPosition: ReadingProgress? = null

    val members get() = reader.order
    // Keep the last verified scene for retrying a scroll or release. Its
    // pixels and position are never the contents of the failed page.
    val page: Position? get() {
        val error = failure ?: return placeholder ?: layoutScene?.pos
        return when (error.issue.code) {
            "bad_page", "busy", "retry", "offline", "invalid" -> error.target
            else -> null
        }
    }
    val index get() = members.indexOfFirst { it.bookId == page?.book?.member?.bookId }

    // Reader.start may skip an unavailable book. Only the first book we
    // actually open supplies the initial preference and the result for Auto.
    private var autoStrip: Boolean? = null
    var mode by mutableStateOf(ReadingMode.Auto)
        private set
    val strip get() = mode == ReadingMode.Strip || mode == ReadingMode.Auto && autoStrip == true

    private fun modeKey(member: Member): String {
        val book = with(remote.library) { "${remote.computerId}/$workspaceId/$targetId/${member.registration}" }
        return if (tv) "tv/$book" else book
    }

    private fun viewport(): Viewport {
        val layout = when {
            strip -> Layout.Strip
            wide -> Layout.Width
            else -> Layout.Whole
        }
        return Viewport(bounds.width, bounds.height, layout)
    }

    fun resize(size: IntSize) {
        if (size == targetSize || size.width == 0 || size.height == 0) return
        stopFling()
        targetSize = size
        fitWindow()
    }

    private fun fitWindow() {
        if (!foreground || targetSize == IntSize.Zero || problem != null || work?.isActive == true || dragging != 0) return
        val current = scene
        if (current == null) {
            bounds = targetSize
            startReading()
        } else if (current.needsResize()) submit()
    }

    private fun Scene.needsResize() = view.width != targetSize.width || view.height != targetSize.height ||
        view.layout != viewport().layout

    // Hiding the system bars changes the viewport on every animation frame.
    // Finish any drag in its original coordinates, then fit the latest size
    // using only the pictures already on screen and any newly requested parts.
    private suspend fun fitScene() {
        while (dragging == 0) {
            val current = scene ?: return
            if (!current.needsResize()) return
            // A larger strip can open books at either edge of the old
            // prefetch window. Let the foreground own those sessions first.
            if (current.strip) ahead?.cancel()
            bounds = targetSize
            // Backgrounding can cancel a mode change before its new tiles arrive.
            val previous = current.takeIf { it.view.layout == viewport().layout }
            display(window.load(current.pos, resume = current.location(), previous = previous))
        }
    }

    private fun startReading() = submit { displayStart(reader.start(), start) }

    private suspend fun displayStart(pos: Position, resume: ReadingStart) {
        if (autoStrip == null) {
            autoStrip = pos.book.data.strip
            val saved = prefs.getString(modeKey(pos.book.member), null)
            mode = ReadingMode.entries.firstOrNull { it.name == saved } ?: ReadingMode.Auto
        }
        display(window.load(pos, resume = resume))
    }

    private fun Scene.location() = ReadingStart(
        start.seriesId, pos.book.member, pos.page, progress.imageId, progress.offset,
    )

    fun hint(text: String) {
        message?.cancel()
        notice = text
        message = scope.launch { delay(1800); notice = "" }
    }

    private fun submit(
        start: CoroutineStart = CoroutineStart.DEFAULT, cancelPrefetch: Boolean = true,
        playback: Slice? = null, action: (suspend () -> Unit)? = null,
    ) {
        chapterFailure = null
        if (turning) {
            clearTurns()
            resetDrag()
        }
        if (work?.isActive == true && problem == null) pendingScroll = 0f
        work?.cancel()
        if (action != null && cancelPrefetch) ahead?.cancel()
        loading = false
        failure = if (placeholder == null) failure?.copy(retrying = true) else null
        window.beginRequest()
        restoring = playback
        retryAction = action
        work = scope.launch(start = start) {
            // A cancelled loading indicator must not keep work active and
            // swallow the first scroll after the scene has been displayed.
            val request = coroutineContext.job
            val timer = scope.launch {
                delay(500)
                if (request.isActive) loading = true
            }
            try {
                action?.invoke()
                fitScene()
                ensureActive()
                failure = null
                retryAction = null
            } catch (cancel: CancellationException) {
                throw cancel
            } catch (error: Exception) {
                ensureActive()
                val issue = error as? ViewerFailure ?: ViewerFailure("invalid", "无法读取页面，请重试")
                reject(issue, window.requested)
            } finally {
                timer.cancel()
                // A cancelled strip can have crossed several short chapters
                // without committing a frame. Release its claims even when
                // the reversal lands exactly on the original position.
                if (reader.holdsSessions(request)) retainWindow()
                if (isActive) {
                    restoring = null
                    loading = false
                    if (problem != null || preview != null) retainWindow()
                    // A resize or volume step can finish after finger-up.
                    // Drain any coalesced movement without waiting for a new touch.
                    if (problem == null && turning) {
                        work = null
                        continueTurns()
                    } else if (problem == null && scene?.view?.layout != Layout.Whole && abs(pendingScroll) >= 1f) {
                        work = null
                        scroll(0f)
                    }
                }
            }
        }
    }

    private suspend fun retainWindow() {
        reader.retain(buildSet {
            scene?.tiles?.forEach { add(it.slice.pos.book) }
            scene?.blocked?.let { add(it.book) }
            preview?.tiles?.forEach { add(it.slice.pos.book) }
            failure?.target?.let { add(it.book) }
        })
    }

    private suspend fun display(next: Scene) {
        currentCoroutineContext().ensureActive()
        failure = null
        placeholder = null
        keepPage = false
        placeholderOffset = 0f
        stripTravel = null
        val before = scene
        if (before != null && before.pos.book != next.pos.book) {
            hint(next.pos.book.member.caption())
        }
        if (before?.pos != next.pos || before.view != next.view) {
            zoom = 1f
            pan = Offset.Zero
        }
        reader.visibleBook = next.pos.book.takeUnless { next.acrossChapters }
        layoutScene = next
        scene = next
        replacement = null
        resetDrag()
        retainWindow()
    }

    fun tileVisible(layout: Scene, slice: Slice): Boolean {
        if (placeholder != null && !keepPage) return false
        if (!layout.strip) {
            // A narrow picture can leave a landscape viewport before the page does.
            val width = layout.view.width
            val center = width / 2f
            val left = center + pan.x + translation - slice.width * zoom / 2
            return left < width && left + slice.width * zoom > 0f
        }
        val current = scene ?: return false
        val shift = current.offset - layout.offset + stripPreview
        return slice.bottom > shift && slice.top - shift < current.view.height
    }

    val firstFramePage: Position? get() {
        val layout = layoutScene ?: return null
        if (onErrorPage || placeholder != null) return null
        return layout.tiles.firstOrNull { it.picture.firstFrameOnly && tileVisible(layout, it.slice) }?.slice?.pos
    }

    // Called after the window's content has actually been drawn. A preview,
    // failed navigation or an animation frame never advances reading history.
    fun shown(drawn: Scene) {
        if (drawn !== scene || !foreground || drawn === lastDrawn || onErrorPage || placeholder != null) return
        // An intermediate seam can already be off screen when its load
        // finishes. Only record the settled set of visible tiles.
        if (drawn.strip && abs(pendingScroll) >= 1f) return
        if (!drawn.strip && !tileVisible(drawn, drawn.tiles.first().slice)) return
        val previous = lastDrawn
        val last = previous?.anchor
        lastDrawn = drawn
        // In a strip, every visible chapter has been read. Save the top
        // chapter last so returning to this viewport restores the exact seam.
        var added = false
        if (drawn.acrossChapters) {
            for (tile in drawn.tiles.distinctBy { it.slice.pos.book }) {
                val chapter = tile.slice.pos
                if (chapter.book == drawn.pos.book || previous?.tiles?.any { it.slice.pos.book == chapter.book } == true) continue
                val mark = drawn.view.progress(chapter, 0, tile.picture.imageId)
                val bottom = tile.slice.top + drawn.view.imageHeight(chapter)
                onProgress(mark.copy(finished = mark.finished && bottom <= drawn.view.height))
                added = true
            }
        }
        if (last != drawn.anchor || added) {
            // Persist page changes immediately. Coalesce motion within a strip
            // instead of rewriting device preferences on every display frame.
            pendingPosition = drawn.anchor
            if (added || last?.registration != drawn.anchor.registration || last.page != drawn.anchor.page ||
                last.finished != drawn.anchor.finished) flush()
            else if (savePosition?.isActive != true) savePosition = scope.launch { delay(180); flush() }
        }
        // A queued turn is already fetching this neighbour.
        if (queuedTurns != 0 || followDrag != 0f || drawn.samePictures(previous) && ahead?.isCancelled != true) return
        prepare(drawn)
    }

    fun setPrefetchAhead(count: Int) {
        if (preloadDistance == count) return
        preloadDistance = count
        ahead?.cancel()
        val current = scene ?: return
        if (foreground && current === lastDrawn && !onErrorPage && placeholder == null && !turning && dragging == 0) {
            prepare(current)
        }
    }

    private fun prepare(drawn: Scene) {
        ahead?.cancel()
        if (preloadDistance == 0) return
        ahead = scope.launch {
            if (drawn.strip) delay(110)
            try {
                window.prepare(drawn, preloadDistance)
            } catch (cancel: CancellationException) {
                throw cancel
            } catch (e: ViewerFailure) {
                // Defer the error to an actual foreground fetch. A definitive
                // session or edition failure also invalidates the neighbours.
                ensureActive()
                if (e.code in setOf("updated", "expired", "unavailable")) reader.clearPrepared()
            } catch (_: Exception) {
                // Surface invalid responses if a foreground request still fails.
            }
        }
    }

    private fun Scene.samePictures(other: Scene?) = other != null && tiles.size == other.tiles.size &&
        tiles.indices.all { tiles[it].picture === other.tiles[it].picture }

    fun flush() {
        pendingPosition?.let(onProgress)
        pendingPosition = null
    }

    private var keyRepeat: Job? = null
    private var heldKey: Pair<Int, Boolean>? = null
    private var pendingStripTap = false
    private var keyFrameLoad: Job? = null

    fun releaseKey() {
        heldKey = null
        pendingStripTap = false
        keyRepeat?.cancel()
        keyRepeat = null
        cancelFrameLoad(keyFrameLoad)
        keyFrameLoad = null
    }

    private fun scrollByKey(direction: Int) {
        // Recheck visible parts on a new step, but don't restart a pending seam.
        if (work?.isActive != true) gesture++
        scroll((bounds.height * .8f).roundToInt() * direction.toFloat())
    }

    private fun keyPosition() = placeholder?.let { it to placeholderOffset }
        ?: scene?.let { it.pos to (it.offset + stripPreview) }

    private fun canScrollByKey() = foreground && !onErrorPage && scene?.strip == true &&
        (if (tv) !tools else volume && smoothVolume)

    private suspend fun scrollWhileHeld(direction: Int) {
        delay(180)
        pendingStripTap = false
        // Finish an earlier tap first. The entire hold is one gesture, so
        // scrolling across a chapter does not recheck each book every frame.
        work?.join()
        gesture++
        // A volume key doesn't get Android's temporary touch boost.
        noteMotion()
        var last = withFrameNanos { it }
        var remainder = 0f
        while (true) {
            val now = withFrameNanos { it }
            if (!canScrollByKey()) break
            val elapsed = (now - last).coerceIn(0L, 64_000_000L)
            last = now
            if (work?.isActive == true) continue
            val before = scene ?: break
            remainder += before.view.height * .8f * elapsed / 1_000_000_000f
            val pixels = remainder.toInt()
            if (pixels == 0) continue
            remainder -= pixels
            noteMotion()
            scroll(direction * pixels.toFloat(), held = true)
            // Don't queue distance behind a slow check or skip an unread page.
            keyFrameLoad = work?.takeIf { it.isActive }
            keyFrameLoad?.join()
            keyFrameLoad = null
            val after = scene ?: break
            if (blockedGesture == gesture || after.pos == before.pos && after.offset == before.offset) break
        }
    }

    fun readingKey(direction: Int, down: Boolean, repeat: Int, vertical: Boolean = false, cancelled: Boolean = false) {
        val key = direction to vertical
        if (!down) {
            if (heldKey == key) {
                val tap = pendingStripTap && !cancelled && canScrollByKey()
                releaseKey()
                if (tap) scrollByKey(direction)
            }
            return
        }
        // A single timer owns the hold, independent of Android key repeats.
        if (repeat != 0 || heldKey == key) return
        releaseKey()
        if (!foreground) return
        if (onErrorPage || scene == null) return step(direction, vertical)
        heldKey = key
        if ((!tv || vertical) && canScrollByKey()) {
            stopFling()
            pendingStripTap = true
            keyRepeat = scope.launch { scrollWhileHeld(direction) }
            return
        }
        fun advance() {
            if (tv) return step(direction, vertical)
            stopFling()
            if (scene?.strip == true) scrollByKey(direction) else tapPage(direction)
        }
        var previous = keyPosition()
        advance()
        var request = work
        keyRepeat = scope.launch {
            delay(ViewConfiguration.getLongPressTimeout().toLong())
            while (foreground && (if (tv) !tools else volume) && problem == null) {
                // A placeholder or partial strip movement already counts as
                // a step. Wait only when the next position is still unknown.
                if (keyPosition() == previous) request?.join()
                val current = keyPosition() ?: break
                if (problem != null || work !== request || current == previous) break
                previous = current
                advance()
                request = work
                delay(300)
            }
        }
    }

    fun toggleVolume() {
        releaseKey()
        volume = !volume
        prefs.edit { putBoolean("volume", volume) }
    }

    fun toggleSmoothVolume() {
        releaseKey()
        smoothVolume = !smoothVolume
        prefs.edit { putBoolean("smoothVolume", smoothVolume) }
    }

    fun selectRefresh(enabled: Boolean) {
        if (tv || dynamicRefresh == enabled) return
        dynamicRefresh = enabled
        if (!enabled) clearRefresh()
        prefs.edit { putBoolean("dynamicRefresh", enabled) }
    }

    // One timer per motion, not one per frame. Bridge the gap from a drag
    // to its fling, but let a stationary finger or a slow page go idle.
    private fun noteMotion() {
        if (!dynamicRefresh || !foreground) return
        refreshUntil = SystemClock.uptimeMillis() + 200
        if (highRefreshRequested) return
        refreshTimeout = scope.launch {
            while (true) {
                val remaining = refreshUntil - SystemClock.uptimeMillis()
                if (remaining <= 0) break
                delay(remaining)
            }
            refreshTimeout = null
        }
    }

    private fun clearRefresh() {
        refreshTimeout?.cancel()
        refreshTimeout = null
    }

    fun layout(mode: ReadingMode? = null) {
        val page = page ?: return
        if (mode != null) {
            // The selected mode may have been inherited from another chapter.
            val key = modeKey(page.book.member)
            prefs.edit {
                if (mode == ReadingMode.Auto) remove(key) else putString(key, mode.name)
            }
            if (mode == this.mode) return
        }
        releaseKey()
        stopFling()
        pendingScroll = 0f
        if (mode != null) {
            val wasStrip = strip
            this.mode = mode
            if (wasStrip == strip) return
        } else {
            if (strip) return
            wide = !wide
            prefs.edit { putBoolean(widthKey, wide) }
        }
        submit { display(window.load(window.resolve(page))) }
    }

    fun chapter(member: Member) {
        releaseKey()
        stopFling()
        pendingScroll = 0f
        if (tv) tools = false
        submit { display(window.load(window.chapter(member))) }
    }

    fun jump(page: Int) {
        releaseKey()
        stopFling()
        val from = this.page ?: return
        if (tv) tools = false
        if (page == from.page || page !in 1..from.book.data.total) return
        forward = page.compareTo(from.page)
        seek(from.copy(page = page))
    }

    fun tapPage(direction: Int) {
        if (onErrorPage) return step(direction)
        if (turning) {
            queuedTurns += direction
            return
        }
        val from = placeholder ?: scene?.pos ?: return
        val page = from.page + direction
        if (page !in 1..from.book.data.total) return step(direction)
        forward = direction
        seek(from.copy(page = page), fromBottom = direction < 0)
    }

    private fun seek(target: Position, offset: Float = 0f, travel: Float? = null, fromBottom: Boolean = false) {
        keepPage = travel == null && !onErrorPage && scene != null && scene === lastDrawn &&
            (placeholder == null || keepPage)
        clearTurns()
        resetDrag()
        if (!keepPage) {
            zoom = 1f
            pan = Offset.Zero
        }
        pendingScroll = 0f
        placeholder = target
        placeholderOffset = offset
        stripTravel = travel
        if (travel != null && work?.isActive == true && work === stripLoad && window.requested == target) {
            // The partial gap has become a whole page. Keep its transfer.
            coastLoad = null
            retryAction = { loadTarget(target) }
            return
        }
        submit(start = CoroutineStart.UNDISPATCHED) { loadTarget(target, fromBottom = fromBottom) }
    }

    private suspend fun loadTarget(target: Position, previous: Scene? = null, fromBottom: Boolean = false) {
        val page = window.resolve(target)
        val view = viewport()
        // The finger can keep moving while a part is in flight.
        fun top(): Int {
            val start = if (fromBottom || (stripTravel ?: 0f) < 0f) view.bottom(page) else 0
            return (start + placeholderOffset.toInt()).coerceIn(0, view.imageHeight(page) - 1)
        }
        var offset = top()
        var loaded = window.load(page, offset, previous = previous)
        while (offset != top()) {
            offset = top()
            loaded = window.load(page, offset, previous = loaded)
        }
        display(loaded)
    }

    private suspend fun next(from: Position, direction: Int): Scene? {
        val to = window.turn(from, direction) ?: return null
        val view = viewport()
        return window.load(to, if (direction < 0) view.bottom(to) else 0)
    }

    private fun edge(direction: Int, visible: Scene? = null) {
        // The title tracks the top, but a short final chapter can already
        // be completely visible below it.
        val last = visible?.tiles?.last()?.slice?.pos?.book?.orderIndex ?: index
        hint(when {
            direction < 0 -> "已到开头"
            last < members.lastIndex -> "后续章节暂不可读，等待更新"
            onErrorPage -> "已到末页"
            else -> "已读完"
        })
    }

    // An outward stroke on the first or last placeholder must not cancel
    // its only load. Adjacent chapters still need the normal eligibility check.
    private fun Position.atEdge(direction: Int) =
        page + direction !in 1..book.data.total && !hasAdjacentChapter(direction)

    private fun Position.hasAdjacentChapter(direction: Int): Boolean {
        val current = members.indexOfFirst { it.bookId == book.member.bookId }
        return members.indices.any { (it - current) * direction > 0 && members[it].readable }
    }

    private var chapterTurn: Job? = null

    fun step(direction: Int, vertical: Boolean = false) {
        stopFling()
        if (!foreground) return
        chapterFailure = null
        if (onErrorPage || scene == null) {
            val from = page ?: return
            val target = from.page + direction
            if (target in 1..from.book.data.total) {
                forward = direction
                return seek(from.copy(page = target), fromBottom = direction < 0)
            }
            if (from.atEdge(direction)) return edge(direction)
            return turnPast(from, direction)
        }
        val current = scene ?: return
        if (tv && work === chapterTurn && work?.isActive == true && direction == forward) return
        forward = direction
        if (current.strip && (tv || placeholder != null)) return scrollByKey(direction)
        val waiting = placeholder
        if (waiting?.atEdge(direction) == true) return edge(direction)
        val verticalTarget = if (vertical && waiting == null && !current.strip)
            current.view.verticalStep(current.pos, current.offset, direction) else null
        if (tv && verticalTarget == null) {
            val from = waiting ?: current.pos
            val page = from.page + direction
            if (page in 1..from.book.data.total) {
                return seek(from.copy(page = page), fromBottom = direction < 0)
            }
        }
        submit {
            when {
                current.strip -> {
                    window.authorize(current)
                    val pixels = (bounds.height * .8f * direction).roundToInt()
                    val moved = window.scroll(current, pixels)
                    if (moved.progress == current.progress && moved.blocked == current.blocked) {
                        edge(direction, moved)
                    } else display(moved)
                }
                verticalTarget != null -> {
                    window.authorize(current)
                    display(window.load(current.pos, verticalTarget, previous = current))
                }
                else -> {
                    if (tv) chapterTurn = currentCoroutineContext().job
                    val target = next(waiting ?: current.pos, direction)
                    if (target != null) display(target)
                    else {
                        edge(direction)
                        if (waiting != null) loadTarget(waiting)
                    }
                }
            }
        }
    }

    // When a strip straddles chapters, restore from the top of the screen
    // even if the rejected package belongs to a chapter farther down.
    private fun reopenLocation(): ReadingStart? {
        val current = scene
        val target = failure?.target ?: return current?.location()
        if (current?.tiles?.any { it.slice.pos.book == target.book } == true) return current.location()
        if (current == null && start.member.bookId == target.book.member.bookId && start.page == target.page) return start
        return ReadingStart(start.seriesId, target.book.member, target.page)
    }

    private fun reject(error: ViewerFailure, target: Position?) {
        val origin = page
        val action = retryAction
        if (target == null && window.failedToOpenChapter && origin != null && action != null) {
            val text = "切换章节失败，${error.message}"
            if (onErrorPage || placeholder != null) {
                // The previous transfer was cancelled. Keep its page number
                // and a single retry button, now bound to the chapter request.
                failure = Failure(ViewerFailure("retry", text), origin)
            } else {
                chapterFailure = ChapterFailure(text, pendingScroll, action)
                pendingScroll = 0f
                retryAction = null
            }
        } else {
            // A failed coast step needs its retry action just like a finger drag.
            failure = Failure(error, target)
        }
        stopFling()
        releaseKey()
        clearTurns()
        resetDrag()
        // Only a chapter notice with the old scene still visible keeps the
        // prepared pages. Every error placeholder invalidates them.
        if (chapterFailure != null) return
        placeholder = null
        keepPage = false
        stripTravel = null
        ahead?.cancel()
        reader.clearPrepared()
        tap?.cancel()
        if (page == null) tools = false
        if (error.code != "updated") return
        if (replacement == null) replacement = Replacement(error, reopenLocation() ?: start)
        pendingScroll = 0f
        flush()
        layoutScene = null
        scene = null
        lastDrawn = null
        failure = Failure(error, null)
        retryAction = null
        // Drop prepared bytes and sessions immediately, before any network
        // close can suspend. Do not retain a previous scene in a retry lambda.
        scope.launch(start = CoroutineStart.UNDISPATCHED) { window.close() }
    }

    // A cached poster can be drawn before the player is ready. If opening
    // that player fails, retry via the normal foreground decode and error UI.
    suspend fun recoverPlayback(picture: Picture) {
        // Do not take over a swipe or a newer foreground request.
        while (true) {
            val request = work?.takeIf { it.isActive }
            if (request != null) {
                request.join()
                continue
            }
            if (drag != 0f || preview != null) {
                snapshotFlow { drag == 0f && preview == null }.first { it }
                continue
            }
            val current = scene ?: return
            val tile = current.tiles.firstOrNull { it.picture === picture } ?: return
            if (!foreground || onErrorPage || !tileVisible(current, tile.slice)) return
            submit(playback = tile.slice) {
                val restored = window.reload(current, tile)
                if (restored.blocked != null && restored.blocked != current.blocked) stopAtTail()
                display(restored)
            }
            // A cancelled peek can leave the same poster on screen. Only an
            // interrupted transfer needs another attempt, never a failed one.
            val retry = work ?: return
            retry.join()
            if (!retry.isCancelled) return
        }
    }

    fun retry() {
        val error = problem ?: return
        val current = scene
        if (error.code == "updated" || error.code == "expired") {
            pendingScroll = 0f
            val resume = replacement?.resume ?: reopenLocation()
            if (resume == null) startReading()
            else submit {
                displayStart(reader.reopen(resume), resume)
            }
        } else retryAction?.let { submit(action = it) } ?: if (current == null) startReading()
        else submit { display(window.load(current.pos, resume = current.location())) }
    }

    fun retryChapter() {
        val attempt = chapterFailure ?: return
        pendingScroll = attempt.scroll
        submit(action = attempt.retry)
    }

    private fun turnPast(from: Position, direction: Int) {
        forward = direction
        pendingScroll = 0f
        submit {
            val after = next(from, direction)
            if (after != null) display(after)
            else {
                edge(direction)
                if (scene == null) display(next(from, -direction) ?: window.load(window.resolve(from)))
            }
        }
    }

    private fun Scene.clampPan(shift: Offset, scale: Float): Offset {
        val dx = ((tiles.first().slice.width * scale - bounds.width) / 2).coerceAtLeast(0f)
        val half = bounds.height / 2f
        // Fit-width pages can have off-screen sections that were never
        // loaded. Pan within the actual drawn rows when zooming a crop.
        val minY = (half - (tiles.last().slice.bottom - half) * scale).coerceAtMost(0f)
        val maxY = ((half - tiles.first().slice.top) * scale - half).coerceAtLeast(0f)
        return Offset(shift.x.coerceIn(-dx, dx), if (scale == 1f) 0f else shift.y.coerceIn(minY, maxY))
    }

    fun panZoomed(delta: Offset, horizontal: Boolean) {
        val current = scene ?: return
        // Only the distance beyond the edge turns the page. Reversing the
        // same drag first pulls the preview back, then pans the image again.
        val shift = pan + delta + Offset(drag, 0f)
        val next = current.clampPan(shift, zoom)
        if (next != pan) noteMotion()
        pan = next
        val excess = shift.x - pan.x
        if ((horizontal || dragging != 0) && excess != drag) swipe(excess - drag)
    }

    fun zoom(factor: Float, delta: Offset, center: Offset) {
        val current = scene ?: return
        if (current.strip || placeholder != null) return
        if (dragging != 0 || turning) {
            resetDrag()
            submit { retainWindow() }
        }
        val next = (zoom * factor).coerceIn(1f, 5f)
        val relative = center - Offset(bounds.width / 2f, bounds.height / 2f)
        val shifted = (pan - relative) * (next / zoom) + relative + delta
        val nextPan = current.clampPan(shifted, next)
        if (next != zoom || nextPan != pan) noteMotion()
        pan = nextPan
        zoom = next
    }

    private var tap: Job? = null
    fun centerTap(point: Offset, window: Long) {
        if (tap?.isActive == true) {
            tap?.cancel()
            tools = false
            zoom(if (zoom > 1f) 1f / zoom else 2.5f, Offset.Zero, point)
        } else tap = scope.launch { delay(window); tools = !tools }
    }

    fun swipe(distance: Float) {
        if (!foreground || problem != null) return
        val current = scene ?: return
        if (distance != 0f) noteMotion()
        val width = bounds.width.toFloat()
        if (turning) {
            followDrag = (followDrag + distance).coerceIn(-width, width)
            return
        }
        drag = (drag + distance).coerceIn(-width, width)
        if (drag == 0f) return
        val direction = if (drag < 0) 1 else -1
        if (dragging == direction) return
        if (placeholder?.atEdge(direction) == true && dragging == 0) {
            drag = 0f
            return
        }
        if (keepPage) {
            keepPage = false
            zoom = 1f
            pan = Offset.Zero
        }
        dragging = direction
        previewFailed = false
        preview = null
        forward = direction
        val from = placeholder ?: current.pos
        // A fresh, decoded neighbour can be published in this input event.
        // A cache miss suspends on the usual network or decode dispatcher.
        submit(start = CoroutineStart.UNDISPATCHED) {
            val adjacent = try {
                next(from, direction)
            } catch (failure: ViewerFailure) {
                currentCoroutineContext().ensureActive()
                if (dragging != direction) throw failure
                // A peek can still be cancelled. Retry only on a real turn.
                reader.clearPrepared()
                previewFailed = true
                return@submit
            }
            currentCoroutineContext().ensureActive()
            if (dragging == direction) preview = adjacent
            else finishSwipe(direction, adjacent, true)
        }
    }

    private fun continueTurns() {
        turning = false
        val current = scene ?: return
        if (current.strip) {
            clearTurns()
            return
        }
        if (queuedTurns != 0) {
            val direction = queuedTurns.compareTo(0)
            queuedTurns -= direction
            swipe(-direction.toFloat())
            settle(true)
        } else if (followDrag != 0f) {
            val delta = followDrag
            followDrag = 0f
            swipe(delta)
        }
    }

    fun settle(fling: Boolean) {
        val commit = fling || abs(stroke) > bounds.width * .26f
        if (turning) {
            if (commit) {
                queuedTurns -= followDrag.compareTo(0f)
                // Keep the released position until its predecessor arrives.
                // Resetting just the finger delta would snap the old page back.
                committedDrag = translation - drag
            }
            followDrag = 0f
            return
        }
        val direction = dragging
        if (direction == 0) return
        val target = preview
        dragging = 0
        val from = placeholder ?: scene?.pos ?: return
        // A fast release can overtake the first page request. Let that
        // operation finish the turn instead of cancelling it and starting over.
        if (commit && previewFailed) {
            submit { finishSwipe(direction, next(from, direction), commit = true) }
        } else if (!commit || target != null || work?.isActive != true) {
            submit { finishSwipe(direction, target, commit, recheck = true) }
        }
        turning = commit
        if (commit && target == null && from.page + direction in 1..from.book.data.total) {
            // Let the page finish sliding independently of network and decode.
            // If pixels win the race, finishSwipe takes over at the same x.
            releaseSlide = scope.launch {
                slideTo(-direction * bounds.width.toFloat())
                placeholder = from.copy(page = from.page + direction)
                zoom = 1f
                pan = Offset.Zero
                resetDrag()
                continueTurns()
            }
        }
    }

    private suspend fun slideTo(end: Float) {
        if (followDrag != 0f || abs(end - translation) < 1f) return
        drag = translation
        committedDrag = 0f
        val duration = (140 * abs(end - drag) / bounds.width).roundToInt().coerceIn(64, 130)
        animate(drag, end, animationSpec = tween(duration)) { value, _ ->
            noteMotion()
            drag = value
        }
    }

    private suspend fun finishSwipe(direction: Int, target: Scene?, commit: Boolean, recheck: Boolean = false) {
        currentCoroutineContext().ensureActive()
        releaseSlide?.cancel()
        val destination = target.takeIf { commit }
        if (destination != null && destination.pos == placeholder) return display(destination)
        if (recheck && destination != null && preview !== destination) {
            // Retrying a failed release: the old preview has been withdrawn.
            window.authorize(destination)
            return display(destination)
        }
        if (destination != null) preview = destination
        val end = if (destination == null) 0f else -direction * bounds.width.toFloat()
        coroutineScope {
            // Only a preview already authorized for this drag may move during
            // the final check. Never commit its picture or progress on failure.
            if (recheck && destination != null) launch { window.authorize(destination) }
            slideTo(end)
        }
        if (destination == null) {
            // A cancelled peek does not redraw a new scene. Restart only a
            // cancelled prefetch, never loop on a completed failed attempt.
            val interrupted = !commit && !previewFailed && ahead?.isCancelled == true
            resetDrag()
            val waiting = placeholder
            if (waiting != null) {
                turning = false
                loadTarget(waiting)
            }
            else if (interrupted) scene?.let(::prepare)
            if (commit) edge(direction)
        } else display(destination)
    }

    private fun resetDrag() {
        committedDrag = 0f
        initialDrag = 0f
        drag = 0f
        dragging = 0
        previewFailed = false
        preview = null
    }

    private fun shiftVisible(): Boolean {
        val move = pendingScroll.toInt()
        if (move == 0) return true
        val shifted = scene?.shifted(move) ?: return false
        forward = move.compareTo(0)
        scene = shifted
        pendingScroll -= move
        return true
    }

    // Only missing images count as one screen. The visible parts of a
    // long image keep their real size, including the part above the viewport.
    private fun scrollPlaceholders(frame: Scene, delta: Float): Boolean {
        keepPage = false
        val height = frame.view.height.toFloat()
        val waiting = placeholder
        fun resumeScroll(): Boolean {
            if (waiting != null) {
                work?.cancel()
                loading = false
                placeholder = null
                pendingScroll = checkNotNull(stripTravel)
                stripTravel = null
            }
            return false
        }
        var origin: Position
        var distance: Float
        var travel: Float? = null
        if (waiting != null && stripTravel == null) {
            origin = waiting
            distance = placeholderOffset + delta
        } else {
            val top = (stripTravel ?: pendingScroll) + delta
            travel = top
            val last = frame.tiles.last().slice
            if (waiting == null && top < last.bottom && top + height > -frame.offset) return false
            val end = if (last.part + 1 == last.pos.size.parts) last.bottom else
                frame.tiles.distinctBy { it.slice.pos }.sumOf { frame.view.imageHeight(it.slice.pos) } - frame.offset
            when {
                top >= end && frame.blocked == null && last.pos.page < last.pos.book.data.total -> {
                    origin = last.pos.copy(page = last.pos.page + 1)
                    distance = top - end
                }
                top + height <= -frame.offset && frame.pos.page > 1 -> {
                    // Enter the previous page at its bottom. A few pixels
                    // of overshoot must not skip it for the page before it.
                    origin = frame.pos.copy(page = frame.pos.page - 1)
                    distance = top + frame.offset + height
                }
                else -> return resumeScroll()
            }
        }
        val reverse = (travel ?: 0f) < 0f
        val direction = if (reverse) -1 else 1
        // Count only the prepared prefix at its real height. A longer
        // gesture can still skip a slow page beyond that prefix.
        while (travel != null && reader.preparedEdge(origin, direction)) {
            val extent = frame.view.imageHeight(origin)
            val next = origin.page + direction
            if (direction * distance < extent || next !in 1..origin.book.data.total) return resumeScroll()
            distance -= direction * extent
            origin = origin.copy(page = next)
        }
        val steps = if (reverse) (distance / height).toInt() else kotlin.math.floor(distance / height).toInt()
        val page = (origin.page + steps).coerceIn(1, origin.book.data.total)
        // Placeholders only address pages in one book. Once the top can
        // cross a seam, let ReadingWindow walk the full signed displacement
        // from the verified frame, including any earlier placeholder steps.
        if (travel != null && origin.hasAdjacentChapter(direction)) {
            if (page != origin.page + steps) return resumeScroll()
            var cursor = origin
            var remaining = if (reverse) height - distance else distance
            while (true) {
                // Keep the same one-screen estimate for unknown pages so a
                // pending size check cannot block a later in-book target.
                remaining -= if (cursor.book.sizes[cursor.page - 1] == null) height
                    else frame.view.imageHeight(cursor).toFloat()
                if (remaining < 0 || reverse && remaining == 0f) break
                if (cursor.page + direction !in 1..cursor.book.data.total) return resumeScroll()
                cursor = cursor.copy(page = cursor.page + direction)
            }
        }
        val offset = (distance - (page - origin.page) * height).coerceIn(
            if (reverse) 1f - height else 0f, if (reverse) 0f else height - 1f,
        )
        val target = origin.copy(page = page)
        // A short tail can require the following image. Once the reader
        // has scrolled back, don't wait for that offscreen transfer.
        val backInside = target == waiting && window.requested != target && target.book.sizes[page - 1] != null &&
            offset.coerceAtLeast(0f) + height <= frame.view.imageHeight(target)
        if (target == waiting && !backInside) {
            placeholderOffset = offset
            stripTravel = travel
        } else {
            forward = if (delta < 0) -1 else 1
            seek(target, offset, travel)
        }
        return true
    }

    // Don't let the remainder of the same gesture pass a newly broken page.
    // Still allow the finger to travel back up the strip.
    private fun stopAtTail() {
        blockedGesture = gesture
        pendingScroll = pendingScroll.coerceAtMost(0f)
    }

    fun scrollByTouch(delta: Float) {
        if (delta != 0f) noteMotion()
        scroll(delta)
    }

    fun scroll(delta: Float, held: Boolean = false) {
        val frame = scene ?: return
        if (!foreground || onErrorPage || blockedGesture == gesture && delta > 0) return
        if (frame.strip) {
            if (scrollPlaceholders(frame, delta)) return
            pendingScroll += delta
        } else {
            if (frame.view.layout != Layout.Width || placeholder != null || turning || dragging != 0) return
            pendingScroll = (pendingScroll + delta).coerceIn(
                -frame.offset.toFloat(), (frame.view.bottom(frame.pos) - frame.offset).toFloat())
        }
        chapterFailure = null
        // A poster scrolled fully out of sight no longer owns the foreground
        // request. Continue the gesture without waiting for that page.
        if (restoring?.let { !tileVisible(frame, it) } == true) work?.cancel()
        // A slow, newly entered chapter may have left the screen before its
        // first pixels arrived. A reversal must not wait behind that request.
        val requested = window.requested
        if (frame.strip && work === stripLoad && work?.isActive == true &&
            (requested == null || frame.tiles.none { it.slice.pos.book == requested.book }) &&
            (pendingScroll * forward <= 0f || frame.shifted(pendingScroll.toInt()) != null)) {
            work?.cancel()
            loading = false
            retryAction = null
        }
        if (abs(pendingScroll) < 1f || work?.isActive == true) return
        if (authorizedGesture == gesture && shiftVisible()) return
        // A new gesture still needs authorization, but it need not interrupt
        // the same neighbours while only the offset changes.
        submit(cancelPrefetch = false) {
            while (abs(pendingScroll) >= 1f) {
                val current = scene ?: return@submit
                val id = gesture
                if (authorizedGesture != id) {
                    window.authorize(current)
                    authorizedGesture = id
                    if (id != gesture || abs(pendingScroll) < 1f) continue
                }
                if (shiftVisible()) continue
                ahead?.cancel()
                val move = pendingScroll.toInt()
                forward = move.compareTo(0)
                stripLoad = currentCoroutineContext().job
                val moved = try {
                    window.scroll(current, move)
                } catch (failure: ViewerFailure) {
                    currentCoroutineContext().ensureActive()
                    // A transient failure on a withdrawn request should not
                    // cover the original page. Always propagate invalidation.
                    val remaining = pendingScroll.toInt()
                    val withdrawn = remaining != move &&
                        (pendingScroll * move <= 0f || current.shifted(remaining) != null)
                    if (placeholder != null || !withdrawn || failure.code !in setOf("busy", "retry", "offline", "bad_page")) throw failure
                    retainWindow()
                    continue
                }
                // A reversal during loading may have brought the finger back
                // into the original tiles. Keep those pictures and their playback.
                currentCoroutineContext().ensureActive()
                placeholder?.let { return@submit loadTarget(it, moved) }
                if (gesture != id || pendingScroll.toInt() != move && (shiftVisible() || pendingScroll * move <= 0f)) {
                    retainWindow()
                    continue
                }
                if (moved.blocked != null && move > 0) stopAtTail()
                else pendingScroll -= move
                if (tv && !held && moved.progress == current.progress && moved.blocked == current.blocked) {
                    edge(forward, moved)
                    pendingScroll = 0f
                    break
                }
                display(moved)
            }
        }
    }

    private var coast: Job? = null
    private var coastLoad: Job? = null

    // Withdraw only a frame that still owns the request. A later tap,
    // retry or jump has its own load and must survive the release.
    private fun cancelFrameLoad(frame: Job?): Boolean {
        if (frame?.isActive != true || work !== frame || problem != null || chapterIssue != null) return false
        pendingScroll = 0f
        frame.cancel()
        loading = false
        retryAction = null
        return true
    }

    private fun stopFling(): Boolean {
        val pending = cancelFrameLoad(coastLoad)
        val braking = coast?.isActive == true || pending
        coast?.cancel()
        coast = null
        coastLoad = null
        return braking
    }

    // A missing page is scrollable; only an actual book edge stops decay.
    fun fling(velocity: Float, behavior: FlingBehavior) {
        if (!foreground || tv || problem != null || scene?.strip != true) return
        stopFling()
        coast = scope.launch {
            val strip = object : ScrollScope {
                override fun scrollBy(pixels: Float): Float {
                    val frame = scene ?: return 0f
                    if (!frame.strip || problem != null) return 0f
                    val waiting = placeholder
                    val move = when {
                        waiting != null && stripTravel != null && waiting.hasAdjacentChapter(pixels.compareTo(0f)) -> pixels
                        waiting != null -> {
                            val height = frame.view.height.toFloat()
                            val min = -(waiting.page - 1) * height - placeholderOffset
                            val max = (waiting.book.data.total - waiting.page) * height - placeholderOffset
                            pixels.coerceIn(min, max.coerceAtLeast(0f))
                        }
                        // Authorization may still be in flight when a fling
                        // crosses a short chapter. Keep the signed distance;
                        // ReadingWindow clamps it at the actual layout/end.
                        pixels > 0 && frame.blocked == null &&
                            !frame.tiles.last().slice.pos.atEdge(1) -> pixels
                        pixels < 0 && !frame.pos.atEdge(-1) -> pixels
                        else -> frame.limitScroll(pendingScroll + pixels) - frame.limitScroll(pendingScroll)
                    }
                    if (move != 0f) {
                        val before = work
                        scrollByTouch(move)
                        if (work !== before) coastLoad = work?.takeIf { it.isActive && placeholder == null }
                    }
                    return move
                }
            }
            with(behavior) { strip.performFling(velocity) }
        }
    }

    fun beginGesture(): Boolean {
        val braking = stopFling()
        initialDrag = 0f
        releaseKey()
        gesture++
        return braking
    }

    fun pause() {
        chapterFailure = null
        clearRefresh()
        stopFling()
        releaseKey()
        flush()
        tap?.cancel()
        foreground = false
        reader.clearPrepared()
        work?.cancel()
        if (problem == null) {
            failure = replacement?.let { Failure(it.issue, null) } ?: failure?.copy(retrying = false)
        }
        ahead?.cancel()
        clearTurns()
        resetDrag()
        placeholder = null
        keepPage = false
        stripTravel = null
        loading = false
        if (problem == null) pendingScroll = 0f
        gesture++
    }

    fun resume() {
        foreground = true
        fitWindow()
    }

    suspend fun close() {
        pause()
        withContext(NonCancellable) { withTimeoutOrNull(1800) { window.close() } }
    }
}
