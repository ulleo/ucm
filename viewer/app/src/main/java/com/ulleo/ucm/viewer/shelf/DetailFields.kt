package com.ulleo.ucm.viewer.shelf

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusable
import androidx.compose.foundation.gestures.scrollBy
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.launch

@Composable
internal fun SummaryFields(
    info: WorkInfo, page: DetailPage, wide: Boolean, tv: Boolean, target: DetailTarget?,
    focused: () -> Unit, onTag: (ShelfTag) -> Unit,
) {
    val compact = info.fold && !page.expanded
    for (pair in info.primary.chunked(if (wide) 2 else 1)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            for (field in pair) {
                Box(Modifier.weight(1f)) {
                    FieldRow(field, compact, tv, target, focused, onTag, primary = true)
                }
            }
        }
    }
    if (info.fold) {
        Box(Modifier.press(tv) { page.expanded = !page.expanded }
            .heightIn(min = 36.dp).padding(horizontal = if (tv) 6.dp else 0.dp), contentAlignment = Alignment.Center) {
            if (tv) {
                Text(if (compact) "展开全部" else "收起", color = colors.primary, fontSize = 14.sp)
            } else Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(if (compact) "展开全部" else "收起", color = colors.primary, fontSize = 13.sp,
                    lineHeight = 18.sp, fontWeight = FontWeight.Medium)
                Icon(if (compact) Icons.Filled.KeyboardArrowDown else Icons.Filled.KeyboardArrowUp,
                    contentDescription = null, modifier = Modifier.size(18.dp), tint = colors.primary)
            }
        }
    }
}

@Composable
internal fun FieldRow(
    field: DetailField, compact: Boolean, tv: Boolean, target: DetailTarget?,
    focused: () -> Unit, onTag: (ShelfTag) -> Unit, primary: Boolean = false,
) {
    val link = primary && !tv
    val height = if (tv) 36.dp else if (link) 28.dp else 34.dp
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        val labelWidth = if (primary && field.label.length <= 5) 46.dp else 65.dp
        Box(Modifier.width(labelWidth).heightIn(min = height), contentAlignment = Alignment.CenterStart) {
            Text(field.label, color = colors.onSurfaceVariant, fontSize = 13.sp, lineHeight = 18.sp)
        }
        FlowRow(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(if (link) 12.dp else 6.dp),
            verticalArrangement = Arrangement.spacedBy(if (tv) 4.dp else 0.dp),
            itemVerticalAlignment = Alignment.CenterVertically) {
            for (tag in if (compact) field.tags.take(2) else field.tags) {
                val label = buildAnnotatedString {
                    if (field.includeKind && tag.kind.isNotBlank()) {
                        withStyle(if (tv) SpanStyle() else SpanStyle(fontSize = 12.sp, fontWeight = FontWeight.Normal)) {
                            append(tag.kind)
                            append(" · ")
                        }
                    }
                    append(field.labels[tag])
                }
                val content = when {
                    tv -> Modifier.background(colors.surfaceVariant, corners).padding(horizontal = 10.dp, vertical = 7.dp)
                    link -> Modifier.padding(vertical = 3.dp)
                    else -> Modifier.background(colors.primaryContainer,
                        RoundedCornerShape(7.dp)).padding(horizontal = 8.dp, vertical = 4.dp)
                }
                Box(Modifier.press(tv, target == DetailTarget.Tag(tag.key), onFocus = focused) { onTag(tag) }
                    .heightIn(min = height), contentAlignment = Alignment.CenterStart) {
                    Row(content, verticalAlignment = Alignment.CenterVertically) {
                        TagIcon(tag)
                        Text(label, color = colors.primary, fontSize = if (primary || tv) 14.sp else 13.sp,
                            fontWeight = FontWeight.Medium, lineHeight = if (primary || tv) 20.sp else 18.sp,
                            maxLines = if (compact) 2 else Int.MAX_VALUE, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
            if (field.text.isNotEmpty()) {
                val modifier = if (tv && !compact) Modifier.scrollableText() else Modifier
                Box(Modifier.heightIn(min = height), contentAlignment = Alignment.CenterStart) {
                    Text(field.text, modifier.padding(horizontal = if (tv) 4.dp else 0.dp, vertical = if (link) 4.dp else 7.dp),
                        fontSize = 14.sp, lineHeight = 20.sp,
                        maxLines = if (compact) 2 else Int.MAX_VALUE, overflow = TextOverflow.Ellipsis)
                }
            }
        }
    }
}

// A note can be taller than the TV. Let the D-pad read it without giving a
// plain text row an action, and hand focus back to the grid at either edge.
@Composable
private fun Modifier.scrollableText(): Modifier {
    val scroll = rememberScrollState()
    val scope = rememberCoroutineScope()
    var focused by remember { mutableStateOf(false) }
    return onFocusChanged { focused = it.isFocused }
        .border(2.dp, if (focused) colors.primary else Color.Transparent, corners)
        .onPreviewKeyEvent {
            if (it.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
            val direction = when {
                it.key == Key.DirectionDown && scroll.canScrollForward -> 1
                it.key == Key.DirectionUp && scroll.canScrollBackward -> -1
                else -> return@onPreviewKeyEvent false
            }
            scope.launch { scroll.scrollBy(direction * scroll.viewportSize * .8f) }
            true
        }.focusable().heightIn(max = 160.dp).verticalScroll(scroll)
}
