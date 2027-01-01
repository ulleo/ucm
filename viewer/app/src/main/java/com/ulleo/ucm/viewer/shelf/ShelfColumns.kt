package com.ulleo.ucm.viewer.shelf

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

// Fit whole covers after the shelf gutters, grid padding and inter-column spacing.
// A narrow window temporarily limits the count without overwriting the preference.
internal class ShelfColumns(val tv: Boolean, width: Dp, wide: Boolean, preferred: Int) {
    private val gap = if (tv) 15.dp else 10.dp
    private val available = width - (if (wide) 64.dp else 20.dp) - 10.dp
    private val capacity = ((available + gap) / (gap + if (tv) 86.dp else 70.dp)).toInt()
    val choices = if (tv) 3..capacity.coerceIn(3, 10) else 1..capacity.coerceIn(2, 8)
    val default = (if (wide) 6 else 3).coerceIn(choices)
    val automatic = tv && preferred == 0
    val count = if (automatic) default else preferred.coerceIn(choices)
}

@Composable
internal fun ColumnPicker(layouts: ShelfColumns, choose: (Int) -> Unit) {
    val tv = layouts.tv
    val count = layouts.count
    var expanded by remember { mutableStateOf(false) }
    val trigger = remember { FocusRequester() }
    fun close() {
        expanded = false
        if (tv) trigger.requestFocus()
    }
    Box {
        if (!tv && count <= 3) {
            Tool(when (count) {
                1 -> Symbol.List
                2 -> Symbol.Two
                else -> Symbol.Three
            }, false) { expanded = true }
        } else {
            Row(Modifier.heightIn(min = 48.dp).widthIn(min = 48.dp)
                .semantics { contentDescription = "书架排版" }.focusRequester(trigger)
                .press(tv) { expanded = true }, horizontalArrangement = Arrangement.Center,
                verticalAlignment = Alignment.CenterVertically) {
                Row(Modifier.background(if (tv) colors.surface else colors.primaryContainer, corners)
                    .heightIn(min = 36.dp).padding(horizontal = if (tv) 10.dp else 5.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Text("$count 列", color = colors.primary, fontSize = if (tv) 15.sp else 13.sp,
                        fontWeight = FontWeight.SemiBold)
                    if (tv) Icon(Icons.Filled.ArrowDropDown, null, Modifier.size(20.dp), tint = colors.primary)
                }
            }
        }
        DropdownMenu(expanded, onDismissRequest = ::close, modifier = Modifier.width(176.dp),
            shape = corners, containerColor = colors.surface) {
            Hint("每行漫画", Modifier.padding(horizontal = 20.dp, vertical = 6.dp))
            val options = if (tv) listOf(0) + layouts.choices else layouts.choices.toList()
            for (option in options) {
                val active = if (layouts.automatic) option == 0 else option == count
                val label = when (option) {
                    0 -> "自动（${layouts.default} 列）"
                    1 -> "1 列 · 列表"
                    2 -> "2 列 · 大图"
                    else -> "$option 列"
                }
                Row(Modifier.fillMaxWidth().padding(horizontal = 8.dp).semantics { selected = active }
                    .press(tv, request = expanded && active) {
                        close()
                        choose(option)
                    }.heightIn(min = 48.dp).padding(horizontal = 12.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Text(label, Modifier.weight(1f), color = if (active) colors.primary else colors.onSurface,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal, fontSize = 15.sp)
                    if (active) Icon(Icons.Filled.Check, null, Modifier.size(19.dp), tint = colors.primary)
                }
            }
        }
    }
}
