package com.ulleo.ucm.viewer.shelf

import android.content.SharedPreferences
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.core.content.edit
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.protocol

// The ordered list belongs to the device and survives catalog replacement.
// Only the original name and namespace determine membership.
internal class TagFavorites(
    stored: String?, pins: String? = null, private val savePins: (String) -> Unit = {},
    private val save: (String) -> Unit,
) {
    var tags by mutableStateOf(stored?.let {
        runCatching { protocol.decodeFromString<List<ShelfTag>>(it) }.getOrNull()
    }.orEmpty().distinctBy(ShelfTag::key))
        private set
    private var pinned by mutableStateOf(pins?.let {
        runCatching { protocol.decodeFromString<Set<ShelfTagKey>>(it) }.getOrNull()
    }.orEmpty().intersect(tags.map { it.key }.toSet()))
    val shortcuts get() = tags.filter { it.key in pinned }

    fun isPinned(tag: ShelfTag) = tag.key in pinned

    private fun storePins(keys: Set<ShelfTagKey>) {
        pinned = keys
        savePins(protocol.encodeToString(keys))
    }

    fun togglePin(tag: ShelfTag) {
        if (tag in this) storePins(if (isPinned(tag)) pinned - tag.key else pinned + tag.key)
    }

    var adding by mutableStateOf<ShelfTag?>(null)
    var removing by mutableStateOf<ShelfTag?>(null)
        private set

    operator fun contains(tag: ShelfTag) = tags.any { it.key == tag.key }

    private fun update(next: List<ShelfTag>) {
        tags = next
        save(protocol.encodeToString(next))
    }

    fun toggle(tag: ShelfTag) {
        if (tag in this) requestRemoval(tag) else adding = tag
    }

    // Only consume legacy stars for which UCM identified a real tag. Keep
    // unknown IDs for an older server or a later, unambiguous match.
    fun importGroups(groups: List<Group>, legacy: Set<String>): Set<String> {
        if (legacy.isEmpty()) return legacy
        val found = groups.filter { it.groupId in legacy && it.kind == "folder" && it.tag != null }
        if (found.isEmpty()) return legacy
        val next = (tags + found.mapNotNull { it.tag }).distinctBy(ShelfTag::key)
        if (tags != next) update(next)
        storePins(pinned + found.mapNotNull { it.tag?.key })
        return legacy - found.map { it.groupId }.toSet()
    }

    fun add(tag: ShelfTag) {
        if (tag !in this) update(tags + tag)
    }

    fun requestRemoval(tag: ShelfTag) {
        if (tag in this) removing = tag
    }

    fun refresh(incoming: List<ShelfTag>) {
        if (tags.isEmpty() || incoming.isEmpty()) return
        val latest = incoming.associateBy(ShelfTag::key)
        val refreshed = tags.map { latest[it.key] ?: it }
        if (refreshed != tags) update(refreshed)
    }

    fun confirm(remove: Boolean) {
        val tag = removing ?: return
        removing = null
        if (remove) {
            if (isPinned(tag)) storePins(pinned - tag.key)
            update(tags.filterNot { it.key == tag.key })
        }
    }

    fun move(tag: ShelfTag, step: Int) {
        val from = tags.indexOfFirst { it.key == tag.key }
        val to = from + step
        if (from < 0 || to !in tags.indices || from == to) return
        update(tags.toMutableList().apply { add(to, removeAt(from)) })
    }
}

@Composable
internal fun rememberTagFavorites(remote: ViewerRemote, device: SharedPreferences): TagFavorites {
    val key = remember(remote) { "tag-favorites-" + remote.shelfId() }
    return remember(key, device) {
        val pins = "pins-" + remote.shelfId()
        TagFavorites(device.getString(key, null), device.getString(pins, null),
            savePins = { device.edit { putString(pins, it) } },
            save = { device.edit { putString(key, it) } })
    }
}

@Composable
internal fun FavoriteDialogs(favorites: TagFavorites, tv: Boolean) {
    favorites.adding?.let { tag ->
        val cancel = { favorites.adding = null }
        AlertDialog(onDismissRequest = cancel, title = { Text("添加到收藏标签？") },
            text = {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    TagIcon(tag)
                    Text("${tag.kind} · ${tag.qualifiedLabel}")
                }
            },
            dismissButton = { TextButton(onClick = cancel, modifier = Modifier.tvFocusFrame(tv)) { Text("取消") } },
            confirmButton = {
                TextButton(onClick = { favorites.add(tag); cancel() }, modifier = Modifier.tvFocusFrame(tv)) { Text("添加收藏") }
            })
    }
    favorites.removing?.let { tag ->
        ConfirmRemoval("${tag.kind} · ${tag.qualifiedLabel}", tv, { favorites.confirm(false) }, tag) { favorites.confirm(true) }
    }
}

@Composable
internal fun TagDrawer(
    favorites: TagFavorites, selected: ShelfTag?, tv: Boolean,
    managing: Boolean, manage: (Boolean) -> Unit, close: () -> Unit, choose: (ShelfTag) -> Unit,
) {
    val tags = favorites.tags
    val labels = remember(tags) { TagLabels(tags) }
    val current = remember(tags, selected) { tags.indexOfFirst { it.key == selected?.key } }
    val list = rememberLazyListState(initialFirstVisibleItemIndex = current.coerceAtLeast(0))
    val windowFocused = LocalWindowInfo.current.isWindowFocused
    val focusHeader = managing || tags.isEmpty()
    var restore by remember(managing, tags.size) { mutableStateOf(tv) }
    var moved by remember(managing) { mutableStateOf<ShelfTag?>(null) }
    Column(Modifier.fillMaxSize().padding(horizontal = 14.dp, vertical = if (tv) 14.dp else 8.dp)
        .onPreviewKeyEvent {
            if (it.type == KeyEventType.KeyDown && (it.key == Key.Menu || !managing && it.key == Key.DirectionLeft)) {
                close()
                true
            } else false
        }) {
        Row(Modifier.fillMaxWidth().heightIn(min = 56.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(if (managing) "管理收藏标签" else "收藏标签", Modifier.weight(1f).padding(start = 8.dp),
                style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
            Text(if (managing) "完成" else "管理", Modifier.press(tv, windowFocused && restore && focusHeader,
                onFocus = { if (focusHeader) restore = false }) { manage(!managing) }.padding(14.dp),
                color = colors.primary, fontWeight = FontWeight.Bold)
        }
        HorizontalDivider(color = colors.outlineVariant)
        LazyColumn(Modifier.weight(1f), state = list, contentPadding = PaddingValues(vertical = 8.dp)) {
            if (tags.isEmpty()) item {
                Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("还没有收藏标签", fontWeight = FontWeight.Medium)
                    Hint("在作品详情中选一个标签，再用搜索框右侧的 ＋ 添加收藏。")
                }
            }
            itemsIndexed(tags, key = { _, tag -> tag.key }) { index, tag ->
                val active = current == index
                val name = labels[tag]
                val label = if (managing) Modifier else Modifier
                    .press(tv, windowFocused && restore && index == current.coerceAtLeast(0),
                        onFocus = { restore = false }) { choose(tag) }
                    .semantics { this.selected = active }
                Row(Modifier.fillMaxWidth().then(label)
                    .background(if (!active || managing) Color.Transparent else if (tv) colors.surfaceVariant
                        else colors.primaryContainer, corners).padding(horizontal = 8.dp, vertical = 6.dp)
                    .heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Hint(tag.kind)
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            TagIcon(tag)
                            Text(name, color = if (active) colors.primary else colors.onSurface,
                                fontWeight = if (active) FontWeight.Bold else FontWeight.Medium)
                        }
                    }
                }
                if (managing) {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 6.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        val pinned = favorites.isPinned(tag)
                        val action = if (pinned) "取消固定" else "固定到左侧"
                        Box(Modifier.weight(1f).press(tv) { favorites.togglePin(tag) }
                            .semantics { contentDescription = action + name; this.selected = pinned }
                            .heightIn(min = 48.dp), contentAlignment = Alignment.Center) {
                            Text(action, color = colors.primary, style = MaterialTheme.typography.labelLarge)
                        }
                        for (step in listOf(-1, 1)) {
                            val to = index + step
                            val enabled = to in tags.indices
                            val up = step < 0
                            val restoreMove = moved == tag && (if (up) index == tags.lastIndex else index == 0)
                            Box(Modifier.size(48.dp).press(tv, restoreMove, enabled, onFocus = { moved = null }) {
                                favorites.move(tag, step)
                                if (tv && (to == 0 || to == tags.lastIndex)) moved = tag
                                if (list.layoutInfo.visibleItemsInfo.none { it.index == to }) list.requestScrollToItem(to)
                            }, contentAlignment = Alignment.Center) {
                                Icon(if (up) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown,
                                    (if (up) "上移" else "下移") + name,
                                    tint = if (enabled) colors.primary else colors.onSurface.copy(alpha = .38f))
                            }
                        }
                        Box(Modifier.size(48.dp).press(tv) { favorites.requestRemoval(tag) },
                            contentAlignment = Alignment.Center) {
                            Icon(Icons.Filled.Delete, "移除" + name, tint = colors.error)
                        }
                    }
                    HorizontalDivider(color = colors.outlineVariant)
                }
            }
        }
    }
}
