package com.ulleo.ucm.viewer.sync

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import java.time.Instant
import java.time.ZoneId
import java.util.Locale

private data class Category(val key: String, val title: String, val hint: String)
private val thumbnailSlots = Semaphore(3)

private val categories = listOf(
    Category("new", "待同步", "传输原件，加入待整理"),
    Category("register", "仅建档", "电脑有原件，只导入资料"),
    Category("restore", "可补回原件", "只补回原件，保留整理资料"),
    Category("packed", "已有 CBZ", "含待重打的作品，不再传输"),
    Category("existing", "电脑已有", "保留原目录和资料"),
    Category("skip", "异常与跳过", "请核对下列原因后重新检查"),
)

internal fun byteLabel(bytes: Long): String = when {
    bytes < 0 -> "大小未知"
    bytes < 1024 -> "$bytes B"
    bytes < 1024L * 1024 -> String.format(Locale.ROOT, "%.1f KB", bytes / 1024.0)
    bytes < 1024L * 1024 * 1024 -> String.format(Locale.ROOT, "%.1f MB", bytes / (1024.0 * 1024))
    else -> String.format(Locale.ROOT, "%.2f GB", bytes / (1024.0 * 1024 * 1024))
}

internal fun originals(books: List<EhBook>): String {
    val transfers = books.filter { it.transfer }
    val unknown = transfers.count { it.bytes < 0 }
    if (unknown > 0 && unknown == transfers.size) return "原件 $unknown 本大小未知"
    return "原件 " + byteLabel(transfers.sumOf { it.bytes.coerceAtLeast(0) }) +
        if (unknown == 0) "" else " · $unknown 本大小未知"
}

internal fun EhBook.label() = title.ifBlank { titleJpn.ifBlank { "ehv:$gid" } }

internal fun previewOrder(times: List<Long?>) = times.indices.sortedByDescending { times[it] }

internal fun downloadDate(millis: Long, zone: ZoneId = ZoneId.systemDefault()) =
    Instant.ofEpochMilli(millis).atZone(zone).toLocalDate().toString()

internal fun List<EhBook>.matching(text: String): List<EhBook> {
    val query = text.trim()
    if (query.isEmpty()) return this
    return filter { it.label().contains(query, true) || it.titleJpn.contains(query, true) ||
        "ehv:${it.gid}".contains(query, true) || it.reason.contains(query, true) }
}

internal fun List<EhBook>.selectableIds() = filter { it.selectable }.mapTo(mutableSetOf()) { it.gid }

internal val SyncState.canRequestSync
    get() = phase == SyncPhase.Preview && available && database.isNotBlank() && databaseBytes > 0

internal val SyncState.requestLabel get() = if (selected.isEmpty()) "仅更新导出库" else "请求同步"
internal const val exportDisclosure =
    "包含未勾选作品的记录。电脑同意后会切换当前工作库的导出库，保留上一份供回退。"

@Composable
internal fun ExportDescription(state: SyncState, disclose: Boolean) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Text("整份导出库", style = type.labelLarge, color = colors.primary)
        Text(state.database, Modifier.weight(1f), style = type.bodySmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(byteLabel(state.databaseBytes), style = type.labelMedium)
    }
    if (disclose) Text(exportDisclosure, style = type.bodySmall, color = colors.onSurfaceVariant)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun Preview(sync: EhSync, state: SyncState) {
    // Statistics update sizes and categories in place. Reuse the display order
    // across those updates and leave the batch and inventory order untouched.
    val times = remember(state.books) { state.books.map { it.downloadTimeMillis } }
    val order = remember(times) { previewOrder(times) }
    val groups = remember(state.books) { order.groupBy({ state.books[it].kind }, state.books::get) }
    var key by rememberSaveable { mutableStateOf(categories.firstOrNull { groups.containsKey(it.key) }?.key ?: "new") }
    val category = categories.first { it.key == key }
    val books = groups[key].orEmpty()
    var search by rememberSaveable(key) { mutableStateOf("") }
    val visible = remember(books, search) { books.matching(search) }
    val visibleIds = remember(visible) { visible.selectableIds() }
    val chosen = remember(state.selected, state.books) { state.books.filter { it.gid in state.selected } }
    val list = rememberLazyListState()
    val keyboard = WindowInsets.isImeVisible
    var lastFilter by rememberSaveable { mutableStateOf(key to search) }
    LaunchedEffect(key, search) {
        if (lastFilter != (key to search)) {
            lastFilter = key to search
            list.scrollToItem(if (search.isBlank() && !keyboard) 0 else 1)
        }
    }

    PreviewLayout(state, chosen, requestSync(sync, state.selected), keyboard, Modifier.fillMaxSize().pointerInput(sync) {
        // Observe taps and scroll gestures without consuming list or checkbox input.
        awaitEachGesture {
            awaitFirstDown(requireUnconsumed = false)
            sync.previewActivity()
        }
    }) { shortEditor ->
        LazyColumn(Modifier.weight(1f).background(colors.surface), state = list) {
            item {
                Column(Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(7.dp)) {
                    for (row in categories.chunked(3)) {
                        Row(horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                            for (group in row) {
                                val current = group == category
                                val count = groups[group.key]?.size ?: 0
                                Surface(Modifier.weight(1f).semantics { selected = current },
                                    shape = RoundedCornerShape(10.dp),
                                    color = if (current) colors.primary else colors.surfaceContainer,
                                    contentColor = if (current) colors.onPrimary else colors.onSurfaceVariant) {
                                    Box(Modifier.clickable(role = Role.Tab) { key = group.key }
                                        .heightIn(min = 44.dp).padding(horizontal = 3.dp), contentAlignment = Alignment.Center) {
                                        Text("${group.title} $count", style = type.bodySmall)
                                    }
                                }
                            }
                        }
                    }
                    Notice("离开预览或闲置两分钟后，电脑可接收其他手机的请求。本机勾选会保留。")
                }
                Row(Modifier.fillMaxWidth().background(colors.background).padding(horizontal = 16.dp, vertical = 9.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Text(category.hint, Modifier.weight(1f), style = type.bodySmall, color = colors.onSurfaceVariant)
                    if (books.any { it.selectable }) Text("已选 ${books.count { it.gid in state.selected }} 本",
                        style = type.bodySmall, color = colors.primary)
                }
            }
            stickyHeader {
                Row(Modifier.fillMaxWidth().background(colors.surface).padding(horizontal = 14.dp, vertical = if (shortEditor) 0.dp else 6.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Search(search, Modifier.weight(1f).onFocusChanged {
                        // Pin the field before a landscape keyboard can push it out of the viewport.
                        if (it.isFocused && list.firstVisibleItemIndex == 0) list.requestScrollToItem(1)
                    }) {
                        sync.previewActivity()
                        search = it
                    }
                    if (visibleIds.isNotEmpty()) {
                        val all = state.selected.containsAll(visibleIds)
                        TextButton({ sync.select(visibleIds, !all) }) { Text(if (all) "取消全选" else "全选") }
                    }
                }
                HorizontalDivider()
            }
            if (visible.isEmpty()) item {
                Box(Modifier.fillMaxWidth().padding(30.dp), contentAlignment = Alignment.Center) {
                    Text("没有符合条件的漫画", style = type.bodyMedium, color = colors.onSurfaceVariant)
                }
            }
            items(visible, key = { it.gid }) { book ->
                val picked = book.gid in state.selected
                val mark = if (book.selectable) Modifier.toggleable(picked, role = Role.Checkbox) {
                    sync.select(setOf(book.gid), it)
                } else Modifier
                Row(Modifier.fillMaxWidth().then(mark).padding(14.dp, 10.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(11.dp)) {
                    if (book.selectable) Checkbox(picked, onCheckedChange = null)
                    BookLabel(sync, book, book.reason, book.kind == "skip", showDownloadDate = true)
                    if (book.transfer) Text(if (book.fingerprint.isEmpty()) "待统计" else byteLabel(book.bytes),
                        style = type.labelMedium, color = colors.onSurfaceVariant)
                }
                HorizontalDivider(color = colors.surfaceVariant)
            }
        }
    }
}

// Keep the editor and lazy list in the same composition when the keyboard
// changes the available height. The DB disclosure stays with its action.
@Composable
private fun PreviewLayout(
    state: SyncState, chosen: List<EhBook>, request: () -> Unit, keyboard: Boolean, modifier: Modifier,
    books: @Composable ColumnScope.(Boolean) -> Unit,
) {
    BoxWithConstraints(modifier) {
        val short = maxHeight < 340.dp
        val split = maxWidth >= 480.dp && short
        val editing = keyboard && maxHeight < 180.dp
        // Reserve room for the search field and a tappable book in one column.
        val actionLimit = (maxHeight - 120.dp).coerceAtLeast(72.dp)
        Row(Modifier.fillMaxSize()) {
            Column(Modifier.weight(1f)) {
                books(editing)
                if (!editing && !split) {
                    HorizontalDivider()
                    Column(Modifier.heightIn(max = actionLimit).verticalScroll(rememberScrollState())) {
                        PreviewActions(state, chosen, request, compact = short)
                    }
                }
            }
            if (!editing && split) {
                VerticalDivider()
                Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                    PreviewActions(state, chosen, request, compact = true)
                }
            }
        }
    }
}

@Composable
private fun PreviewActions(state: SyncState, chosen: List<EhBook>, request: () -> Unit, compact: Boolean) {
    val inset = if (compact) 10.dp else 16.dp
    val padding = if (compact) 4.dp else 8.dp
    Column {
        Column(Modifier.fillMaxWidth().background(colors.surfaceContainer).padding(horizontal = inset, vertical = padding),
            verticalArrangement = Arrangement.spacedBy(3.dp)) {
            ExportDescription(state, disclose = true)
            if (chosen.any { it.transfer }) Text("电脑核对清单时会按需获取已选漫画的缩略图。",
                style = type.bodySmall, color = colors.onSurfaceVariant)
        }
        if (state.message.isNotEmpty()) {
            Box(Modifier.padding(horizontal = inset).heightIn(max = if (compact) 46.dp else 84.dp)) {
                SyncActionMessage(state.message)
            }
        } else if (state.checked < state.books.size) {
            LinearProgressIndicator({ state.checked.toFloat() / state.books.size }, Modifier.fillMaxWidth())
            Text("正在统计文件 ${state.checked} / ${state.books.size} 本，可直接选书",
                Modifier.padding(start = inset, top = 6.dp), style = type.bodySmall, color = colors.onSurfaceVariant)
        }
        Row(Modifier.fillMaxWidth().background(colors.surface).padding(inset, if (compact) 4.dp else 10.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Column(Modifier.weight(1f)) {
                Text("已选 ${chosen.size} 本", color = colors.primary, style = type.titleMedium)
                if (chosen.isNotEmpty()) Text(remember(chosen) { originals(chosen) }, style = type.bodySmall, color = colors.onSurfaceVariant)
                else Text("不传漫画原件", style = type.bodySmall, color = colors.onSurfaceVariant)
            }
            Button(onClick = request, enabled = state.canRequestSync) { Text(state.requestLabel) }
        }
    }
}

@Composable
private fun Search(query: String, modifier: Modifier, change: (String) -> Unit) {
    val focus = LocalFocusManager.current
    val label = "搜索标题或 GID"
    BasicTextField(query, change, modifier.background(colors.surfaceVariant, RoundedCornerShape(25.dp))
        .heightIn(min = 44.dp).semantics { contentDescription = label }, singleLine = true,
        textStyle = type.bodyMedium.copy(color = colors.onSurface), cursorBrush = SolidColor(colors.primary),
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
        keyboardActions = KeyboardActions(onSearch = { focus.clearFocus() }),
    ) { inner ->
        Row(Modifier.padding(start = 14.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.Filled.Search, null, Modifier.size(18.dp), tint = colors.onSurfaceVariant)
            Box(Modifier.weight(1f).padding(horizontal = 8.dp)) {
                if (query.isEmpty()) Text(label, color = colors.onSurfaceVariant, style = type.bodyMedium)
                inner()
            }
            if (query.isNotEmpty()) IconButton({ change("") }) { Icon(Icons.Filled.Clear, "清空搜索") }
        }
    }
}

@Composable
internal fun RowScope.BookLabel(
    sync: EhSync, book: EhBook, detail: String = "", error: Boolean = false, showDownloadDate: Boolean = false,
) {
    // The coroutine belongs to a visible lazy-list item and stops on disposal.
    val cover by produceState<ImageBitmap?>(null, book.gid, book.folder) {
        value = thumbnailSlots.withPermit { sync.thumbnail(book.gid)?.asImageBitmap() }
    }
    Box(Modifier.size(40.dp, 55.dp).clip(RoundedCornerShape(6.dp)).background(colors.surfaceVariant),
        contentAlignment = Alignment.Center) {
        val bitmap = cover
        if (bitmap == null) Icon(Icons.AutoMirrored.Filled.List, null, tint = colors.outline)
        else Image(bitmap, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
    }
    Column(Modifier.weight(1f)) {
        Text(book.label(), maxLines = 2, overflow = TextOverflow.Ellipsis, style = type.titleSmall)
        Text("ehv:${book.gid}", style = type.bodySmall, color = colors.onSurfaceVariant)
        if (showDownloadDate && book.downloadTimeMillis != null) {
            val date = remember(book.downloadTimeMillis) { downloadDate(book.downloadTimeMillis) }
            Text("下载于 $date", style = type.bodySmall, color = colors.onSurfaceVariant)
        }
        if (detail.isNotBlank()) Text(detail, style = type.bodySmall,
            color = if (error) colors.error else colors.onSurfaceVariant)
    }
}
