package com.ulleo.ucm.viewer.shelf

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Info
import androidx.compose.material3.*
import androidx.compose.material3.pulltorefresh.pullToRefresh
import androidx.compose.material3.pulltorefresh.rememberPullToRefreshState
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.edit
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerRemote
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ShelfScreen(remote: ViewerRemote, tv: Boolean, onSettings: () -> Unit, updateNotice: String?) {
    val context = LocalContext.current
    val device = remember { context.getSharedPreferences("shelf", 0) }
    val reading by produceState<History?>(null, remote) {
        value = withContext(Dispatchers.IO) {
            val entries = context.getSharedPreferences("reading-" + remote.shelfId(), 0)
            History(entries.all) { changes ->
                entries.edit { changes.forEach { (path, page) -> putString(path, page) } }
            }
        }
    }
    val history = reading ?: return
    val shelf = remember(remote, history, tv) { Shelf(remote, history, (if (tv) 128L else 256L) shl 20) }
    val state = remember(history) { Browse(history) }
    var layout by remember { mutableIntStateOf(device.getInt("layout", 3)) }
    var reset by remember { mutableIntStateOf(0) }
    var message by remember(state.refresh) { mutableStateOf("") }
    var loading by remember(state.refresh) { mutableStateOf(true) }
    var offline by remember { mutableStateOf(false) }
    val grid = key(reset) { rememberLazyGridState() }
    val counts = if (loading) null else remember(shelf, state.refresh) { PageCounts(shelf, message.isNotEmpty()) }

    LifecycleResumeEffect(state) {
        state.resume()
        onPauseOrDispose {}
    }
    LaunchedEffect(state.refresh) {
        if (state.refresh == 0) return@LaunchedEffect
        try {
            val current = state.catalog?.takeIf { it.version.isNotEmpty() }
                ?: shelf.cachedCatalog(state::show)?.also(state::show)
            state.show(shelf.refresh(current, state::show))
            offline = false
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            offline = e is ViewerFailure && e.code == "offline"
            message = (e as? ViewerFailure)?.message ?: "暂时无法取得书目"
        } finally {
            if (isActive) loading = false
        }
    }

    fun select(group: Group) {
        state.select(group)
        reset++
    }

    BackHandler(state.detail != null || state.category != Updates) {
        if (state.detail != null) state.back() else select(Updates)
    }

    val backdrop = if (tv) Modifier.background(Brush.linearGradient(
        listOf(Color(0xFF142B34), colors.background, Color(0xFF0B1117)))) else Modifier.background(colors.background)
    CompositionLocalProvider(LocalContentColor provides colors.onBackground) {
        BoxWithConstraints(Modifier.fillMaxSize().then(backdrop)) {
            val wide = tv && maxWidth >= 670.dp
            val detail = state.detail
            if (detail != null) {
                key(detail.cardId) {
                    Box(Modifier.fillMaxSize().systemBarsPadding().imePadding()) {
                        BookDetail(remote, shelf, detail, tv, wide, offline, state::back)
                    }
                }
            } else CategoryDrawer(state, tv, remote, device, !tv && !updateNotice.isNullOrBlank(),
                ::select, onSettings) { openMenu ->
                val columns = if (tv) (if (wide) 6 else 3) else layout
                val pull = rememberPullToRefreshState()
                val refresh = if (tv) Modifier else Modifier
                    .pullToRefresh(isRefreshing = loading, state = pull, onRefresh = state::resume)
                Column(Modifier.fillMaxSize().systemBarsPadding().then(refresh).padding(horizontal = if (wide) 32.dp else 10.dp)
                    .onPreviewKeyEvent {
                        if (it.key != Key.Menu) false else {
                            if (it.type == KeyEventType.KeyDown) openMenu()
                            true
                        }
                    }) {
                    Row(if (tv) Modifier.height(if (wide) 68.dp else 60.dp) else Modifier.heightIn(min = 54.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        Tool(Symbol.Menu, tv, action = openMenu)
                        Text(state.category.name, Modifier.weight(1f).padding(start = 5.dp), fontWeight = FontWeight.Bold,
                            fontSize = if (tv) 21.sp else 18.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        if (!tv && state.category.kind.isNotEmpty()) {
                            IconButton(onClick = { select(Updates) }) {
                                Icon(Icons.Filled.Clear, "清除筛选", Modifier.size(20.dp), tint = colors.onSurfaceVariant)
                            }
                        }
                        val pulling by remember(pull) { derivedStateOf { pull.distanceFraction > 0f } }
                        if (loading || !tv && pulling) {
                            Box(Modifier.size(48.dp), contentAlignment = Alignment.Center) {
                                if (loading) CircularProgressIndicator(Modifier.size(if (tv) 24.dp else 20.dp), strokeWidth = 2.dp)
                                else CircularProgressIndicator(progress = { pull.distanceFraction.coerceAtMost(1f) },
                                    modifier = Modifier.size(20.dp), strokeWidth = 2.dp)
                            }
                        } else Tool(Symbol.Refresh, tv, request = tv && state.cards.isEmpty(), action = state::resume)
                        if (!tv) {
                            val symbol = when (layout) {
                                3 -> Symbol.Three
                                2 -> Symbol.Two
                                else -> Symbol.List
                            }
                            Tool(symbol, tv) {
                                layout = if (layout == 1) 3 else layout - 1
                                device.edit { putInt("layout", layout) }
                            }
                        }
                    }
                    val incomplete = state.catalog?.version.isNullOrEmpty()
                    val note = when {
                        message.isNotEmpty() -> "$message · 请刷新重试"
                        loading && incomplete -> "正在整理书目…"
                        remote.library.readOnly -> "工作库只读，暂时只能浏览资料"
                        remote.library.targetId.isBlank() -> "请在电脑上确认目标书库"
                        else -> ""
                    }
                    if (note.isNotEmpty()) {
                        if (tv) Hint(note, Modifier.padding(horizontal = 8.dp, vertical = 6.dp))
                        else ShelfNotice(note)
                    }
                    if (tv && message.isEmpty() && updateNotice != null) {
                        Text(updateNotice, Modifier.fillMaxWidth().press(tv, action = onSettings)
                            .background(colors.surfaceVariant).padding(horizontal = 12.dp, vertical = 6.dp),
                            color = colors.primary, fontSize = 13.sp, lineHeight = 19.sp,
                            maxLines = 3, overflow = TextOverflow.Ellipsis)
                    }
                    if (state.cards.isEmpty()) {
                        Column(Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState()).padding(24.dp),
                            verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                            val empty = when {
                                incomplete -> if (message.isEmpty()) "" else "暂时无法取得完整书目"
                                state.category == Recent -> "本机还没有阅读记录"
                                state.category == Updates -> "书库暂无漫画"
                                else -> "这个分组还没有漫画"
                            }
                            if (!tv && empty.isNotEmpty()) {
                                Icon(Icons.AutoMirrored.Filled.List, null, Modifier.size(52.dp)
                                    .background(colors.primaryContainer, CircleShape).padding(13.dp), tint = colors.primary)
                                Spacer(Modifier.height(12.dp))
                            }
                            Text(empty, fontSize = if (tv) 18.sp else 16.sp, fontWeight = FontWeight.Bold)
                            if (tv) TextButton(onClick = openMenu) { Text("打开分类") }
                            else if (empty.isNotEmpty()) {
                                Spacer(Modifier.height(8.dp))
                                FilledTonalButton(onClick = openMenu) { Text("打开分类") }
                            }
                        }
                    } else {
                        key(reset) {
                            Wall(shelf, state, columns, tv, grid, offline, counts, Modifier.weight(1f), openMenu)
                        }
                    }
                    if (wide) Hint("←  分类         确认  查看详情         返回  上一级", Modifier.padding(10.dp))
                }
            }
        }
    }
}

@Composable
private fun ShelfNotice(text: String) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 5.dp, vertical = 3.dp)
        .background(colors.surfaceVariant, corners).padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(9.dp)) {
        Icon(Icons.Filled.Info, null, Modifier.size(18.dp), tint = colors.onSurfaceVariant)
        Text(text, Modifier.weight(1f), color = colors.onSurfaceVariant, style = MaterialTheme.typography.bodySmall,
            maxLines = 3, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun Wall(
    shelf: Shelf, state: Browse, columns: Int, tv: Boolean, grid: LazyGridState, offline: Boolean,
    counts: PageCounts?, modifier: Modifier, openMenu: () -> Unit,
) {
    var restore by remember { mutableStateOf(tv) }
    val groups = remember(state.catalog) { state.catalog?.groups?.associate { it.groupId to it.name }.orEmpty() }
    LazyVerticalGrid(GridCells.Fixed(columns), modifier.fillMaxWidth(), state = grid,
        contentPadding = PaddingValues(start = 5.dp, end = 5.dp, top = 5.dp, bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(if (tv) 10.dp else if (columns == 1) 8.dp else 12.dp),
        horizontalArrangement = Arrangement.spacedBy(if (tv) 15.dp else 10.dp)) {
        itemsIndexed(state.cards, key = { _, card -> card.cardId }) { index, book ->
            val unpacked = book.members.none { it.status == "packed" }
            val badge = when {
                unpacked -> "未入库"
                book.seriesId.isNotEmpty() -> "系列"
                else -> ""
            }
            val keys = if (!tv) Modifier else Modifier.onPreviewKeyEvent {
                if (it.type == KeyEventType.KeyDown && it.key == Key.DirectionLeft && index % columns == 0) {
                    openMenu()
                    true
                } else false
            }
            val open = keys.press(tv, restore && state.focus == book.cardId, onFocus = { restore = false }) { state.open(book) }
            val title: @Composable () -> Unit = {
                Text(book.title, if (tv) Modifier.padding(horizontal = 7.dp, vertical = 4.dp) else Modifier,
                    maxLines = if (columns == 1) 2 else 1, overflow = TextOverflow.Ellipsis,
                    fontWeight = FontWeight.SemiBold, fontSize = if (tv || columns == 1) 15.sp else 14.sp)
                if (!tv) {
                    val label = book.groupIds.mapNotNull(groups::get).joinToString(" · ")
                    if (label.isNotEmpty()) Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis,
                        color = colors.onSurfaceVariant, fontSize = 12.sp, lineHeight = 17.sp)
                }
            }
            if (columns == 1) {
                Row(open.fillMaxWidth().background(colors.surface).padding(8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Cover(shelf, book.cover, book.title, offline, tv, Modifier.width(58.dp), revision = state.refresh)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        title()
                        if (unpacked) Text(badge, color = colors.error, style = MaterialTheme.typography.labelMedium)
                    }
                    val pages by key(book) {
                        produceState("—", counts) {
                            if (counts == null) return@produceState
                            snapshotFlow {
                                !grid.isScrollInProgress && grid.layoutInfo.visibleItemsInfo.any { it.key == book.cardId }
                            }.first { it }
                            value = counts.label(book)
                        }
                    }
                    Column(Modifier.padding(end = 4.dp).widthIn(max = 100.dp), horizontalAlignment = Alignment.End,
                        verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        if (book.seriesId.isNotEmpty()) {
                            Text("${book.members.size} 章", fontSize = 13.sp, color = colors.primary,
                                fontWeight = FontWeight.SemiBold)
                        }
                        Hint("$pages 页")
                    }
                }
            } else {
                Column(open.fillMaxWidth()) {
                    Cover(shelf, book.cover, book.title, offline, tv, Modifier.fillMaxWidth(), badge,
                        overlay = if (columns == 2) book.title else "", revision = state.refresh)
                    if (columns != 2) {
                        Spacer(Modifier.height(6.dp))
                        title()
                    }
                }
            }
        }
    }
}
