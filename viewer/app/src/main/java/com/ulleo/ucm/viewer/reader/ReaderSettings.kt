package com.ulleo.ucm.viewer.reader

import android.content.SharedPreferences
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.edit
import com.ulleo.ucm.viewer.prefetchOptions

internal enum class ReaderBackground(val label: String) {
    App("默认"), Night("夜间"), Black("纯黑");

    fun color(night: Boolean) = when {
        this == Black -> Color.Black
        this == Night || night -> Color(0xFF18282D)
        else -> Color(0xFF05080A)
    }
}

// The phone and TV can have different display preferences even on the same device.
internal data class ReaderDisplay(
    val background: ReaderBackground,
    val pageVisible: Boolean,
    val clockVisible: Boolean,
    val pageAbove: Boolean,
    val trackAbove: Boolean,
) {
    fun save(prefs: SharedPreferences) = prefs.edit {
        putString("background", background.name)
        putBoolean("pageVisible", pageVisible)
        putBoolean("clockVisible", clockVisible)
        putBoolean("pageAbove", pageAbove)
        putBoolean("trackAbove", trackAbove)
    }

    companion object {
        fun load(prefs: SharedPreferences, tv: Boolean): ReaderDisplay {
            val background = ReaderBackground.entries.find {
                it.name == prefs.getString("background", null) && (!tv || it != ReaderBackground.App)
            } ?: if (tv) ReaderBackground.Black else ReaderBackground.App
            return ReaderDisplay(background, prefs.getBoolean("pageVisible", true),
                prefs.getBoolean("clockVisible", true), prefs.getBoolean("pageAbove", false),
                prefs.getBoolean("trackAbove", false))
        }
    }
}

internal val glass = Color(0xD10D1B20)
internal val edge = Color(0x26FFFFFF)
private val cell = RoundedCornerShape(10.dp)
private val ink = Color(0xFF0E3430)

@Composable
private fun Modifier.settingFocus(tv: Boolean): Modifier {
    if (!tv) return this
    var focused by remember { mutableStateOf(false) }
    return onFocusChanged { focused = it.isFocused }.then(if (focused) Modifier.border(2.dp, Color.White, cell) else Modifier)
}

@Composable
private fun <T> Choices(
    tv: Boolean, values: List<T>, selected: T, modifier: Modifier = Modifier,
    firstFocus: FocusRequester? = null, label: (T) -> String, allowReselect: Boolean = false, choose: (T) -> Unit,
) {
    Row(modifier.selectableGroup().background(Color(0x61030E12), RoundedCornerShape(12.dp)).padding(3.dp),
        horizontalArrangement = Arrangement.spacedBy(2.dp)) {
        for (value in values) {
            val active = selected == value
            Row(Modifier.weight(1f).then(if (active && firstFocus != null) Modifier.focusRequester(firstFocus) else Modifier)
                .settingFocus(tv).clip(cell).background(if (active) mint else Color.Transparent)
                .selectable(active, role = Role.RadioButton) { if (!active || allowReselect) choose(value) }
                .heightIn(min = if (tv) 42.dp else 48.dp).padding(horizontal = 1.dp),
                horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
                if (value is ReaderBackground) {
                    Canvas(Modifier.size(12.dp)) {
                        drawCircle(Color(0xFF91A3A7))
                        drawCircle(value.color(true), radius = size.minDimension / 2 - 1.dp.toPx())
                        if (value == ReaderBackground.App) drawArc(Color.White, 120f, 180f, true)
                    }
                    Spacer(Modifier.width(3.dp))
                }
                Text(label(value), fontSize = if (tv) 15.sp else 13.sp, color = if (active) ink else Color.White,
                    fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium)
            }
        }
    }
}

@Composable
private fun RowScope.PreferenceLabel(title: String, tv: Boolean, note: String?) {
    Column(Modifier.weight(1f)) {
        Text(title, fontSize = if (tv) 15.sp else 13.sp)
        if (note != null) Text(note, color = muted, fontSize = 11.sp)
    }
}

@Composable
private fun PreferenceSwitch(
    tv: Boolean, title: String, checked: Boolean, modifier: Modifier = Modifier, toggle: () -> Unit, note: String? = null,
) {
    Row(modifier.settingFocus(tv).clip(cell).semantics { contentDescription = title }
        .toggleable(checked, role = Role.Switch) { toggle() }
        .heightIn(min = 48.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        PreferenceLabel(title, tv, note)
        Box(Modifier.size(42.dp, 24.dp).background(if (checked) mint else Color(0xFF627478), CircleShape).padding(3.dp),
            contentAlignment = if (checked) Alignment.CenterEnd else Alignment.CenterStart) {
            Box(Modifier.size(18.dp).background(if (checked) ink else Color.White, CircleShape))
        }
    }
}

@Composable
private fun PairRow(title: String, tv: Boolean, note: String? = null, controls: @Composable () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp)) {
        PreferenceLabel(title, tv, note)
        controls()
    }
}

@Composable
internal fun ReaderSettings(
    state: ReaderState, tv: Boolean, display: ReaderDisplay, prefetchAhead: Int,
    selectPrefetch: (Int) -> Unit, update: (ReaderDisplay) -> Unit, close: () -> Unit,
) {
    val focus = remember { FocusRequester() }
    val font = if (tv) 15.sp else 13.sp
    val colorOptions: @Composable () -> Unit = {
        PairRow("背景颜色", tv, if (display.background == ReaderBackground.App) "跟随应用" else null) {
            Choices(tv, ReaderBackground.entries.filter { !tv || it != ReaderBackground.App }, display.background,
                Modifier.width(if (tv) 156.dp else 178.dp), label = { it.label }) { update(display.copy(background = it)) }
        }
    }
    val reading: @Composable () -> Unit = {
        Text("阅读模式", color = muted, fontSize = font, modifier = Modifier.padding(bottom = 4.dp))
        Choices(tv, ReadingMode.entries, state.mode, Modifier.fillMaxWidth(), focus,
            { it.label }, allowReselect = true, choose = { state.layout(it) })
        if (!state.strip) {
            PairRow("普通页显示", tv) {
                Choices(tv, listOf(false, true), state.wide, Modifier.width(146.dp),
                    label = { if (it) "适宽" else "整页" }) { state.layout() }
            }
        }
        Row(Modifier.fillMaxWidth().padding(vertical = 5.dp), verticalAlignment = Alignment.CenterVertically) {
            Text("预加载数量", color = muted, fontSize = font)
            val note = when (prefetchAhead) {
                0 -> "只加载可见内容"
                3 -> "默认 · 后续 3 页，之前 1 页"
                else -> "后续 $prefetchAhead 页，之前 1 页"
            }
            Spacer(Modifier.weight(1f))
            Text(note, color = muted, fontSize = 12.sp)
        }
        Choices(tv, prefetchOptions, prefetchAhead, Modifier.fillMaxWidth(),
            label = { if (it == 0) "关闭" else "$it + 1" }, choose = selectPrefetch)
        if (tv) colorOptions() else {
            PairRow("刷新率", false) {
                Choices(false, listOf(true, false), state.dynamicRefresh, Modifier.width(164.dp),
                    label = { if (it) "动态高刷" else "跟随系统" }, choose = state::selectRefresh)
            }
            PreferenceSwitch(false, "音量键翻页", state.volume, Modifier.fillMaxWidth(), state::toggleVolume)
            if (state.volume) {
                PreferenceSwitch(false, "长按音量键平滑滚动", state.smoothVolume, Modifier.fillMaxWidth().padding(start = 12.dp),
                    state::toggleSmoothVolume, note = "仅在上下连读时生效")
            }
        }
    }
    val appearance: @Composable () -> Unit = {
        if (!tv) colorOptions()
        HorizontalDivider(color = edge)
        val page = { update(display.copy(pageVisible = !display.pageVisible)) }
        val clock = { update(display.copy(clockVisible = !display.clockVisible)) }
        if (tv) {
            PreferenceSwitch(true, "页码常显", display.pageVisible, Modifier.fillMaxWidth(), page)
            HorizontalDivider(color = edge)
            PreferenceSwitch(true, "时间常显", display.clockVisible, Modifier.fillMaxWidth(), clock)
        } else Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            PreferenceSwitch(false, "页码常显", display.pageVisible, Modifier.weight(1f), page)
            PreferenceSwitch(false, "时间常显", display.clockVisible, Modifier.weight(1f), clock)
        }
        HorizontalDivider(color = edge)
        PairRow(if (tv) "页码位置" else "常显页码位置", tv) {
            Choices(tv, listOf(true, false), display.pageAbove, Modifier.width(146.dp),
                label = { if (it) "上方" else "下方" }) { update(display.copy(pageAbove = it)) }
        }
        PairRow("进度条位置", tv) {
            Choices(tv, listOf(true, false), display.trackAbove, Modifier.width(146.dp),
                label = { if (it) "上方" else "下方" }) { update(display.copy(trackAbove = it)) }
        }
    }
    BoxWithConstraints(Modifier.fillMaxSize().background(Color(0x10000000)).safeDrawingPadding()
        .padding(horizontal = 13.dp, vertical = 10.dp), contentAlignment = Alignment.BottomCenter) {
        Box(Modifier.matchParentSize().focusProperties { canFocus = false }
            .clickable(interactionSource = null, indication = null, onClickLabel = "收起阅读设置", onClick = close))
        LaunchedEffect(Unit) { if (tv) focus.requestFocus() }
        val columns = maxWidth >= 548.dp
        val shape = RoundedCornerShape(20.dp)
        CompositionLocalProvider(LocalContentColor provides Color.White) {
            Column(Modifier.widthIn(max = if (columns) if (tv) 680.dp else 580.dp else 420.dp)
                .fillMaxWidth().clip(shape).background(glass).border(1.dp, edge, shape)
                .verticalScroll(rememberScrollState()).padding(13.dp, 6.dp, 13.dp, 12.dp)) {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text("阅读设置", Modifier.weight(1f), fontWeight = FontWeight.SemiBold, fontSize = 16.sp)
                    IconButton(onClick = close, modifier = Modifier.settingFocus(tv)) {
                        Icon(Icons.Filled.Close, contentDescription = "关闭设置")
                    }
                }
                if (columns) Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min),
                    horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                    Column(Modifier.weight(1f)) { reading() }
                    VerticalDivider(color = edge)
                    Column(Modifier.weight(1f)) { appearance() }
                } else {
                    reading()
                    HorizontalDivider(Modifier.padding(vertical = 4.dp), color = edge)
                    appearance()
                }
                if (tv) {
                    HorizontalDivider(Modifier.padding(vertical = 8.dp), color = edge)
                    KeyTips("方向键" to "选择", "确认" to "更改", "返回" to "关闭")
                }
            }
        }
    }
}
