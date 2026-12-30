package com.ulleo.ucm.viewer.shelf

import android.graphics.BitmapFactory
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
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
    tv: Boolean, request: Boolean = false, enabled: Boolean = true,
    onFocus: () -> Unit = {}, ring: Color = colors.primary, action: () -> Unit,
): Modifier {
    if (!tv) return clip(corners).clickable(enabled = enabled, role = Role.Button, onClick = action)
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
internal fun Tool(icon: Symbol, tv: Boolean, request: Boolean = false, loading: Boolean = false, action: () -> Unit) {
    val layout = icon == Symbol.Three || icon == Symbol.Two || icon == Symbol.List
    val color = if (tv || layout) colors.primary else colors.onSurface
    Box(Modifier.size(48.dp).padding(if (tv) 3.dp else 0.dp).semantics { contentDescription = icon.label }
        .press(tv, request) { if (!loading) action() },
        contentAlignment = Alignment.Center) {
        if (loading) {
            CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp)
            return@Box
        }
        if (layout) Spacer(Modifier.size(36.dp).background(colors.primaryContainer, corners))
        Canvas(Modifier.size(if (tv) 24.dp else 22.dp)) {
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
    shelf: Shelf, id: String, title: String, offline: Boolean, tv: Boolean, modifier: Modifier,
    badge: String = "", overlay: String = "", revision: Int = 0,
) {
    CoverArt(rememberCover(shelf, id, offline, revision), title, tv, modifier, badge, overlay)
}

@Composable
internal fun rememberCover(shelf: Shelf, id: String, offline: Boolean, revision: Int = 0): ImageBitmap? {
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
    return image
}

@Composable
internal fun CoverArt(
    art: ImageBitmap?, title: String, tv: Boolean, modifier: Modifier, badge: String = "", overlay: String = "",
) {
    Box(modifier.aspectRatio(.69f).clip(corners),
        contentAlignment = Alignment.Center) {
        if (art != null) Image(art, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
        else {
            Spacer(Modifier.matchParentSize().background(
                Brush.linearGradient(listOf(colors.surfaceVariant, colors.primary.copy(alpha = .19f)))))
            Text(title.take(1), if (tv) Modifier else Modifier.clearAndSetSemantics {},
                color = colors.primary.copy(alpha = .6f), fontSize = if (tv) 28.sp else 22.sp,
                fontWeight = FontWeight.Bold)
        }
        if (badge.isNotEmpty()) {
            Text(badge, Modifier.align(Alignment.TopStart).padding(6.dp)
                .background(if (badge.contains("未入库")) Color(0xEE60381A) else Color(0xDA0C1E24),
                    RoundedCornerShape(5.dp)).padding(horizontal = 6.dp, vertical = 3.dp),
                color = Color.White, fontSize = 11.sp, lineHeight = 14.sp)
        }
        if (overlay.isNotEmpty()) {
            Text(overlay, Modifier.align(Alignment.BottomCenter).fillMaxWidth()
                .background(Brush.verticalGradient(0f to Color.Transparent, .45f to Color(0xAA09151B), 1f to Color(0xEE09151B)))
                .padding(start = 10.dp, top = 32.dp, end = 10.dp, bottom = 10.dp), color = Color.White,
                fontWeight = FontWeight.SemiBold, fontSize = 15.sp, lineHeight = 21.sp,
                maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
internal fun Hint(text: String, modifier: Modifier = Modifier) {
    Text(text, modifier, color = colors.onSurfaceVariant, fontSize = 13.sp, lineHeight = 19.sp)
}

internal val LocalIconShelf = staticCompositionLocalOf<Shelf?> { null }

@Composable
internal fun TagIcon(tag: ShelfTag) {
    if (tag.icon.isBlank()) return
    val shelf = LocalIconShelf.current ?: return
    val icon by key(shelf, tag.icon) {
        produceState<ImageBitmap?>(null) {
            try {
                value = shelf.tagIcon(tag, ::thumbnail)
            } catch (_: java.io.IOException) {
                // The translated label remains usable even when an icon is missing.
            }
        }
    }
    icon?.let {
        Image(it, null, Modifier.size(18.dp))
        Spacer(Modifier.width(4.dp))
    }
}
