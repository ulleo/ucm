package com.ulleo.ucm.viewer.reader

import android.view.KeyEvent as AndroidKey
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalViewConfiguration
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay
import java.time.LocalTime
import java.time.format.DateTimeFormatter
import kotlin.math.roundToInt

private val badge = Color(0xA3071014)
private val button = RoundedCornerShape(11.dp)

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun KeyTips(vararg keys: Pair<String, String>) {
    FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(15.dp, Alignment.CenterHorizontally),
        verticalArrangement = Arrangement.spacedBy(4.dp)) {
        for ((key, title) in keys) Row(verticalAlignment = Alignment.CenterVertically) {
            Text(key, Modifier.background(Color(0x1AEDFFFF), RoundedCornerShape(6.dp)).padding(5.dp, 2.dp),
                color = mint, fontSize = 12.sp, lineHeight = 17.sp, fontWeight = FontWeight.SemiBold)
            Text(title, Modifier.padding(start = 5.dp), color = Color.White, fontSize = 13.sp, lineHeight = 18.sp)
        }
    }
}

@Composable
private fun Clock(modifier: Modifier = Modifier) {
    val time by produceState("") {
        val format = DateTimeFormatter.ofPattern("HH:mm")
        while (true) {
            val now = LocalTime.now()
            value = format.format(now)
            delay((60 - now.second) * 1000L - now.nano / 1_000_000L)
        }
    }
    Text(time, modifier.semantics { contentDescription = "当前时间" }, color = Color.White,
        fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.SemiBold)
}

private enum class Target { Progress, Settings, Previous, Next }

@Composable
internal fun ReaderControls(
    state: ReaderState, pos: Position, tv: Boolean, display: ReaderDisplay, settings: Boolean, showSettings: (Boolean) -> Unit,
    loading: Boolean, prefetchAhead: Int, selectPrefetch: (Int) -> Unit, update: (ReaderDisplay) -> Unit,
) {
    // Keep the entry point while settings are open. Reopening the tools always starts at progress.
    var target by remember(state.tools) { mutableStateOf(Target.Progress) }
    val fallback by remember(state) { derivedStateOf { state.firstFramePage } }
    var announced by remember(fallback) { mutableStateOf(false) }
    if (settings) {
        ReaderSettings(state, tv, display, prefetchAhead, selectPrefetch, update) { showSettings(false) }
        return
    }
    val total = pos.book.data.total
    var preview by remember(pos.book, state.tools, target) { mutableStateOf<Int?>(null) }
    val label = preview?.let { "第 $it 页" } ?: "${pos.page} / $total"
    val previous = state.members.getOrNull(state.index - 1)
    val next = state.members.getOrNull(state.index + 1)
    val focus = remember { FocusRequester() }
    val chapter = if (target == Target.Previous) previous else if (target == Target.Next) next else null
    val open = state.tools
    val keys = if (!tv || !open) Modifier else {
        Modifier.tvNavigation(state, pos, target, previous != null, next != null, { target = it },
            { preview }, { preview = it }) {
            when {
                target == Target.Settings -> showSettings(true)
                chapter != null -> state.chapter(chapter)
                preview != null -> state.jump(checkNotNull(preview))
                else -> state.tools = false
            }
        }
    }
    fun Modifier.target(item: Target) = if (tv && target == item) focusRequester(focus) else this
    val docked = open && (!tv || display.pageAbove == display.trackAbove)
    val showBadge = if (open) !docked else display.pageVisible
    val chapterError = state.chapterIssue
    BoxWithConstraints(Modifier.fillMaxSize().then(keys).safeDrawingPadding()) {
        if (tv && open) LaunchedEffect(target, pos.book) {
            if (chapter == null && (target == Target.Next || target == Target.Previous)) target = Target.Progress
            else focus.requestFocus()
        }
        val portrait = !tv && maxWidth <= maxHeight
        val side = when { tv -> 26.dp; portrait -> 17.dp; else -> 32.dp }
        val lift = if (tv) 16.dp else if (portrait) 22.dp else 25.dp
        val frame = Modifier.fillMaxSize().padding(start = side, end = side, top = 12.dp, bottom = lift)
        Box(frame) {
            if (!open) {
                if (display.clockVisible) Clock(Modifier.align(Alignment.TopStart).background(badge, rounded).padding(11.dp, 4.dp))
                if (chapterError != null) {
                    ChapterRetry(chapterError, tv, Modifier.align(Alignment.TopCenter).padding(top = 36.dp), state::retryChapter)
                } else if (state.notice.isNotEmpty() || fallback != null && !announced && state.foreground) {
                    // Time the hint only while the page and the hint are both
                    // visible. A volume-key turn under settings can change both.
                    val text = if (state.notice.isNotEmpty()) state.notice else {
                        LaunchedEffect(fallback) { delay(1800); announced = true }
                        "动图无法播放，已显示静态首帧"
                    }
                    Text(text, Modifier.align(Alignment.TopCenter)
                        .padding(top = if (display.clockVisible || showBadge && display.pageAbove) 36.dp else 0.dp)
                        .background(panel, rounded).padding(14.dp, 7.dp), color = Color.White,
                        maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
            if (showBadge || !open && !tv && loading) {
                Row(Modifier.align(if (display.pageAbove) Alignment.TopEnd else Alignment.BottomEnd)
                    .padding(top = if (open && display.pageAbove) 61.dp else 0.dp)
                    .background(badge, rounded).padding(11.dp, 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (!tv && loading) LoadingRing(Modifier.padding(end = 6.dp).size(14.dp))
                    if (showBadge) Text(label, color = Color.White, fontWeight = FontWeight.Medium,
                        fontSize = if (tv) 15.sp else 13.sp, lineHeight = 19.sp)
                }
            }
            if (open) {
                val plate = Modifier.widthIn(max = if (tv) 780.dp else 610.dp).fillMaxWidth()
                    .background(panel, rounded).border(1.dp, edge, rounded)
                    // Hit-test the whole plate, including padding, without consuming child gestures.
                    .pointerInput(Unit) {}.padding(6.dp, 3.dp)
                val seek: @Composable () -> Unit = {
                    val chapters: @Composable () -> Unit = {
                        ChapterButton(false, tv, previous != null, tv && target == Target.Previous, Modifier.target(Target.Previous)) {
                            previous?.let(state::chapter)
                        }
                        ChapterButton(true, tv, next != null, tv && target == Target.Next, Modifier.target(Target.Next)) {
                            next?.let(state::chapter)
                        }
                    }
                    val rail: @Composable (Modifier) -> Unit = {
                        Progress(pos, preview, tv, tv && target == Target.Progress, it.target(Target.Progress),
                            { value -> preview = value }) {
                            preview?.let(state::jump)
                            preview = null
                        }
                    }
                    if (portrait) rail(Modifier.fillMaxWidth().padding(horizontal = 10.dp))
                    Row(Modifier.fillMaxWidth().padding(end = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                        chapters()
                        if (portrait) Spacer(Modifier.weight(1f))
                        else {
                            VerticalDivider(Modifier.height(22.dp).padding(horizontal = 8.dp), color = edge)
                            rail(Modifier.weight(1f))
                        }
                        if (docked) {
                            if (loading) LoadingRing(Modifier.padding(start = 6.dp).size(14.dp))
                            Text(label, Modifier.padding(start = 8.dp), color = mint, fontSize = 14.sp,
                                fontWeight = FontWeight.SemiBold)
                        }
                    }
                    if (tv) Box(Modifier.padding(top = 4.dp, bottom = 7.dp)) {
                        when (target) {
                            Target.Settings -> KeyTips("确认" to "阅读设置", "↓" to "回进度条", "返回" to "收起")
                            Target.Next, Target.Previous -> KeyTips("← →" to "选章", "确认" to "切换章节", "↑" to "回进度条", "返回" to "收起")
                            Target.Progress -> {
                                val tips = buildList {
                                    if (total > 1) {
                                        add("← →" to "选页")
                                        add("确认" to "跳页")
                                    }
                                    if (previous != null || next != null) add("↓" to "选章")
                                    add("↑" to "设置")
                                    add("返回" to "收起")
                                }
                                KeyTips(*tips.toTypedArray())
                            }
                        }
                    }
                }
                val chapterLabel: @Composable () -> Unit = {
                    if (tv && chapter != null) {
                        val boundary = when {
                            previous == null -> "已是首章 · "
                            next == null -> "已是末章 · "
                            else -> ""
                        }
                        val name = if (target == Target.Next) "下一章" else "上一章"
                        Text("$boundary$name · ${chapter.caption()}",
                            Modifier.background(glass, rounded).padding(14.dp, 7.dp), color = mint, fontSize = 14.sp,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
                Column(Modifier.align(Alignment.TopCenter).widthIn(max = if (tv) 780.dp else 610.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Column(plate) {
                        Row(Modifier.padding(start = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (display.clockVisible) {
                                Clock()
                                VerticalDivider(Modifier.padding(horizontal = 10.dp).height(21.dp), color = edge)
                            }
                            Text(pos.book.member.caption(), Modifier.weight(1f), fontWeight = FontWeight.SemiBold,
                                color = Color.White, maxLines = 1, overflow = TextOverflow.Ellipsis, fontSize = 15.sp)
                            val selected = tv && target == Target.Settings
                            IconButton(onClick = { showSettings(true) },
                                modifier = Modifier.target(Target.Settings).background(if (selected) mint else Color.Transparent, button)) {
                                Icon(Icons.Filled.Settings, "阅读设置", tint = if (selected) Color.Black else Color.White)
                            }
                        }
                        if (display.trackAbove) {
                            HorizontalDivider(color = edge)
                            seek()
                        }
                    }
                    if (display.trackAbove) chapterLabel()
                    if (!tv && chapterError != null) {
                        ChapterRetry(chapterError, false, Modifier.align(Alignment.CenterHorizontally), state::retryChapter)
                    }
                }
                if (!display.trackAbove) Column(Modifier.align(Alignment.BottomCenter).widthIn(max = if (tv) 780.dp else 610.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    chapterLabel()
                    Column(plate) { seek() }
                }
            }
        }
    }
}

@Composable
private fun ChapterRetry(message: String, tv: Boolean, modifier: Modifier, retry: () -> Unit) {
    Row(modifier.background(glass, rounded).padding(start = 12.dp, end = 6.dp, top = 5.dp, bottom = 5.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Text(message, Modifier.weight(1f, fill = false), color = Color.White, maxLines = 3,
            overflow = TextOverflow.Ellipsis, fontSize = 14.sp)
        RetryButton(tv, "重试", false, retry)
    }
}

@Composable
private fun Modifier.tvNavigation(
    state: ReaderState, pos: Position, target: Target, previous: Boolean, next: Boolean, move: (Target) -> Unit,
    preview: () -> Int?, select: (Int?) -> Unit, confirm: () -> Unit,
): Modifier {
    val total = pos.book.data.total
    var held by remember(pos.book, target) { mutableIntStateOf(0) }
    val active = state.foreground && LocalWindowInfo.current.isWindowFocused
    val timeout = LocalViewConfiguration.current.longPressTimeoutMillis
    fun seek(delta: Int) = select(((preview() ?: pos.page) + delta).coerceIn(1, total))
    LaunchedEffect(active, held) {
        if (!active) {
            held = 0
            select(null)
        }
        if (held == 0) return@LaunchedEffect
        delay(timeout)
        // Some remotes never send key repeats. Cover a long book in about twenty steps.
        while (held != 0) {
            val before = preview()
            seek(held * (total / 20).coerceAtLeast(1))
            if (before == preview()) break
            delay(180)
        }
    }
    return onPreviewKeyEvent { event ->
        val down = event.type == KeyEventType.KeyDown
        val first = down && event.nativeKeyEvent.repeatCount == 0
        when (val code = event.nativeKeyEvent.keyCode) {
            AndroidKey.KEYCODE_DPAD_LEFT, AndroidKey.KEYCODE_DPAD_RIGHT -> {
                val direction = if (code == AndroidKey.KEYCODE_DPAD_LEFT) -1 else 1
                if (target == Target.Progress) {
                    if (first && total > 1) {
                        held = direction
                        seek(direction)
                    } else if (!down && held == direction) held = 0
                } else if (first && target != Target.Settings) {
                    if (direction < 0 && previous) move(Target.Previous)
                    if (direction > 0 && next) move(Target.Next)
                }
            }
            AndroidKey.KEYCODE_DPAD_DOWN -> if (first) when {
                target == Target.Settings -> move(Target.Progress)
                target == Target.Progress && next -> move(Target.Next)
                target == Target.Progress && previous -> move(Target.Previous)
            }
            AndroidKey.KEYCODE_DPAD_UP -> if (first) when (target) {
                Target.Progress -> move(Target.Settings)
                Target.Next, Target.Previous -> move(Target.Progress)
                Target.Settings -> Unit
            }
            AndroidKey.KEYCODE_DPAD_CENTER, AndroidKey.KEYCODE_ENTER, AndroidKey.KEYCODE_NUMPAD_ENTER ->
                if (first) confirm()
            else -> return@onPreviewKeyEvent false
        }
        true
    }
}

@Composable
private fun ChapterButton(next: Boolean, tv: Boolean, enabled: Boolean, selected: Boolean, modifier: Modifier, click: () -> Unit) {
    val label = if (next) "下一章" else "上一章"
    Box(modifier.size(48.dp).alpha(if (enabled) 1f else .38f).clip(button)
        .background(if (selected) mint else Color.Transparent)
        .clickable(enabled = enabled, onClick = click).semantics { contentDescription = label },
        contentAlignment = Alignment.Center) {
        val ink = if (selected) Color(0xFF091F23) else Color.White
        val path = remember { Path().apply { moveTo(5f, 5f); lineTo(15f, 12f); lineTo(5f, 19f); close() } }
        Canvas(Modifier.size(if (tv) 20.dp else 22.dp)) {
            val unit = size.width / 24
            scale(if (next) unit else -unit, unit, Offset.Zero) {
                val offset = if (next) 0f else -24f
                translate(left = offset) {
                    drawLine(ink, Offset(20f, 5f), Offset(20f, 19f), 1.8f, StrokeCap.Round)
                    drawPath(path, ink, style = Stroke(1.8f, join = StrokeJoin.Round))
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Progress(
    pos: Position, preview: Int?, tv: Boolean, focused: Boolean, modifier: Modifier,
    select: (Int) -> Unit, commit: () -> Unit,
) {
    val total = pos.book.data.total
    val value = preview ?: pos.page
    if (tv) {
        val frame = if (focused) Modifier.background(mint.copy(alpha = .1f), button).border(2.dp, mint, button) else Modifier
        Box(modifier.then(frame).semantics { contentDescription = "阅读进度" }.focusable()
            .height(40.dp).padding(horizontal = 13.dp), contentAlignment = Alignment.Center) {
            Canvas(Modifier.fillMaxWidth().height(18.dp)) {
                val y = size.height / 2
                val x = if (total <= 1) size.width else size.width * (value - 1) / (total - 1)
                drawLine(Color(0xFF61767A), Offset(0f, y), Offset(size.width, y), 5.dp.toPx(), StrokeCap.Round)
                drawLine(mint, Offset(0f, y), Offset(x, y), 5.dp.toPx(), StrokeCap.Round)
                drawCircle(mint, 9.dp.toPx(), Offset(x, y))
            }
        }
        return
    }
    Slider(value.toFloat(), { select(it.roundToInt()) }, valueRange = 1f..total.coerceAtLeast(2).toFloat(),
        enabled = total > 1, onValueChangeFinished = commit, modifier = modifier.semantics { contentDescription = "阅读进度" },
        thumb = { Box(Modifier.size(18.dp).background(mint, CircleShape)) },
        track = { SliderDefaults.Track(it, Modifier.height(4.dp), colors = SliderDefaults.colors(
            activeTrackColor = mint, inactiveTrackColor = Color(0xFF61767A)), thumbTrackGapSize = 0.dp, trackInsideCornerSize = 0.dp) })
}
