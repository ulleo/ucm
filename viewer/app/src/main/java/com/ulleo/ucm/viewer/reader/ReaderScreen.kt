package com.ulleo.ucm.viewer.reader

import android.app.Activity
import android.view.KeyEvent as AndroidKey
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.focus.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.shelf.ReadingProgress
import com.ulleo.ucm.viewer.shelf.ReadingStart
import kotlinx.coroutines.awaitCancellation
import kotlin.math.abs
import kotlin.math.roundToInt

private val panel = Color(0xF0121E25)
private val mint = Color(0xFF84EBC8)
private val muted = Color(0xFFC0D3D8)
private val rounded = RoundedCornerShape(16.dp)

@Composable
fun ReaderScreen(
    remote: ViewerRemote,
    tv: Boolean,
    start: ReadingStart,
    onProgress: (ReadingProgress) -> Unit,
    onBack: () -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val state = remember(remote, start, tv) {
        ReaderState(scope, remote, context.getSharedPreferences("reader", 0), start, tv, onProgress)
    }
    val focus = remember { FocusRequester() }
    val scene = state.scene
    val issue = state.problem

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
    LaunchedEffect(state.tools, issue) {
        if (!state.tools && issue == null) focus.requestFocus()
    }
    Box(Modifier.fillMaxSize().background(Color(0xFF05080A)).onSizeChanged(state::resize)
        .onPreviewKeyEvent { state.handleKey(it, tv) }) {
        val gestures = if (tv || issue != null) Modifier else Modifier.readerGestures(state)
        Box(Modifier.fillMaxSize().clipToBounds().focusRequester(focus).focusable()
            .then(gestures)) {
            if (scene != null) {
                val preview = state.preview
                val active = state.foreground && issue == null
                // Keep playback keyed by the decoded image through pan, zoom and tool changes.
                Box(Modifier.fillMaxSize().graphicsLayer {
                    translationX = state.pan.x + state.drag
                    translationY = state.pan.y
                    scaleX = state.zoom
                    scaleY = state.zoom
                }.drawWithContent {
                    drawContent()
                    if (active) state.shown(scene)
                }) {
                    for (tile in scene.tiles) key(tile.picture) { PageTile(tile, active) }
                }
                if (preview != null) {
                    Box(Modifier.fillMaxSize().graphicsLayer {
                        translationX = state.drag + (if (state.drag < 0) size.width else -size.width)
                    }) {
                        for (tile in preview.tiles) key(tile.picture) { PageTile(tile, false) }
                    }
                }
            }
        }
        if (scene != null && !state.tools && issue == null) {
            if (scene.boundary != null && !tv) {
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
        if (state.loading && issue == null) {
            Row(Modifier.align(Alignment.Center).background(panel, rounded).padding(18.dp),
                verticalAlignment = Alignment.CenterVertically) {
                CircularProgressIndicator(Modifier.size(18.dp), color = mint, strokeWidth = 2.dp)
                Text("  正在读取…", color = Color.White)
            }
        }
        if (state.tools && scene != null) ReaderTools(state, scene, tv, leave)
        if (issue != null) {
            Column(Modifier.align(Alignment.Center).padding(22.dp).widthIn(max = 460.dp)
                .background(panel, rounded).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                Text(issue.message, color = Color.White, fontSize = 17.sp, lineHeight = 25.sp)
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Action(if (issue.code == "updated") "重新打开" else "重试", focus = true, action = state::retry)
                    if (issue.code == "bad_page") Action("跳过此页", action = state::skip)
                    Action("返回详情", action = leave)
                }
            }
        }
    }
}

private fun ReaderState.handleKey(event: KeyEvent, tv: Boolean): Boolean {
    if (!foreground || problem != null || scene == null) return false
    val code = event.nativeKeyEvent.keyCode
    val down = event.type == KeyEventType.KeyDown
    if (code == AndroidKey.KEYCODE_MENU) {
        if (down && event.nativeKeyEvent.repeatCount == 0) tools = !tools
        return true
    }
    if (tools) return false
    val direction = when (code) {
        AndroidKey.KEYCODE_DPAD_UP, AndroidKey.KEYCODE_DPAD_LEFT -> -1
        AndroidKey.KEYCODE_DPAD_DOWN, AndroidKey.KEYCODE_DPAD_RIGHT -> 1
        AndroidKey.KEYCODE_VOLUME_UP -> if (volume && !tv) -1 else return false
        AndroidKey.KEYCODE_VOLUME_DOWN -> if (volume && !tv) 1 else return false
        AndroidKey.KEYCODE_DPAD_CENTER, AndroidKey.KEYCODE_ENTER, AndroidKey.KEYCODE_NUMPAD_ENTER -> {
            if (down && event.nativeKeyEvent.repeatCount == 0) tools = true
            return true
        }
        else -> return false
    }
    if (down) step(direction, code == AndroidKey.KEYCODE_DPAD_DOWN || code == AndroidKey.KEYCODE_DPAD_UP)
    return true
}

private fun Modifier.readerGestures(state: ReaderState) = pointerInput(state) {
    awaitEachGesture {
        val down = awaitFirstDown()
        state.beginGesture()
        var amount = Offset.Zero
        var moving = false
        var pinch = false
        var event = currentEvent
        do {
            event = awaitPointerEvent()
            val delta = event.calculatePan()
            amount += delta
            if (event.changes.size > 1) pinch = true
            if (amount.getDistance() > viewConfiguration.touchSlop || pinch) moving = true
            if (moving && event.changes.any { it.pressed }) {
                if (state.tools) state.tools = false
                when {
                    state.scene?.strip == true -> state.scroll(-delta.y)
                    pinch || state.zoom > 1f -> state.zoom(event.calculateZoom(), delta, event.calculateCentroid())
                    abs(amount.x) > abs(amount.y) -> state.swipe(delta.x)
                }
                event.changes.forEach { it.consume() }
            }
        } while (event.changes.any { it.pressed })
        val elapsed = event.changes.first().uptimeMillis - down.uptimeMillis
        if (moving) {
            state.settle(elapsed < 225 && abs(amount.x) > size.width * .09f)
        } else if (elapsed < viewConfiguration.longPressTimeoutMillis) {
            val x = down.position.x / size.width
            when {
                state.scene == null -> Unit
                state.scene?.strip == true -> state.tools = !state.tools
                x in 0.30f..0.70f -> state.centerTap(down.position, viewConfiguration.doubleTapTimeoutMillis)
                state.tools -> state.tools = false
                state.zoom == 1f -> state.step(if (x < .30f) -1 else 1)
            }
        }
    }
}

@Composable
private fun BoxScope.ReaderTools(state: ReaderState, scene: Scene, tv: Boolean, onBack: () -> Unit) {
    val pos = scene.pos
    val member = pos.book.member
    val total = pos.book.data.total
    val margin = if (tv) 30.dp else 12.dp
    var page by remember(pos) { mutableFloatStateOf(pos.page.toFloat()) }
    Row(Modifier.align(Alignment.TopCenter).fillMaxWidth().background(panel).padding(margin, 12.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Action("‹  返回", action = onBack)
        Text(member.caption(), Modifier.weight(1f).padding(horizontal = 12.dp), fontWeight = FontWeight.SemiBold,
            color = Color.White, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text("${page.roundToInt()} / $total", color = mint, fontWeight = FontWeight.Bold)
    }
    Column(Modifier.align(Alignment.BottomCenter).fillMaxWidth().background(panel)
        .heightIn(max = 300.dp).verticalScroll(rememberScrollState()).padding(margin, 14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (!tv && total > 1) {
            Slider(page, { page = it }, valueRange = 1f..total.toFloat(),
                onValueChangeFinished = { state.jump(page.roundToInt()) },
                colors = SliderDefaults.colors(thumbColor = mint, activeTrackColor = mint,
                    inactiveTrackColor = Color(0xFF41505A)))
        }
        if (!tv) {
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                for (mode in ReadingMode.entries) {
                    Action(mode.label, Modifier.weight(1f), selected = state.mode(member) == mode) {
                        state.layout(mode)
                    }
                }
            }
        }
        FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (tv && !scene.strip) {
                Action(if (scene.view.layout == Layout.Width) "整页" else "适宽", focus = true) { state.layout() }
            }
            if (tv && scene.strip) Action("继续阅读", focus = true) { state.tools = false }
            state.members.getOrNull(state.index - 1)?.let { previous ->
                Action("上一章") { state.chapter(previous) }
            }
            state.members.getOrNull(state.index + 1)?.let { next ->
                Action("下一章") { state.chapter(next) }
            }
            if (!tv) Action("音量键翻页 · " + if (state.volume) "开" else "关",
                selected = state.volume, action = state::toggleVolume)
        }
        if (tv) Text(if (scene.strip) "方向键上下滚动" else "左右翻页  ·  上下阅读  ·  返回收起工具",
            fontSize = 14.sp, color = muted)
    }
}

@Composable
private fun Action(
    label: String, modifier: Modifier = Modifier,
    focus: Boolean = false, selected: Boolean = false, action: () -> Unit,
) {
    val request = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }
    if (focus) LaunchedEffect(Unit) { request.requestFocus() }
    val bg = if (focused || selected) mint else Color(0xFF263941)
    Box(modifier.focusRequester(request).onFocusChanged { focused = it.isFocused }
        .background(bg, rounded).clickable(onClick = action).heightIn(min = 46.dp)
        .padding(horizontal = 12.dp), contentAlignment = Alignment.Center) {
        Text(label, fontWeight = FontWeight.SemiBold, color = if (focused || selected) panel else Color.White,
            fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}
