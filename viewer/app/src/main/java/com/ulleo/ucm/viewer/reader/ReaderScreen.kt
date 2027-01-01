package com.ulleo.ucm.viewer.reader

import android.app.Activity
import android.os.Build
import android.view.KeyEvent as AndroidKey
import android.view.WindowManager
import androidx.activity.compose.BackHandler
import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.FrameRateCategory
import androidx.compose.ui.Modifier
import androidx.compose.ui.preferredFrameRate
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.focus.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.input.pointer.util.addPointerInputChange
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.ulleo.ucm.viewer.LocalPhoneNight
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.shelf.ReadingProgress
import com.ulleo.ucm.viewer.shelf.ReadingStart
import com.ulleo.ucm.viewer.shelf.ShelfCache
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlin.math.abs

internal val panel = Color(0xB80D1A20)
internal val mint = Color(0xFF85EDD3)
internal val muted = Color(0xFFCBDCDF)
internal val rounded = RoundedCornerShape(16.dp)

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ReaderScreen(
    remote: ViewerRemote,
    tv: Boolean,
    start: ReadingStart,
    onProgress: (ReadingProgress) -> Unit,
    onBack: () -> Unit,
    cache: ShelfCache? = null,
    prefetchAhead: Int = 3,
    selectPrefetch: (Int) -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val prefs = remember(context, tv) { context.getSharedPreferences(if (tv) "reader-tv" else "reader-phone", 0) }
    var display by remember(prefs) { mutableStateOf(ReaderDisplay.load(prefs, tv)) }
    val state = remember(remote, start, tv, cache) {
        ReaderState(scope, remote, context.getSharedPreferences("reader", 0), start, tv,
            pageCache = cache?.let(::PageCache), prefetchAhead = prefetchAhead, onProgress = onProgress)
    }
    LaunchedEffect(state, prefetchAhead) { state.setPrefetchAhead(prefetchAhead) }
    var settings by remember(state) { mutableStateOf(false) }
    val focus = remember { FocusRequester() }
    val scene = state.layoutScene
    val issue = state.retryIssue
    val waiting = state.placeholder
    val pos = state.page

    val leave = { state.flush(); onBack() }
    BackHandler {
        when {
            settings -> settings = false
            state.tools -> state.tools = false
            else -> leave()
        }
    }
    LifecycleResumeEffect(state) {
        state.resume()
        onPauseOrDispose { state.pause() }
    }
    LaunchedEffect(state) {
        try { awaitCancellation() } finally { state.close() }
    }
    val window = LocalWindowInfo.current
    LaunchedEffect(state, window.isWindowFocused) {
        if (!window.isWindowFocused) state.releaseKey()
    }
    val view = LocalView.current
    val sides = WindowInsets.systemGestures.exclude(WindowInsets.navigationBarsIgnoringVisibility)
    val backLeft = sides.getLeft(LocalDensity.current, LocalLayoutDirection.current)
    val backRight = sides.getRight(LocalDensity.current, LocalLayoutDirection.current)
    val edgeBack = backLeft > 0 || backRight > 0
    DisposableEffect(tv, view, edgeBack) {
        val bars = (view.context as? Activity)?.window?.let { WindowCompat.getInsetsController(it, view) }
        val oldBehavior = bars?.systemBarsBehavior
        if (!tv) {
            // Hiding the gesture handle can turn the first Back swipe into a bar reveal.
            bars?.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            bars?.hide(if (edgeBack) WindowInsetsCompat.Type.statusBars() else WindowInsetsCompat.Type.systemBars())
        }
        onDispose {
            if (!tv && bars != null && oldBehavior != null) {
                bars.systemBarsBehavior = oldBehavior
                bars.show(WindowInsetsCompat.Type.systemBars())
            }
        }
    }
    val input = LocalInputModeManager.current
    val focusPage = !tv || !settings && !state.tools && (issue == null && state.chapterIssue == null || state.retrying)
    LaunchedEffect(tv, focusPage) {
        if (tv) input.requestInputMode(InputMode.Keyboard)
        if (focusPage) focus.requestFocus()
    }
    val minGap = with(LocalDensity.current) { 32.dp.toPx() }
    val loadingInGap by remember(state, minGap) {
        derivedStateOf { state.loading && !state.tools && (state.placeholder != null || abs(state.gap) >= minGap) }
    }
    LaunchedEffect(pos == null) { if (pos == null) settings = false }
    val background = display.background.color(LocalPhoneNight.current)
    Box(Modifier.fillMaxSize().background(background).onSizeChanged(state::resize)
        .onPreviewKeyEvent { state.handleKey(it, tv, settings) { settings = !settings } }) {
        val gestures = if (tv || settings || pos == null) Modifier
            else Modifier.readerGestures(state, ScrollableDefaults.flingBehavior(), backLeft, backRight)
        Box(Modifier.fillMaxSize().clipToBounds().focusRequester(focus)
            .focusable(enabled = focusPage)
            .then(gestures)
            .readerRefresh(!tv && state.highRefreshRequested && state.foreground && window.isWindowFocused)) {
            if (state.onErrorPage || scene == null && waiting != null) {
                if (!settings) PageMessage(state, pos, tv, display, leave)
            } else if (scene != null) {
                val preview = state.preview
                val active = state.foreground
                if (active && preview == null) PagePlaceholder(scene, state, loadingInGap && waiting == null)
                if (waiting != null && !state.keepPage) {
                    Box(Modifier.fillMaxSize().graphicsLayer { translationX = state.translation },
                        contentAlignment = Alignment.Center) {
                        val label = Modifier.graphicsLayer {
                            translationY = -state.placeholderOffset + if (loadingInGap) 32.dp.toPx() else 0f
                        }
                        if (loadingInGap && preview == null) LoadingRing(Modifier.size(20.dp))
                        Text("第 ${waiting.page} 页", label, color = muted, style = MaterialTheme.typography.titleSmall)
                        val direction by remember(state) {
                            derivedStateOf { if (state.placeholderOffset < 0f) -1 else 1 }
                        }
                        if (scene.strip && waiting.page + direction in 1..waiting.book.data.total) {
                            Text("第 ${waiting.page + direction} 页", Modifier.graphicsLayer {
                                translationY = direction * scene.view.height - state.placeholderOffset
                            }, color = muted, style = MaterialTheme.typography.titleSmall)
                        }
                    }
                }
                // Keep playback keyed by the decoded image through pan, zoom and tool changes.
                if (waiting == null || state.keepPage) Box(Modifier.fillMaxSize().graphicsLayer {
                    translationX = state.pan.x + state.translation
                    translationY = state.pan.y
                    scaleX = state.zoom
                    scaleY = state.zoom
                    // Before touch slop there is no turn or preview yet.
                    // Keep the outer edge covered until a real swipe starts.
                    val nudge = state.initialDrag
                    if (nudge != 0f) {
                        val width = scene.tiles.first().slice.width
                        val pull = nudge / (1f + abs(nudge) / (width * .016f))
                        translationX += pull
                        scaleX += 2 * abs(pull) / width
                    }
                }.drawWithContent {
                    // Same tiles, different strip offset. Read the current
                    // frame during drawing so a drag need not recompose them.
                    if (scene !== state.layoutScene) return@drawWithContent
                    val frame = state.scene ?: return@drawWithContent
                    translate(top = (scene.offset - frame.offset) - state.stripPreview) {
                        this@drawWithContent.drawContent()
                    }
                    if (active) state.shown(frame)
                }) {
                    for (tile in scene.tiles) key(tile.picture) {
                        val visible = !tile.picture.animated || remember(state, scene, tile) {
                            derivedStateOf { state.tileVisible(scene, tile.slice) }
                        }.value
                        PageTile(tile, active && visible, state::recoverPlayback)
                    }
                }
                if (preview != null) {
                    Box(Modifier.fillMaxSize().graphicsLayer {
                        translationX = state.translation + (if (state.drag < 0) size.width else -size.width)
                    }) {
                        for (tile in preview.tiles) key(tile.picture) { PageTile(tile, false) }
                    }
                }
                if (waiting != null && state.keepPage && loadingInGap) {
                    Row(Modifier.align(Alignment.Center).background(panel, rounded).padding(14.dp, 10.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        LoadingRing(Modifier.size(20.dp))
                        Text("第 ${waiting.page} 页", Modifier.padding(start = 8.dp), color = Color.White,
                            style = MaterialTheme.typography.titleSmall)
                    }
                }
            }
        }
        if (pos != null) {
            ReaderControls(state, pos, tv, display, settings, { settings = it },
                state.loading && !loadingInGap && !state.onErrorPage, prefetchAhead, selectPrefetch) {
                display = it
                it.save(prefs)
            }
        }
        if (state.loading && !state.onErrorPage && !tv && scene == null && waiting == null) {
            LoadingRing(Modifier.align(Alignment.Center).size(24.dp))
        }
        if (state.loading && !state.onErrorPage && tv && !loadingInGap && !state.tools && !settings) {
            Row(Modifier.align(Alignment.Center).background(panel, rounded).padding(18.dp),
                verticalAlignment = Alignment.CenterVertically) {
                CircularProgressIndicator(Modifier.size(18.dp), color = mint, strokeWidth = 2.dp)
                Text("  正在读取…", color = Color.White)
            }
        }
    }
}

@Composable
private fun Modifier.readerRefresh(active: Boolean): Modifier {
    if (!active) return this
    val display = LocalView.current.display
    val window = LocalActivity.current?.window
    // Android 15 introduced Compose frame-rate votes. Only Android 16+
    // exposes whether the display can actually use adaptive refresh rates.
    if (window != null && display != null) {
        DisposableEffect(window, display) {
            if (Build.VERSION.SDK_INT >= 36 && display.hasArrSupport()) {
                onDispose {}
            } else {
                onDispose(window.attributes.preferReadingRate(display.supportedRefreshRates, window::setAttributes))
            }
        }
    }
    return if (Build.VERSION.SDK_INT >= 35) preferredFrameRate(FrameRateCategory.High) else this
}

// Keep the existing resolution and any explicit display mode. Only undo
// our own hint, even if the host window changed preferences in the meantime.
internal fun WindowManager.LayoutParams.preferReadingRate(
    supported: FloatArray, update: (WindowManager.LayoutParams) -> Unit,
): () -> Unit {
    val previous = preferredRefreshRate
    val rate = supported.maxOrNull() ?: 0f
    if (preferredDisplayModeId != 0 || rate <= 60.5f || rate <= previous) return {}
    preferredRefreshRate = rate
    update(this)
    return {
        if (preferredRefreshRate == rate) {
            preferredRefreshRate = previous
            update(this)
        }
    }
}

@Composable
internal fun LoadingRing(modifier: Modifier) {
    CircularProgressIndicator(modifier.semantics { contentDescription = "正在读取" },
        color = mint, strokeWidth = 2.dp)
}

// A partial drag previews the destination. A committed turn can land on it.
@Composable
private fun BoxScope.PagePlaceholder(
    scene: Scene, state: ReaderState, loading: Boolean,
) {
    // A gap reveals the selected reading background, with no extra tint.
    val direction by remember(state) {
        derivedStateOf {
            val gap = state.gap
            if (abs(gap) < 1f) 0 else gap.compareTo(0f)
        }
    }
    if (direction == 0) return
    // The ring follows the centre of the exposed rectangle. Only the
    // number moves below it, and only when there is room for both.
    fun Modifier.inGap(below: Boolean = false) = align(Alignment.Center).graphicsLayer {
        val gap = state.gap
        val dy = if (below) size.height / 2 + 16.dp.toPx() else 0f
        val required = if (scene.strip) size.height + dy * 2 else size.width
        alpha = ((abs(gap) - required) / 12.dp.toPx()).coerceIn(0f, 1f)
        translationY = dy + if (scene.strip) (direction * scene.view.height - gap) / 2f else 0f
        if (!scene.strip) translationX = (direction * scene.view.width - gap) / 2f
    }
    if (loading) LoadingRing(Modifier.inGap().size(20.dp))
    val edge = (if (direction > 0) scene.tiles.last() else scene.tiles.first()).slice
    val from = state.placeholder ?: edge.pos
    val samePage = scene.strip && edge.part + direction in 0 until edge.pos.size.parts
    val page = if (samePage) from.page else from.page + direction
    val label = when {
        page in 1..edge.pos.book.data.total -> "第 ${page} 页"
        direction < 0 && state.index > 0 -> "上一章"
        direction > 0 && state.index < state.members.lastIndex -> "下一章"
        else -> return
    }
    Text(label, Modifier.inGap(below = loading).clearAndSetSemantics {},
        color = muted, style = MaterialTheme.typography.titleSmall)
}

private fun ReaderState.handleKey(event: KeyEvent, tv: Boolean, settings: Boolean, toggleSettings: () -> Unit): Boolean {
    if (!foreground) return false
    val code = event.nativeKeyEvent.keyCode
    val down = event.type == KeyEventType.KeyDown
    if (!tv && volume && (code == AndroidKey.KEYCODE_VOLUME_UP || code == AndroidKey.KEYCODE_VOLUME_DOWN)) {
        readingKey(if (code == AndroidKey.KEYCODE_VOLUME_UP) -1 else 1, down, event.nativeKeyEvent.repeatCount,
            cancelled = event.nativeKeyEvent.isCanceled)
        return true
    }
    if (!tv && !settings && !tools && problem != null && code == AndroidKey.KEYCODE_DPAD_CENTER) {
        if (down && event.nativeKeyEvent.repeatCount == 0) retry()
        return true
    }
    if (page == null) return false
    if (code == AndroidKey.KEYCODE_MENU) {
        if (down && event.nativeKeyEvent.repeatCount == 0) {
            if (tv) {
                releaseKey()
                toggleSettings()
            } else if (settings) toggleSettings() else tools = !tools
        }
        return true
    }
    if (tools || settings) return false
    val direction = when (code) {
        AndroidKey.KEYCODE_DPAD_UP, AndroidKey.KEYCODE_DPAD_LEFT -> -1
        AndroidKey.KEYCODE_DPAD_DOWN, AndroidKey.KEYCODE_DPAD_RIGHT -> 1
        AndroidKey.KEYCODE_DPAD_CENTER, AndroidKey.KEYCODE_ENTER, AndroidKey.KEYCODE_NUMPAD_ENTER -> {
            if (problem != null || chapterIssue != null) return false
            if (retrying) return true
            if (down && event.nativeKeyEvent.repeatCount == 0) {
                if (tv) releaseKey()
                tools = true
            }
            return true
        }
        else -> return false
    }
    val vertical = code == AndroidKey.KEYCODE_DPAD_DOWN || code == AndroidKey.KEYCODE_DPAD_UP
    if (tv) readingKey(direction, down, event.nativeKeyEvent.repeatCount, vertical, event.nativeKeyEvent.isCanceled)
    else if (down) step(direction, vertical)
    return true
}

private fun Modifier.readerGestures(
    state: ReaderState, fling: FlingBehavior, backLeft: Int, backRight: Int,
) = pointerInput(state, fling, backLeft, backRight) {
    awaitEachGesture {
        // A tap on Retry belongs to that button, but a swipe starting there still turns.
        val down = awaitFirstDown(requireUnconsumed = false)
        val edge = down.position.x < backLeft || down.position.x >= size.width - backRight
        val pressedControl = down.isConsumed
        val braking = state.beginGesture()
        val message = state.onErrorPage || state.scene == null
        val tracker = if (state.scene?.strip == true) VelocityTracker().apply { addPointerInputChange(down) } else null
        var amount = Offset.Zero
        var moving = false
        var pinch = false
        var event = currentEvent
        do {
            event = awaitPointerEvent()
            if (event.changes.size > 1) pinch = true
            // calculatePan excludes a lifting finger. Include its last
            // displacement, and the distance accumulated before touch slop.
            val finger = event.changes.singleOrNull()?.takeUnless { pinch }
            if (finger != null) tracker?.addPointerInputChange(finger)
            val delta = if (finger != null) finger.position - finger.previousPosition else event.calculatePan()
            amount += delta
            val travel = if (moving || pinch) delta else amount
            if (amount.getDistance() > viewConfiguration.touchSlop || pinch) moving = true
            // Android sends the first moves to the app before it claims a Back swipe.
            if (edge && !pinch && (moving || event.changes.any { it.isConsumed })) return@awaitEachGesture
            state.initialDrag = if (!edge && !moving && finger?.pressed == true && !state.tools &&
                state.scene?.strip == false && state.drag == 0f &&
                abs(amount.x) > abs(amount.y) && abs(amount.x) > viewConfiguration.touchSlop / 2)
                amount.x else 0f
            if (moving && (event.changes.any { it.pressed } || finger != null && travel != Offset.Zero)) {
                if (state.tools) state.tools = false
                when {
                    message || state.onErrorPage -> Unit
                    state.scene?.strip == true -> state.scrollByTouch(-travel.y)
                    pinch -> state.zoom(event.calculateZoom(), travel, event.calculateCentroid())
                    state.zoom > 1f -> state.panZoomed(travel, abs(amount.x) > abs(amount.y))
                    state.wide && state.dragging == 0 && abs(amount.y) > abs(amount.x) -> state.scrollByTouch(-travel.y)
                    state.dragging != 0 || abs(amount.x) > abs(amount.y) -> state.swipe(travel.x)
                }
                event.changes.forEach { it.consume() }
            }
        } while (event.changes.any { it.pressed })
        if (pressedControl && !moving) return@awaitEachGesture
        val elapsed = event.changes.first().uptimeMillis - down.uptimeMillis
        if (message != (state.onErrorPage || state.scene == null)) return@awaitEachGesture
        if (message) {
            if (state.page == null) return@awaitEachGesture
            val strip = state.strip
            val x = down.position.x / size.width
            if (moving && !pinch) {
                val distance = if (strip) amount.y / size.height else amount.x / size.width
                if (abs(distance) > (if (elapsed < 225) .09f else .26f)) state.step(-distance.compareTo(0f))
            } else if (!moving && elapsed < viewConfiguration.longPressTimeoutMillis) {
                if (strip || x in 0.30f..0.70f || state.tools) state.tools = !state.tools
                else state.step(if (x < .30f) -1 else 1)
            }
        } else if (moving) {
            if (state.scene?.strip != true) {
                state.settle(elapsed < 225 && abs(state.stroke) > size.width * .09f)
            } else if (tracker != null && !pinch && elapsed >= 16) {
                val speed = -tracker.calculateVelocity().y
                val max = viewConfiguration.maximumFlingVelocity
                if (abs(speed) >= viewConfiguration.minimumFlingVelocity) state.fling(speed.coerceIn(-max, max), fling)
            }
        } else if (!braking && elapsed < viewConfiguration.longPressTimeoutMillis) {
            val x = down.position.x / size.width
            when {
                state.scene == null -> Unit
                state.scene?.strip == true -> state.tools = !state.tools
                x in 0.30f..0.70f -> state.centerTap(down.position, viewConfiguration.doubleTapTimeoutMillis)
                state.tools -> state.tools = false
                state.zoom == 1f -> state.tapPage(if (x < .30f) -1 else 1)
            }
        }
    }
}
