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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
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
    val scene = state.layoutScene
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
                    // Same tiles, different strip offset. Read the current
                    // frame during drawing so a drag need not recompose them.
                    if (scene !== state.layoutScene) return@drawWithContent
                    val frame = state.scene ?: return@drawWithContent
                    translate(top = (scene.offset - frame.offset).toFloat()) { this@drawWithContent.drawContent() }
                    if (active) state.shown(frame)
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
            if (!tv) {
                Text("${scene.pos.page} / ${scene.pos.book.data.total}",
                    Modifier.align(Alignment.BottomEnd).safeDrawingPadding().padding(12.dp)
                        .background(panel.copy(alpha = .78f), rounded).padding(9.dp, 3.dp),
                    color = Color.White, fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Medium)
            }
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
        if (state.tools && scene != null) {
            if (tv) TelevisionTools(state, scene, leave)
            else if (issue == null) PhoneTools(state, scene.pos, leave)
        }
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
    if (!foreground) return false
    val code = event.nativeKeyEvent.keyCode
    val down = event.type == KeyEventType.KeyDown
    if (!tv && volume && (code == AndroidKey.KEYCODE_VOLUME_UP || code == AndroidKey.KEYCODE_VOLUME_DOWN)) {
        if (down) step(if (code == AndroidKey.KEYCODE_VOLUME_UP) -1 else 1)
        return true
    }
    if (problem != null || scene == null) return false
    if (code == AndroidKey.KEYCODE_MENU) {
        if (down && event.nativeKeyEvent.repeatCount == 0) tools = !tools
        return true
    }
    if (tools) return false
    val direction = when (code) {
        AndroidKey.KEYCODE_DPAD_UP, AndroidKey.KEYCODE_DPAD_LEFT -> -1
        AndroidKey.KEYCODE_DPAD_DOWN, AndroidKey.KEYCODE_DPAD_RIGHT -> 1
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
            if (event.changes.size > 1) pinch = true
            // calculatePan excludes a lifting finger. Include its last
            // displacement, and the distance accumulated before touch slop.
            val finger = event.changes.singleOrNull()?.takeUnless { pinch }
            val delta = if (finger != null) finger.position - finger.previousPosition else event.calculatePan()
            amount += delta
            val travel = if (moving || pinch) delta else amount
            if (amount.getDistance() > viewConfiguration.touchSlop || pinch) moving = true
            if (moving && (event.changes.any { it.pressed } || finger != null && travel != Offset.Zero)) {
                if (state.tools) state.tools = false
                when {
                    state.scene?.strip == true -> state.scroll(-travel.y)
                    pinch -> state.zoom(event.calculateZoom(), travel, event.calculateCentroid())
                    state.zoom > 1f -> state.panZoomed(travel, abs(amount.x) > abs(amount.y))
                    state.dragging != 0 || abs(amount.x) > abs(amount.y) -> state.swipe(travel.x)
                }
                event.changes.forEach { it.consume() }
            }
        } while (event.changes.any { it.pressed })
        val elapsed = event.changes.first().uptimeMillis - down.uptimeMillis
        if (moving) {
            state.settle(elapsed < 225 && abs(state.drag) > size.width * .09f)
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
private fun PhoneTools(state: ReaderState, pos: Position, onBack: () -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    BackHandler(expanded) { expanded = false }
    val total = pos.book.data.total
    Column(Modifier.fillMaxSize()) {
        Surface(color = panel) {
            Row(Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.safeDrawing.only(
                WindowInsetsSides.Top + WindowInsetsSides.Horizontal)).padding(6.dp, 4.dp),
                verticalAlignment = Alignment.CenterVertically) {
                IconButton(onClick = onBack) {
                    Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回", tint = Color.White)
                }
                Text(pos.book.member.caption(), Modifier.weight(1f).padding(end = 8.dp),
                    color = Color.White, fontWeight = FontWeight.SemiBold,
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text("${pos.page} / $total", color = mint, fontWeight = FontWeight.SemiBold, fontSize = 14.sp)
                IconToggleButton(expanded, { expanded = it }) {
                    Icon(Icons.Filled.Settings, "阅读设置", tint = if (expanded) mint else Color.White)
                }
            }
        }
        Box(Modifier.weight(1f).fillMaxWidth()) {
            if (expanded) {
                Box(Modifier.fillMaxSize().clickable(interactionSource = null, indication = null,
                    onClickLabel = "收起阅读设置") { expanded = false })
                Surface(Modifier.align(Alignment.TopEnd).safeDrawingPadding().padding(10.dp, 8.dp)
                    .widthIn(max = 360.dp).fillMaxWidth(), shape = rounded, color = panel) {
                    PhoneSettings(state, pos)
                }
            }
        }
        if (total > 1) PageSlider(pos, state::jump)
    }
}

@Composable
private fun PhoneSettings(state: ReaderState, pos: Position) {
    Column(Modifier.verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text("本册阅读模式", color = muted, fontSize = 14.sp, lineHeight = 18.sp)
        Row(Modifier.selectableGroup().background(Color(0xFF263941), rounded).padding(4.dp)) {
            val current = state.mode(pos.book.member)
            for (mode in ReadingMode.entries) {
                val active = mode == current
                Box(Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(12.dp))
                    .background(if (active) mint else Color.Transparent)
                    .selectable(active, role = Role.RadioButton) {
                        if (!active) state.layout(mode)
                    }, contentAlignment = Alignment.Center) {
                    Text(mode.label, fontSize = 14.sp, fontWeight = FontWeight.Medium,
                        color = if (active) panel else Color.White)
                }
            }
        }
        HorizontalDivider(color = muted.copy(alpha = .16f))
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp)
            .toggleable(state.volume, role = Role.Switch) { state.toggleVolume() },
            verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text("音量键翻页", color = Color.White, fontWeight = FontWeight.Medium)
                Text("适用于本机所有漫画", color = muted, fontSize = 12.sp, lineHeight = 18.sp)
            }
            Switch(state.volume, onCheckedChange = null, colors = SwitchDefaults.colors(
                checkedTrackColor = mint, checkedThumbColor = panel, uncheckedTrackColor = Color(0xFF263941),
                uncheckedThumbColor = muted, uncheckedBorderColor = muted))
        }
        if (state.members.size > 1) {
            HorizontalDivider(color = muted.copy(alpha = .16f))
            Text("切换章节", color = muted, fontSize = 14.sp, lineHeight = 18.sp)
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
    Box(Modifier.fillMaxWidth().background(panel)) {
        Slider(page, { page = it }, interactionSource = interaction,
            modifier = Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.safeDrawing.only(
                WindowInsetsSides.Bottom + WindowInsetsSides.Horizontal)).padding(horizontal = 22.dp)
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
private fun BoxScope.TelevisionTools(state: ReaderState, scene: Scene, onBack: () -> Unit) {
    val pos = scene.pos
    val member = pos.book.member
    val total = pos.book.data.total
    Row(Modifier.align(Alignment.TopCenter).fillMaxWidth().background(panel).padding(30.dp, 12.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Action("‹  返回", action = onBack)
        Text(member.caption(), Modifier.weight(1f).padding(horizontal = 12.dp), fontWeight = FontWeight.SemiBold,
            color = Color.White, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text("${pos.page} / $total", color = mint, fontWeight = FontWeight.Bold)
    }
    Column(Modifier.align(Alignment.BottomCenter).fillMaxWidth().background(panel)
        .heightIn(max = 300.dp).verticalScroll(rememberScrollState()).padding(30.dp, 14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)) {
        FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (!scene.strip) {
                Action(if (scene.view.layout == Layout.Width) "整页" else "适宽", focus = true) { state.layout() }
            }
            if (scene.strip) Action("继续阅读", focus = true) { state.tools = false }
            state.members.getOrNull(state.index - 1)?.let { previous ->
                Action("上一章") { state.chapter(previous) }
            }
            state.members.getOrNull(state.index + 1)?.let { next ->
                Action("下一章") { state.chapter(next) }
            }
        }
        Text(if (scene.strip) "方向键上下滚动" else "左右翻页  ·  上下阅读  ·  返回收起工具",
            fontSize = 14.sp, color = muted)
    }
}

@Composable
private fun Action(
    label: String, modifier: Modifier = Modifier,
    focus: Boolean = false, action: () -> Unit,
) {
    val request = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }
    if (focus) LaunchedEffect(Unit) { request.requestFocus() }
    val bg = if (focused) mint else Color(0xFF263941)
    Box(modifier.focusRequester(request).onFocusChanged { focused = it.isFocused }
        .background(bg, rounded).clickable(onClick = action).heightIn(min = 46.dp)
        .padding(horizontal = 12.dp), contentAlignment = Alignment.Center) {
        Text(label, fontWeight = FontWeight.SemiBold, color = if (focused) panel else Color.White,
            fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}
