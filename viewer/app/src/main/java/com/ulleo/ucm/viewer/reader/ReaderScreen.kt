package com.ulleo.ucm.viewer.reader

import android.app.Activity
import android.view.KeyEvent as AndroidKey
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsDraggedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.focus.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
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
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.LocalViewConfiguration
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.style.TextAlign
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
import kotlin.math.roundToInt

private val waitingPage = Color(0xFF444444)
private val panel = Color(0xF0121E25)
private val mint = Color(0xFF84EBC8)
private val muted = Color(0xFFC0D3D8)
private val rounded = RoundedCornerShape(16.dp)

@Composable
internal fun ReaderScreen(
    remote: ViewerRemote,
    tv: Boolean,
    start: ReadingStart,
    onProgress: (ReadingProgress) -> Unit,
    onBack: () -> Unit,
    cache: ShelfCache? = null,
    prefetchAhead: Int = 3,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val state = remember(remote, start, tv, cache, prefetchAhead) {
        ReaderState(scope, remote, context.getSharedPreferences("reader", 0), start, tv,
            pageCache = cache?.let(::PageCache), prefetchAhead = prefetchAhead, onProgress = onProgress)
    }
    val focus = remember { FocusRequester() }
    val scene = state.layoutScene
    val issue = state.problem
    val waiting = state.placeholder
    val pos = state.page

    val leave = { state.flush(); onBack() }
    BackHandler {
        if (state.tools) state.tools = false else leave()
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
    DisposableEffect(tv, view) {
        val bars = (view.context as? Activity)?.window?.let { WindowCompat.getInsetsController(it, view) }
        val oldBehavior = bars?.systemBarsBehavior
        if (!tv) {
            bars?.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            bars?.hide(WindowInsetsCompat.Type.systemBars())
        }
        onDispose {
            if (!tv && bars != null && oldBehavior != null) {
                bars.systemBarsBehavior = oldBehavior
                bars.show(WindowInsetsCompat.Type.systemBars())
            }
        }
    }
    val input = LocalInputModeManager.current
    LaunchedEffect(state.tools, issue) {
        if (tv) input.requestInputMode(InputMode.Keyboard)
        if (!state.tools && issue == null) focus.requestFocus()
    }
    val minGap = with(LocalDensity.current) { 32.dp.toPx() }
    val loadingInGap by remember(state, minGap) {
        derivedStateOf { state.loading && !state.tools && (state.placeholder != null || abs(state.gap) >= minGap) }
    }
    val background = if (LocalPhoneNight.current) MaterialTheme.colorScheme.background else Color(0xFF05080A)
    Box(Modifier.fillMaxSize().background(background).onSizeChanged(state::resize)
        .onPreviewKeyEvent { state.handleKey(it, tv) }) {
        val gestures = if (tv || pos == null) Modifier
            else Modifier.readerGestures(state, ScrollableDefaults.flingBehavior())
        Box(Modifier.fillMaxSize().clipToBounds().focusRequester(focus)
            .focusable(enabled = !tv || !state.tools && issue == null)
            .then(gestures)) {
            if (state.onErrorPage || scene == null && waiting != null) {
                PageMessage(state, pos, tv, leave)
            } else if (scene != null) {
                val preview = state.preview
                val active = state.foreground
                if (active && preview == null) PagePlaceholder(scene, state, loadingInGap && waiting == null)
                if (waiting != null) {
                    Box(Modifier.fillMaxSize().graphicsLayer { translationX = state.translation }
                        .background(waitingPage), contentAlignment = Alignment.Center) {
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
                if (waiting == null) Box(Modifier.fillMaxSize().graphicsLayer {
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
            }
        }
        if (pos != null && !state.tools) {
            Row(Modifier.align(Alignment.BottomEnd).safeDrawingPadding().padding(if (tv) 22.dp else 12.dp)
                .background(panel.copy(alpha = .78f), rounded).padding(9.dp, 3.dp),
                verticalAlignment = Alignment.CenterVertically) {
                if (!tv && state.loading && !loadingInGap && !state.onErrorPage) LoadingRing(Modifier.padding(end = 6.dp).size(14.dp))
                Text("${pos.page} / ${pos.book.data.total}", color = Color.White,
                    fontSize = if (tv) 15.sp else 12.sp, lineHeight = if (tv) 20.sp else 16.sp,
                    fontWeight = FontWeight.Medium)
            }
            if (!state.onErrorPage && waiting == null && scene?.boundary != null && !tv) {
                Action("进入下一章  ›", Modifier.align(Alignment.BottomCenter).padding(18.dp)) {
                    state.chapter(scene.boundary.book.member)
                }
            }
            if (state.notice.isNotEmpty()) {
                Text(state.notice, Modifier.align(Alignment.TopCenter).padding(18.dp)
                    .background(panel, rounded).padding(16.dp, 10.dp), color = Color.White,
                    maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
        if (state.loading && !state.onErrorPage && !tv && scene == null && waiting == null) {
            LoadingRing(Modifier.align(Alignment.Center).size(24.dp))
        }
        if (state.loading && !state.onErrorPage && tv && !loadingInGap && !state.tools) {
            Row(Modifier.align(Alignment.Center).background(panel, rounded).padding(18.dp),
                verticalAlignment = Alignment.CenterVertically) {
                CircularProgressIndicator(Modifier.size(18.dp), color = mint, strokeWidth = 2.dp)
                Text("  正在读取…", color = Color.White)
            }
        }
        if (state.tools && pos != null) {
            if (tv) TelevisionTools(state, pos, leave)
            else PhoneTools(state, pos, state.loading && !loadingInGap, leave)
        }
    }
}

@Composable
private fun PageMessage(state: ReaderState, pos: Position?, tv: Boolean, leave: () -> Unit) {
    val issue = state.problem
    Box(Modifier.fillMaxSize().background(waitingPage).safeDrawingPadding(), contentAlignment = Alignment.Center) {
        Column(Modifier.widthIn(max = 480.dp).padding(horizontal = 24.dp),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            if (pos != null) Text("第 ${pos.page} 页", color = muted, style = MaterialTheme.typography.titleMedium)
            if (issue == null) {
                if (state.loading) LoadingRing(Modifier.size(20.dp))
            } else {
                Text(issue.message, color = Color.White, textAlign = TextAlign.Center,
                    fontSize = if (tv) 17.sp else 15.sp, lineHeight = if (tv) 25.sp else 22.sp)
                if (!state.tools) FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterHorizontally)) {
                    Action(if (issue.code == "updated") "重新打开" else "重试", Modifier.heightIn(min = 48.dp),
                        focus = tv, action = state::retry)
                    if (pos == null) Action("返回详情", Modifier.heightIn(min = 48.dp), action = leave)
                    else if (!tv && state.canSkip) Action("跳过此页", Modifier.heightIn(min = 48.dp), action = state::skip)
                }
            }
        }
    }
}

@Composable
private fun LoadingRing(modifier: Modifier) {
    CircularProgressIndicator(modifier.semantics { contentDescription = "正在读取" },
        color = mint, strokeWidth = 2.dp)
}

// A partial drag previews the destination. A committed turn can land on it.
@Composable
private fun BoxScope.PagePlaceholder(
    scene: Scene, state: ReaderState, loading: Boolean,
) {
    // Fill the exposed area from the first pixel, before the gap is
    // wide enough to fit a number. Do not tint the current page.
    Canvas(Modifier.fillMaxSize()) {
        val gap = state.gap
        if (gap == 0f) return@Canvas
        if (scene.strip) {
            drawRect(waitingPage, Offset(0f, if (gap > 0f) size.height - gap else 0f), Size(size.width, abs(gap)))
        } else {
            drawRect(waitingPage, Offset(if (gap > 0f) size.width - gap else 0f, 0f), Size(abs(gap), size.height))
        }
    }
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

private fun ReaderState.handleKey(event: KeyEvent, tv: Boolean): Boolean {
    if (!foreground) return false
    val code = event.nativeKeyEvent.keyCode
    val down = event.type == KeyEventType.KeyDown
    if (!tv && volume && (code == AndroidKey.KEYCODE_VOLUME_UP || code == AndroidKey.KEYCODE_VOLUME_DOWN)) {
        readingKey(if (code == AndroidKey.KEYCODE_VOLUME_UP) -1 else 1, down, event.nativeKeyEvent.repeatCount)
        return true
    }
    if (page == null) return false
    if (code == AndroidKey.KEYCODE_MENU) {
        if (down && event.nativeKeyEvent.repeatCount == 0) {
            if (tv) releaseKey()
            tools = !tools
        }
        return true
    }
    if (tools) return false
    val direction = when (code) {
        AndroidKey.KEYCODE_DPAD_UP, AndroidKey.KEYCODE_DPAD_LEFT -> -1
        AndroidKey.KEYCODE_DPAD_DOWN, AndroidKey.KEYCODE_DPAD_RIGHT -> 1
        AndroidKey.KEYCODE_DPAD_CENTER, AndroidKey.KEYCODE_ENTER, AndroidKey.KEYCODE_NUMPAD_ENTER -> {
            if (problem != null) return false
            if (down && event.nativeKeyEvent.repeatCount == 0) {
                if (tv) releaseKey()
                tools = true
            }
            return true
        }
        else -> return false
    }
    val vertical = code == AndroidKey.KEYCODE_DPAD_DOWN || code == AndroidKey.KEYCODE_DPAD_UP
    if (tv) readingKey(direction, down, event.nativeKeyEvent.repeatCount, vertical)
    else if (down) step(direction, vertical)
    return true
}

private fun Modifier.readerGestures(state: ReaderState, fling: FlingBehavior) = pointerInput(state, fling) {
    awaitEachGesture {
        val down = awaitFirstDown()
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
            state.initialDrag = if (!moving && finger?.pressed == true && !state.tools &&
                state.scene?.strip == false && state.drag == 0f &&
                abs(amount.x) > abs(amount.y) && abs(amount.x) > viewConfiguration.touchSlop / 2)
                amount.x else 0f
            if (moving && (event.changes.any { it.pressed } || finger != null && travel != Offset.Zero)) {
                if (state.tools) state.tools = false
                when {
                    message || state.onErrorPage -> Unit
                    state.scene?.strip == true -> state.scroll(-travel.y)
                    pinch -> state.zoom(event.calculateZoom(), travel, event.calculateCentroid())
                    state.zoom > 1f -> state.panZoomed(travel, abs(amount.x) > abs(amount.y))
                    state.dragging != 0 || abs(amount.x) > abs(amount.y) -> state.swipe(travel.x)
                }
                event.changes.forEach { it.consume() }
            }
        } while (event.changes.any { it.pressed })
        val elapsed = event.changes.first().uptimeMillis - down.uptimeMillis
        if (message != (state.onErrorPage || state.scene == null)) return@awaitEachGesture
        if (message) {
            val pos = state.page ?: return@awaitEachGesture
            val strip = state.viewport(pos).layout == Layout.Strip
            val x = down.position.x / size.width
            if (moving && !pinch) {
                val distance = if (strip) amount.y / size.height else amount.x / size.width
                if (abs(distance) > (if (elapsed < 225) .09f else .26f)) state.step(-distance.compareTo(0f))
            } else if (!moving && elapsed < viewConfiguration.longPressTimeoutMillis) {
                if (strip || x in 0.30f..0.70f || state.tools) state.tools = !state.tools
                else state.step(if (x < .30f) -1 else 1)
            }
        } else if (moving) {
            // The same touch can cross from a strip into an ordinary chapter.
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

@Composable
private fun PhoneTools(state: ReaderState, pos: Position, loading: Boolean, onBack: () -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    BackHandler(expanded) { expanded = false }
    val total = pos.book.data.total
    Column(Modifier.fillMaxSize()) {
        Surface(color = panel) {
            Row(Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.safeDrawing.only(
                WindowInsetsSides.Top + WindowInsetsSides.Horizontal)).padding(6.dp, 4.dp),
                verticalAlignment = Alignment.CenterVertically) {
                IconButton(onClick = onBack) {
                    Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回", Modifier.size(22.dp), tint = Color.White)
                }
                Text(pos.book.member.caption(), Modifier.weight(1f).padding(end = 8.dp),
                    color = Color.White, fontWeight = FontWeight.SemiBold, style = MaterialTheme.typography.bodyLarge,
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (loading) LoadingRing(Modifier.padding(end = 6.dp).size(14.dp))
                Text("${pos.page} / $total", Modifier.padding(end = 12.dp), color = mint,
                    fontWeight = FontWeight.SemiBold, style = MaterialTheme.typography.bodySmall)
            }
        }
        Box(Modifier.weight(1f).fillMaxWidth()) {
            if (expanded) {
                Box(Modifier.fillMaxSize().clickable(interactionSource = null, indication = null,
                    onClickLabel = "收起阅读设置") { expanded = false })
                Surface(Modifier.align(Alignment.BottomEnd).windowInsetsPadding(WindowInsets.safeDrawing.only(
                    WindowInsetsSides.Horizontal)).padding(10.dp, 8.dp)
                    .widthIn(max = 360.dp).fillMaxWidth(), shape = rounded, color = panel) {
                    PhoneSettings(state, pos)
                }
            }
        }
        Row(Modifier.fillMaxWidth().background(panel).windowInsetsPadding(
            WindowInsets.safeDrawing.only(WindowInsetsSides.Bottom + WindowInsetsSides.Horizontal))
            .padding(start = 16.dp, end = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) { if (total > 1) PageSlider(pos, state::jump) }
            IconToggleButton(expanded, { expanded = it }) {
                Icon(Icons.Filled.Settings, "阅读设置", Modifier.size(22.dp), tint = if (expanded) mint else Color.White)
            }
        }
    }
}

@Composable
private fun PhoneSettings(state: ReaderState, pos: Position) {
    Column(Modifier.verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text("本册阅读模式", color = muted, style = MaterialTheme.typography.bodySmall)
        FlowRow(Modifier.selectableGroup().background(Color(0xFF263941), rounded).padding(4.dp),
            maxItemsInEachRow = if (LocalDensity.current.fontScale > 1.35f) 1 else 3) {
            val current = state.mode(pos.book.member)
            for (mode in ReadingMode.entries) {
                val active = mode == current
                Box(Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(12.dp))
                    .background(if (active) mint else Color.Transparent)
                    .selectable(active, role = Role.RadioButton) {
                        if (!active) state.layout(mode)
                    }, contentAlignment = Alignment.Center) {
                    Text(mode.label, style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center,
                        fontWeight = FontWeight.Medium,
                        color = if (active) panel else Color.White)
                }
            }
        }
        HorizontalDivider(color = muted.copy(alpha = .16f))
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp)
            .toggleable(state.volume, role = Role.Switch) { state.toggleVolume() },
            verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text("音量键翻页", color = Color.White, style = MaterialTheme.typography.titleSmall)
                Text("所有漫画 · 长按连翻", color = muted, style = MaterialTheme.typography.labelMedium)
            }
            Switch(state.volume, onCheckedChange = null, colors = SwitchDefaults.colors(
                checkedTrackColor = mint, checkedThumbColor = panel, uncheckedTrackColor = Color(0xFF263941),
                uncheckedThumbColor = muted, uncheckedBorderColor = muted))
        }
        if (state.members.size > 1) {
            HorizontalDivider(color = muted.copy(alpha = .16f))
            Text("切换章节", color = muted, style = MaterialTheme.typography.bodySmall)
            Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                for (step in listOf(-1, 1)) {
                    val target = state.members.getOrNull(state.index + step)
                    if (target == null) Spacer(Modifier.weight(1f))
                    else OutlinedButton(onClick = { state.chapter(target) },
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp), shape = rounded,
                        border = BorderStroke(1.dp, muted.copy(alpha = .4f))) {
                        Text(if (step < 0) "上一章" else "下一章", color = Color.White)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PageSlider(pos: Position, onJump: (Int) -> Unit) {
    var page by remember(pos) { mutableFloatStateOf(pos.page.toFloat()) }
    val interaction = remember { MutableInteractionSource() }
    val dragging by interaction.collectIsDraggedAsState()
    val colors = SliderDefaults.colors(activeTrackColor = mint, inactiveTrackColor = Color(0xFF41505A))
    Box(Modifier.fillMaxWidth()) {
        Slider(page, { page = it }, interactionSource = interaction,
            modifier = Modifier.fillMaxWidth().padding(end = 10.dp)
                .semantics { contentDescription = "阅读进度" },
            valueRange = 1f..pos.book.data.total.toFloat(),
            onValueChangeFinished = { onJump(page.roundToInt()) },
            track = { SliderDefaults.Track(it, Modifier.height(5.dp), colors = colors,
                thumbTrackGapSize = 0.dp, drawStopIndicator = null) },
            thumb = {
                Box(Modifier.size(18.dp).background(mint, rounded), contentAlignment = Alignment.Center) {
                    if (dragging) Text(page.roundToInt().toString(),
                        Modifier.wrapContentSize(unbounded = true).offset(y = (-46).dp)
                            .background(mint, rounded).padding(12.dp, 5.dp),
                        color = panel, fontWeight = FontWeight.Bold)
                }
            })
    }
}

@Composable
private fun TelevisionTools(state: ReaderState, pos: Position, onBack: () -> Unit) {
    val layout = state.viewport(pos).layout
    val member = pos.book.member
    val total = pos.book.data.total
    val modes = remember { FocusRequester() }
    val current = state.mode(member)
    Column(Modifier.fillMaxSize()) {
        Row(Modifier.fillMaxWidth().background(panel).padding(30.dp, 12.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Action("‹  返回", action = onBack)
            Text(member.caption(), Modifier.weight(1f).padding(horizontal = 12.dp), fontWeight = FontWeight.SemiBold,
                color = Color.White, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (state.loading) LoadingRing(Modifier.padding(end = 8.dp).size(18.dp))
            Text("${pos.page} / $total", color = mint, fontWeight = FontWeight.Bold)
        }
        Spacer(Modifier.weight(1f))
        Column(Modifier.fillMaxWidth().background(panel).verticalScroll(rememberScrollState()).padding(30.dp, 14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp)) {
            if (total > 1) TelevisionProgress(state, pos, modes)
            Text("本册阅读模式", color = muted, fontSize = 14.sp)
            FlowRow(Modifier.fillMaxWidth().selectableGroup(), horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp)) {
                for (mode in ReadingMode.entries) {
                    val first = mode == ReadingMode.Auto
                    Action(mode.label, if (first) Modifier.focusRequester(modes) else Modifier,
                        focus = first && total == 1, selected = mode == current) {
                        if (mode == current) state.tools = false else state.layout(mode)
                    }
                }
            }
            FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp)) {
                if (layout == Layout.Strip) Action("继续阅读") { state.tools = false }
                else Action(if (layout == Layout.Width) "整页" else "适宽") { state.layout() }
                state.members.getOrNull(state.index - 1)?.let { previous ->
                    Action("上一章") { state.chapter(previous) }
                }
                state.members.getOrNull(state.index + 1)?.let { next ->
                    Action("下一章") { state.chapter(next) }
                }
            }
        }
    }
}

@Composable
private fun TelevisionProgress(state: ReaderState, pos: Position, modes: FocusRequester) {
    val total = pos.book.data.total
    // Follow incoming pages until the user starts seeking. A delayed
    // scroll within this book must not replace the chosen target.
    var preview by remember(pos.book) { mutableStateOf<Int?>(null) }
    fun page() = preview ?: pos.page
    var held by remember(pos.book) { mutableIntStateOf(0) }
    val focus = remember { FocusRequester() }
    val manager = LocalFocusManager.current
    var focused by remember { mutableStateOf(false) }
    val active = focused && state.foreground && LocalWindowInfo.current.isWindowFocused
    val timeout = LocalViewConfiguration.current.longPressTimeoutMillis
    LaunchedEffect(Unit) { focus.requestFocus() }
    // Some remotes do not send repeat events. A hold covers the book in
    // around twenty steps, without issuing a page request until confirmation.
    LaunchedEffect(pos.book, active, held) {
        if (!active) held = 0
        if (held == 0) return@LaunchedEffect
        delay(timeout)
        val step = (total / 20).coerceAtLeast(1)
        while (held != 0) {
            val next = (page() + held * step).coerceIn(1, total)
            if (next == page()) break
            preview = next
            delay(180)
        }
    }
    fun handle(event: KeyEvent): Boolean {
        val down = event.type == KeyEventType.KeyDown
        val first = down && event.nativeKeyEvent.repeatCount == 0
        when (val code = event.nativeKeyEvent.keyCode) {
            AndroidKey.KEYCODE_DPAD_LEFT, AndroidKey.KEYCODE_DPAD_RIGHT -> {
                val direction = if (code == AndroidKey.KEYCODE_DPAD_LEFT) -1 else 1
                if (first && held != direction) {
                    held = direction
                    preview = (page() + direction).coerceIn(1, total)
                } else if (!down && held == direction) held = 0
            }
            // Material's default slider also changes its value on up/down.
            AndroidKey.KEYCODE_DPAD_UP, AndroidKey.KEYCODE_DPAD_DOWN -> if (first) {
                if (code == AndroidKey.KEYCODE_DPAD_DOWN) modes.requestFocus()
                else manager.moveFocus(FocusDirection.Up)
            }
            AndroidKey.KEYCODE_DPAD_CENTER, AndroidKey.KEYCODE_ENTER, AndroidKey.KEYCODE_NUMPAD_ENTER ->
                if (first) state.jump(page())
            else -> return false
        }
        return true
    }
    Column(Modifier.fillMaxWidth().background(if (focused) Color(0xFF263941) else Color.Transparent, rounded)
        .border(2.dp, if (focused) mint else Color.Transparent, rounded).padding(horizontal = 14.dp, vertical = 6.dp)) {
        Text("左右选页  ·  长按快进或快退  ·  确认跳页  ·  返回取消", color = muted, fontSize = 14.sp)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Slider(page().toFloat(), { preview = it.roundToInt() }, valueRange = 1f..total.toFloat(),
                onValueChangeFinished = { state.jump(page()) },
                modifier = Modifier.weight(1f).focusRequester(focus).onFocusChanged {
                    focused = it.isFocused
                    if (!focused) {
                        held = 0
                        preview = null
                    }
                }.onPreviewKeyEvent(::handle).semantics { contentDescription = "阅读进度" })
            Text("第 ${page()} 页", Modifier.padding(start = 12.dp), color = mint, fontWeight = FontWeight.Bold)
        }
    }
}

@Composable
private fun Action(
    label: String, modifier: Modifier = Modifier,
    focus: Boolean = false, selected: Boolean? = null, action: () -> Unit,
) {
    val request = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }
    if (focus) LaunchedEffect(Unit) { request.requestFocus() }
    val bg = if (focused) mint else Color(0xFF263941)
    val color = if (focused) panel else if (selected == true) mint else Color.White
    val control = if (selected == null) Modifier.clickable(onClick = action)
        else Modifier.selectable(selected, role = Role.RadioButton, onClick = action)
    Row(modifier.focusRequester(request).onFocusChanged { focused = it.isFocused }
        .background(bg, rounded).then(control).heightIn(min = 46.dp)
        .padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
        if (selected == true) Icon(Icons.Filled.Check, null, Modifier.padding(end = 4.dp).size(16.dp), tint = color)
        Text(label, fontWeight = FontWeight.SemiBold, color = color,
            fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}
