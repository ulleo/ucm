package com.ulleo.ucm.viewer.shelf

import android.graphics.BitmapFactory
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext

internal val colors @Composable get() = MaterialTheme.colorScheme
internal val corners = RoundedCornerShape(11.dp)

@Composable
internal fun Modifier.press(
    request: Boolean = false, enabled: Boolean = true,
    onFocus: () -> Unit = {}, ring: Color = colors.primary, action: () -> Unit,
): Modifier {
    val input = LocalInputModeManager.current
    val requester = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }
    LaunchedEffect(request, enabled) {
        if (request && enabled) {
            input.requestInputMode(InputMode.Keyboard)
            withFrameNanos { }
            requester.requestFocus()
        }
    }
    return focusRequester(requester).onFocusChanged {
        focused = it.isFocused
        if (focused) onFocus()
    }.border(3.dp, if (focused) ring else Color.Transparent, corners)
        .clip(corners).clickable(enabled = enabled, onClick = action)
}

internal enum class Symbol(val label: String) {
    Menu("打开分类"), Refresh("刷新"), Back("返回"), Three("三列漫画墙"), Two("双列大图"), List("列表"),
}

@Composable
internal fun Tool(icon: Symbol, request: Boolean = false, action: () -> Unit) {
    val color = colors.primary
    val layout = icon in listOf(Symbol.Three, Symbol.Two, Symbol.List)
    Box(Modifier.size(48.dp).padding(3.dp).semantics { contentDescription = icon.label }
        .press(request, action = action).background(if (layout) colors.surfaceVariant else Color.Transparent),
        contentAlignment = Alignment.Center) {
        Canvas(Modifier.size(24.dp)) {
            val u = size.width / 24f
            fun line(x: Int, y: Int, x2: Int, y2: Int) =
                drawLine(color, Offset(x*u, y*u), Offset(x2*u, y2*u), 2*u, StrokeCap.Round)
            when (icon) {
                Symbol.Menu -> for (y in 6..18 step 6) line(3, y, 21, y)
                Symbol.Refresh -> {
                    drawArc(color, -46f, 291f, false, Offset(4*u, 4*u), Size(16*u, 16*u),
                        style = Stroke(2*u, cap = StrokeCap.Round))
                    line(19, 2, 19, 8)
                    line(19, 8, 13, 8)
                }
                Symbol.Back -> {
                    line(11, 4, 3, 12)
                    line(3, 12, 11, 20)
                    line(4, 12, 21, 12)
                }
                Symbol.List -> for (y in 5..19 step 7) {
                    line(3, y, 5, y)
                    line(10, y, 21, y)
                }
                else -> {
                    val n = if (icon == Symbol.Three) 3 else 2
                    val side = 21f / n
                    for (i in 0 until n) for (j in 0 until n) {
                        drawRoundRect(color, Offset((3+i*side)*u, (3+j*side)*u),
                            Size((side-3)*u, (side-3)*u), CornerRadius(u))
                    }
                }
            }
        }
    }
}

private fun thumbnail(bytes: ByteArray): ImageBitmap? {
    val size = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, size)
    if (size.outWidth !in 1..2048 || size.outHeight !in 1..2048) return null
    return BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
}

@Composable
internal fun Cover(
    shelf: Shelf, id: String, title: String, offline: Boolean, modifier: Modifier,
    badge: String = "", overlay: String = "", revision: Int = 0,
) {
    val image by key(shelf, id) {
        produceState<ImageBitmap?>(null, offline, revision) {
            if (id.isBlank()) return@produceState
            withContext(Dispatchers.IO) {
                var decoded: ByteArray? = null
                val result = shelf.cover(id, offline) {
                    val bitmap = thumbnail(it)
                    ensureActive()
                    value = bitmap
                    decoded = it
                }
                if (result == null || result !== decoded) {
                    val bitmap = result?.let(::thumbnail)
                    ensureActive()
                    value = bitmap
                }
            }
        }
    }
    Box(modifier.aspectRatio(.69f).clip(corners).background(
        Brush.linearGradient(listOf(colors.surfaceVariant, colors.primary.copy(alpha = .19f)))),
        contentAlignment = Alignment.Center) {
        val art = image
        if (art != null) Image(art, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
        else Text(title.take(1), color = colors.primary.copy(alpha = .6f),
            fontSize = 28.sp, fontWeight = FontWeight.Bold)
        if (badge.isNotEmpty()) {
            Text(badge, Modifier.align(Alignment.TopStart).padding(6.dp)
                .background(if (badge.contains("未入库")) Color(0xEE60381A) else Color(0xDA0C1E24),
                    RoundedCornerShape(5.dp)).padding(horizontal = 6.dp, vertical = 3.dp),
                color = Color.White, fontSize = 11.sp, lineHeight = 14.sp)
        }
        if (overlay.isNotEmpty()) {
            Text(overlay, Modifier.align(Alignment.BottomCenter).fillMaxWidth()
                .background(Brush.verticalGradient(listOf(Color.Transparent, Color(0xE609151B))))
                .padding(start = 12.dp, top = 36.dp, end = 12.dp, bottom = 12.dp), color = Color.White,
                fontWeight = FontWeight.Bold, fontSize = 17.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
internal fun Hint(text: String, modifier: Modifier = Modifier) {
    Text(text, modifier, color = colors.onSurfaceVariant, fontSize = 13.sp, lineHeight = 19.sp)
}
