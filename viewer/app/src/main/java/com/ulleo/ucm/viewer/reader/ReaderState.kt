package com.ulleo.ucm.viewer.reader

import android.content.SharedPreferences
import androidx.compose.animation.core.animate
import androidx.compose.animation.core.tween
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
    private val onProgress: (ReadingProgress) -> Unit,
) {
    private val reader = Reader(remote, start)
    private val window = ReadingWindow(reader, ::viewport)
    private var bounds = IntSize.Zero
    private var targetSize = IntSize.Zero
    private var work: Job? = null
    private var ahead: Job? = null
    private var message: Job? = null
    private var retryAction: (suspend () -> Unit)? = null
    private var lastDrawn: Scene? = null
    private var failed: Position? = null
    private class Replacement(val issue: ViewerFailure, val resume: ReadingStart)
    private var replacement: Replacement? = null
    private var forward = 1
    private var wide = false

    var foreground by mutableStateOf(false)
    var scene by mutableStateOf<Scene?>(null)
        private set
    var tools by mutableStateOf(false)
    var loading by mutableStateOf(false)
    var problem by mutableStateOf<ViewerFailure?>(null)
    var notice by mutableStateOf("")
    var volume by mutableStateOf(prefs.getBoolean("volume", false))
    var zoom by mutableFloatStateOf(1f)
    var pan by mutableStateOf(Offset.Zero)
    var drag by mutableFloatStateOf(0f)
    var preview by mutableStateOf<Scene?>(null)
    var dragging = 0
    private var pendingScroll = 0f
    private var gesture = 0L
    private var authorizedGesture = -1L
    private var blockedGesture = -1L
    private var savePosition: Job? = null
    private var pendingPosition: ReadingProgress? = null

    val members get() = reader.order
    val index get() = members.indexOfFirst { it.bookId == scene?.pos?.book?.member?.bookId }

    private fun key(member: Member) = with(remote.library) {
        "${remote.computerId}/$workspaceId/$targetId/${member.registration}"
    }

    fun mode(member: Member) = ReadingMode.entries.firstOrNull {
        it.name == prefs.getString(key(member), null)
    } ?: ReadingMode.Auto

    private fun viewport(pos: Position): Viewport {
        val mode = if (tv) ReadingMode.Auto else mode(pos.book.member)
        val strip = mode == ReadingMode.Strip || mode == ReadingMode.Auto && pos.book.data.strip
        val layout = when {
            strip -> Layout.Strip
            tv && wide -> Layout.Width
            else -> Layout.Whole
        }
        return Viewport(bounds.width, bounds.height, layout)
    }

    fun resize(size: IntSize) {
        if (size == targetSize || size.width == 0 || size.height == 0) return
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

    private fun Scene.needsResize() = view.width != targetSize.width || view.height != targetSize.height

    // Hiding the system bars changes the viewport on every animation frame.
    // Finish any drag in its original coordinates, then fit the latest size
    // using only the pictures already on screen and any newly requested parts.
    private suspend fun fitScene() {
        while (dragging == 0) {
            val current = scene ?: return
            if (!current.needsResize()) return
            bounds = targetSize
            display(window.load(current.pos, resume = current.location(), previous = current))
        }
    }

    private fun startReading() = submit {
        val pos = reader.start()
        display(window.load(pos, resume = start))
    }

    private fun Scene.location() = ReadingStart(
        start.seriesId, pos.book.member, pos.page, progress.imageId, progress.offset,
    )

    fun hint(text: String) {
        message?.cancel()
        notice = text
        message = scope.launch { delay(1800); notice = "" }
    }

    private fun submit(action: (suspend () -> Unit)? = null) {
        work?.cancel()
        if (action != null) ahead?.cancel()
        loading = false
        problem = null
        retryAction = action
        work = scope.launch {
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
                retryAction = null
            } catch (cancel: CancellationException) {
                throw cancel
            } catch (error: Exception) {
                ensureActive()
                val issue = error as? ViewerFailure ?: ViewerFailure("invalid", "无法读取页面，请重试")
                reject(issue, window.requested ?: scene?.pos)
            } finally {
                timer.cancel()
                if (isActive) {
                    loading = false
                    if (problem != null || preview != null) retainWindow()
                }
            }
        }
    }

    private suspend fun retainWindow() {
        reader.retain(buildSet {
            scene?.tiles?.forEach { add(it.slice.pos.book) }
            scene?.blocked?.let { add(it.book) }
            preview?.tiles?.forEach { add(it.slice.pos.book) }
            if (problem != null) failed?.let { add(it.book) }
        })
    }

    private suspend fun display(next: Scene) {
        currentCoroutineContext().ensureActive()
        val before = scene
        if (before != null && before.pos.book != next.pos.book) {
            if (next.strip && tv) wide = false
            hint(next.pos.book.member.caption())
        }
        if (before?.pos != next.pos || before.view != next.view) {
            zoom = 1f
            pan = Offset.Zero
        }
        scene = next
        replacement = null
        resetDrag()
        retainWindow()
    }

    // Called after the window's content has actually been drawn. A preview,
    // failed navigation or an animation frame never advances reading history.
    fun shown(drawn: Scene) {
        if (drawn !== scene || !foreground || drawn === lastDrawn || problem != null) return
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
        if (ahead?.isActive == true && drawn.samePictures(previous)) return
        ahead?.cancel()
        ahead = scope.launch {
            if (drawn.strip) delay(110)
            try {
                window.prepare(drawn, forward)
            } catch (cancel: CancellationException) {
                throw cancel
            } catch (e: ViewerFailure) {
                // Busy or offline prefetch must not interrupt a visible page. A
                // confirmed invalid edition stops animation and blocks reuse.
                ensureActive()
                if (drawn.samePictures(scene) && e.code in setOf("updated", "expired", "unavailable")) {
                    work?.cancel()
                    loading = false
                    reject(e, drawn.pos)
                }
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

    fun toggleVolume() {
        volume = !volume
        prefs.edit { putBoolean("volume", volume) }
    }

    fun layout(mode: ReadingMode? = null) {
        val current = scene ?: return
        tools = false
        if (mode != null) prefs.edit { putString(key(current.pos.book.member), mode.name) }
        else wide = !wide
        submit { display(window.load(current.pos)) }
    }

    fun chapter(member: Member) {
        tools = false
        submit { display(window.load(reader.chapter(member))) }
    }

    fun jump(page: Int) {
        val current = scene ?: return
        tools = false
        if (page != current.pos.page) {
            forward = page.compareTo(current.pos.page)
            submit { display(window.load(reader.jump(current.pos, page))) }
        }
    }

    private suspend fun next(from: Position, direction: Int): Scene? {
        val to = reader.turn(from, direction) ?: return null
        if (viewport(from).layout == Layout.Strip && !to.book.data.strip && tv) wide = false
        val view = viewport(to)
        return window.load(to, if (direction < 0) view.bottom(to) else 0)
    }

    private fun edge(direction: Int) {
        hint(when {
            direction < 0 -> "已到开头"
            index < members.lastIndex -> "后续章节暂不可读，等待更新"
            else -> "已读完"
        })
    }

    fun step(direction: Int, vertical: Boolean = false) {
        val current = scene ?: return
        if (problem != null || !foreground) return
        forward = direction
        submit {
            val verticalTarget = current.view.verticalStep(current.pos, current.offset, direction)
            when {
                current.strip -> {
                    window.authorize(current)
                    val pixels = (bounds.height * .8f * direction).roundToInt()
                    val moved = window.scroll(current, pixels, tv)
                    if (moved.progress == current.progress && moved.blocked == current.blocked) {
                        if (direction > 0 && moved.boundary != null) {
                            display(if (tv) window.load(moved.boundary) else moved)
                        } else edge(direction)
                    } else display(moved)
                }
                vertical && verticalTarget != null -> {
                    window.authorize(current)
                    display(window.load(current.pos, verticalTarget, previous = current))
                }
                else -> next(current.pos, direction)?.let { display(it) } ?: edge(direction)
            }
        }
    }

    // When a strip straddles chapters, restore from the top of the screen
    // even if the rejected package belongs to a chapter farther down.
    private fun reopenLocation(): ReadingStart? {
        val current = scene
        val target = failed ?: return current?.location()
        if (current?.tiles?.any { it.slice.pos.book == target.book } == true) return current.location()
        if (current == null && start.member.bookId == target.book.member.bookId && start.page == target.page) return start
        return ReadingStart(start.seriesId, target.book.member, target.page)
    }

    private fun reject(error: ViewerFailure, target: Position?) {
        resetDrag()
        problem = error
        failed = target
        if (error.code != "updated") return
        if (replacement == null) replacement = Replacement(error, reopenLocation() ?: start)
        ahead?.cancel()
        tap?.cancel()
        tools = false
        pendingScroll = 0f
        flush()
        scene = null
        lastDrawn = null
        failed = null
        retryAction = null
        // Drop prepared bytes and sessions immediately, before any network
        // close can suspend. Do not retain a previous scene in a retry lambda.
        scope.launch(start = CoroutineStart.UNDISPATCHED) { window.close() }
    }

    fun retry() {
        val error = problem ?: return
        val current = scene
        if (error.code == "updated" || error.code == "expired") {
            pendingScroll = 0f
            val resume = replacement?.resume ?: reopenLocation()
            if (resume == null) startReading()
            else submit {
                val reopened = reader.reopen(resume)
                display(window.load(reopened, resume = resume))
            }
        } else retryAction?.let { submit(it) } ?: if (current == null) startReading()
        else submit { display(window.load(current.pos, resume = current.location())) }
    }

    fun skip() {
        if (problem?.code != "bad_page") return
        val from = failed ?: return
        pendingScroll = 0f
        submit {
            val after = next(from, forward)
            if (after != null) display(after)
            else {
                edge(forward)
                if (scene == null) display(next(from, -forward) ?: throw ViewerFailure("bad_page", "没有其他可读页"))
            }
        }
    }

    fun zoom(factor: Float, delta: Offset, center: Offset) {
        val current = scene ?: return
        if (current.strip) return
        val next = (zoom * factor).coerceIn(1f, 5f)
        val relative = center - Offset(bounds.width / 2f, bounds.height / 2f)
        val shifted = (pan - relative) * (next / zoom) + relative + delta
        val dx = ((current.tiles.first().slice.width * next - bounds.width) / 2).coerceAtLeast(0f)
        val dy = ((current.view.imageHeight(current.pos) * next - bounds.height) / 2).coerceAtLeast(0f)
        pan = Offset(shifted.x.coerceIn(-dx, dx), shifted.y.coerceIn(-dy, dy))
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
        val current = scene ?: return
        drag = (drag + distance).coerceIn(-bounds.width.toFloat(), bounds.width.toFloat())
        val direction = if (drag < 0) 1 else -1
        if (dragging == direction) return
        dragging = direction
        preview = null
        forward = direction
        submit {
            val adjacent = next(current.pos, direction)
            currentCoroutineContext().ensureActive()
            if (dragging == direction) preview = adjacent
            else if (adjacent != null) display(adjacent)
        }
    }

    fun settle(fling: Boolean) {
        val direction = dragging
        if (direction == 0) return
        val target = preview
        val commit = fling || abs(drag) > bounds.width * .26f
        val current = scene ?: return
        dragging = 0
        submit {
            val destination = when {
                !commit -> null
                target == null -> next(current.pos, direction)
                else -> target.also { window.authorize(it) }
            }
            currentCoroutineContext().ensureActive()
            if (destination != null) preview = destination
            val end = if (destination == null) 0f else -direction * bounds.width.toFloat()
            animate(drag, end, animationSpec = tween(130)) { value, _ -> drag = value }
            if (destination == null) {
                resetDrag()
                if (commit) edge(direction)
            } else display(destination)
        }
    }

    private fun resetDrag() {
        drag = 0f
        dragging = 0
        preview = null
    }

    fun scroll(delta: Float) {
        if (problem != null || blockedGesture == gesture && delta > 0) return
        pendingScroll += delta
        if (work?.isActive == true) return
        submit {
            while (abs(pendingScroll) >= 1f) {
                val current = scene ?: return@submit
                val id = gesture
                if (authorizedGesture != id) {
                    window.authorize(current)
                    authorizedGesture = id
                }
                val move = pendingScroll.toInt()
                forward = move.compareTo(0)
                val moved = window.scroll(current, move, tv)
                display(moved)
                if (moved.blocked != null && move > 0) {
                    blockedGesture = id
                    pendingScroll = 0f
                } else pendingScroll -= move
            }
        }
    }

    fun beginGesture() {
        gesture++
    }

    fun pause() {
        flush()
        tap?.cancel()
        foreground = false
        work?.cancel()
        if (problem == null) problem = replacement?.issue
        ahead?.cancel()
        resetDrag()
        loading = false
        pendingScroll = 0f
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
