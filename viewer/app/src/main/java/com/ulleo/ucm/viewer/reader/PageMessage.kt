package com.ulleo.ucm.viewer.reader

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

@Composable
internal fun PageMessage(state: ReaderState, pos: Position?, tv: Boolean, display: ReaderDisplay, leave: () -> Unit) {
    val issue = state.retryIssue
    if (issue == null) {
        Column(Modifier.fillMaxSize().background(Color(0xFF444444)), horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Center) {
            if (state.loading) LoadingRing(Modifier.padding(bottom = 8.dp).size(20.dp))
            if (pos != null) Text("第 ${pos.page} 页", color = muted)
        }
        return
    }
    BoxWithConstraints(Modifier.fillMaxSize().background(Brush.linearGradient(listOf(
        Color(0xFF19272D), Color(0xFF111D23), Color(0xFF142329)))).safeDrawingPadding()
        .padding(top = if (state.tools && display.trackAbove) 102.dp else 0.dp),
        contentAlignment = Alignment.Center) {
        val tools = state.tools
        val busy = state.retrying
        val compact = maxHeight < 355.dp || tools
        Column(Modifier.widthIn(max = 480.dp).padding(horizontal = 20.dp),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(7.dp)) {
            if (!compact) BrokenImage()
            val title = when {
                issue.code == "updated" -> "漫画已更新"
                pos == null -> if (busy) "正在重新读取" else "暂时无法阅读"
                busy -> "正在加载第 ${pos.page} 页"
                else -> "第 ${pos.page} 页加载失败"
            }
            Text(title, color = Color.White, textAlign = TextAlign.Center, fontWeight = FontWeight.SemiBold,
                fontSize = if (tv) 20.sp else 18.sp, lineHeight = 24.sp)
            Text(if (busy && pos != null) "可以继续翻页" else issue.message, color = muted, textAlign = TextAlign.Center,
                fontSize = if (tv) 16.sp else 14.sp, lineHeight = 20.sp)
            if (!tools || !tv) {
                val action = if (issue.code == "updated") "重新打开" else "重试"
                Row(Modifier.padding(top = if (compact) 0.dp else 8.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    RetryButton(tv, action, busy, state::retry)
                    if (pos == null) {
                        var focused by remember { mutableStateOf(false) }
                        Box(Modifier.onFocusChanged { focused = it.isFocused }
                            .background(if (focused) mint else panel, rounded).clickable(onClick = leave)
                            .padding(14.dp), contentAlignment = Alignment.Center) {
                            Text("返回详情", color = if (focused) Color.Black else Color.White)
                        }
                    }
                }
                if (tv && pos != null) KeyTips("确认" to "重试", "方向键" to "翻页", "菜单" to "设置")
            }
        }
    }
}

@Composable
internal fun RetryButton(tv: Boolean, label: String, busy: Boolean, retry: () -> Unit) {
    val focus = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }
    LaunchedEffect(busy) { if (tv && !busy) focus.requestFocus() }
    val frame = if (tv && focused) Modifier.border(2.dp, mint, rounded) else Modifier
    val color = if (busy) mint else Color(0xFF0D302C)
    Row(frame.padding(5.dp).focusRequester(focus).onFocusChanged { focused = it.isFocused }
        .clip(RoundedCornerShape(12.dp)).background(if (busy) Color(0xFF294648) else mint)
        .clickable(enabled = !busy, onClick = retry)
        .sizeIn(minWidth = 118.dp, minHeight = 48.dp).padding(horizontal = 10.dp),
        horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
        if (busy) LoadingRing(Modifier.size(17.dp)) else Icon(Icons.Filled.Refresh, null, Modifier.size(19.dp), tint = color)
        Text(if (busy) "重试中" else label, Modifier.padding(start = 7.dp), color = color, fontWeight = FontWeight.SemiBold)
    }
}

@Composable
private fun BrokenImage() {
    val frame = remember { PathParser().parsePathString(
        "M71 13h7a5 5 0 0 1 5 5v48a5 5 0 0 1-5 5H32a5 5 0 0 1-5-5v-2 " +
        "M40 62H21a5 5 0 0 1-5-5V13a5 5 0 0 1 5-5h47a5 5 0 0 1 5 5v16M73 44v13a5 5 0 0 1-5 5H54 " +
        "M16 51l15-14 7 6 15-19 7 8M57 47l4-4 12 10M26 51l7-6").toPath() }
    val crack = remember { PathParser().parsePathString(
        "M78 28l-15 7 3 5-16 3 4 7-13 6 4 5-6 6M82 18l5-6m-1 14 8-2M68 6l1-4").toPath() }
    Canvas(Modifier.padding(bottom = 11.dp).size(92.dp, 74.dp)) {
        scale(size.width / 100f, pivot = Offset.Zero) {
            drawPath(frame, Color(0xFF96B7B8), style = Stroke(1.8f, cap = StrokeCap.Round, join = StrokeJoin.Round))
            drawCircle(Color(0xFF9DBFBE), 6f, Offset(32f, 24f))
            drawPath(crack, mint, style = Stroke(2.4f, cap = StrokeCap.Round, join = StrokeJoin.Round))
        }
    }
}
