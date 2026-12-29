package com.ulleo.ucm.viewer.shelf

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.edit
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.ulleo.ucm.viewer.R
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerRemote
import kotlinx.coroutines.*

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
    var menu by remember { mutableStateOf(false) }
    var reset by remember { mutableIntStateOf(0) }
    var message by remember { mutableStateOf("") }
    var loading by remember { mutableStateOf(true) }
    var offline by remember { mutableStateOf(false) }
    val grid = key(reset) { rememberLazyGridState() }

    LifecycleResumeEffect(state) {
        state.resume()
        onPauseOrDispose {}
    }
    LaunchedEffect(state.refresh) {
        if (state.refresh == 0) return@LaunchedEffect
        loading = true
        message = ""
        try {
            val current = state.catalog?.takeIf { it.version.isNotEmpty() } ?: shelf.cachedCatalog()
            if (current != null && state.catalog == null) state.show(current)
            state.show(shelf.refresh(current, state::show))
            offline = false
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            offline = e is ViewerFailure && e.code == "offline"
            message = (e as? ViewerFailure)?.message ?: "暂时无法取得书目"
        } finally {
            loading = false
        }
    }

    fun select(group: Group) {
        state.select(group)
        menu = false
        reset++
    }

    BackHandler(state.detail != null || state.category != Updates) {
        if (state.detail != null) state.back() else select(Updates)
    }

    val tint = if (tv) Brush.linearGradient(listOf(Color(0xFF142B34), colors.background, Color(0xFF0B1117)))
        else Brush.verticalGradient(listOf(colors.background, colors.background))
    CompositionLocalProvider(LocalContentColor provides colors.onBackground) {
        BoxWithConstraints(Modifier.fillMaxSize().background(tint)) {
            val wide = tv && maxWidth >= 670.dp
            val detail = state.detail
            if (detail != null) {
                key(detail.cardId) {
                    BookDetail(remote, shelf, detail, tv, wide, offline, state::back)
                }
            } else {
                val columns = if (tv) (if (wide) 6 else 3) else layout
                val swipe = if (tv) Modifier else Modifier.pointerInput(Unit) {
                    var distance = 0f
                    detectHorizontalDragGestures(
                        onDragStart = { distance = if (it.x in 24.dp.toPx()..92.dp.toPx()) 0f else Float.NaN },
                        onHorizontalDrag = { _, delta -> distance += delta },
                        onDragEnd = { if (distance > 48.dp.toPx()) menu = true },
                    )
                }
                val openMenu = { menu = true }
                Column(Modifier.fillMaxSize().then(swipe).padding(horizontal = if (wide) 32.dp else 10.dp)
                    .onPreviewKeyEvent {
                        if (it.key != Key.Menu) false else {
                            if (it.type == KeyEventType.KeyDown) openMenu()
                            true
                        }
                    }) {
                    Row(Modifier.height(if (wide) 68.dp else 60.dp), verticalAlignment = Alignment.CenterVertically) {
                        Tool(Symbol.Menu, action = openMenu)
                        Text(state.category.name, Modifier.weight(1f).padding(start = 5.dp), fontWeight = FontWeight.Bold,
                            fontSize = 21.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Tool(Symbol.Refresh, request = tv && state.cards.isEmpty() && !loading, action = state::resume)
                        if (!tv) {
                            val symbol = when (layout) {
                                3 -> Symbol.Three
                                2 -> Symbol.Two
                                else -> Symbol.List
                            }
                            Tool(symbol) {
                                layout = if (layout == 1) 3 else layout - 1
                                device.edit { putInt("layout", layout) }
                            }
                        }
                    }
                    if (state.category.kind.isNotEmpty() && !tv) {
                        Row(Modifier.fillMaxWidth().padding(horizontal = 6.dp)
                            .background(colors.surfaceVariant, corners).padding(start = 12.dp),
                            verticalAlignment = Alignment.CenterVertically) {
                            Hint(state.category.name, Modifier.weight(1f))
                            TextButton(onClick = { select(Updates) }) { Text("清除筛选") }
                        }
                    }
                    if (loading) LinearProgressIndicator(Modifier.fillMaxWidth())
                    val incomplete = state.catalog?.version.isNullOrEmpty()
                    val note = when {
                        message.isNotEmpty() -> "$message · 请刷新重试"
                        loading && incomplete -> "正在整理书目…"
                        remote.library.readOnly -> "工作库只读，暂时只能浏览资料"
                        remote.library.targetId.isBlank() -> "请在电脑上确认目标书库"
                        else -> ""
                    }
                    if (note.isNotEmpty()) Hint(note, Modifier.padding(horizontal = 8.dp, vertical = 6.dp))
                    if (message.isEmpty() && updateNotice != null) {
                        Text(updateNotice, Modifier.fillMaxWidth().press(action = onSettings)
                            .background(colors.surfaceVariant).padding(horizontal = 12.dp, vertical = 6.dp),
                            color = colors.primary, fontSize = 13.sp, lineHeight = 19.sp,
                            maxLines = 3, overflow = TextOverflow.Ellipsis)
                    }
                    if (state.cards.isEmpty()) {
                        Column(Modifier.weight(1f).fillMaxWidth().padding(24.dp),
                            verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                            val empty = when {
                                incomplete -> if (loading) "" else "暂时无法取得完整书目"
                                state.category == Recent -> "本机还没有阅读记录"
                                state.category == Updates -> "书库暂无漫画"
                                else -> "这个分组还没有漫画"
                            }
                            Text(empty, fontSize = 18.sp, fontWeight = FontWeight.Bold)
                            TextButton(onClick = openMenu) { Text("打开分类") }
                        }
                    } else {
                        key(reset) {
                            Wall(shelf, state, columns, tv, grid, offline, Modifier.weight(1f), openMenu)
                        }
                    }
                    if (wide) Hint("←  分类         确认  查看详情         返回  上一级", Modifier.padding(10.dp))
                }
                if (menu) Categories(state, tv, { menu = false }, ::select) {
                    menu = false
                    onSettings()
                }
            }
        }
    }
}

@Composable
private fun Wall(
    shelf: Shelf, state: Browse, columns: Int, tv: Boolean, grid: LazyGridState, offline: Boolean,
    modifier: Modifier, openMenu: () -> Unit,
) {
    var restore by remember { mutableStateOf(tv) }
    val groups = remember(state.catalog) { state.catalog?.groups?.associate { it.groupId to it.name }.orEmpty() }
    LazyVerticalGrid(GridCells.Fixed(columns), modifier.fillMaxWidth(), state = grid,
        contentPadding = PaddingValues(start = 5.dp, end = 5.dp, top = 5.dp, bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(if (tv) 10.dp else 14.dp),
        horizontalArrangement = Arrangement.spacedBy(if (tv) 15.dp else 10.dp)) {
        itemsIndexed(state.cards, key = { _, card -> card.cardId }) { index, book ->
            val badge = when {
                book.members.none { it.status == "packed" } -> "未入库"
                book.seriesId.isNotEmpty() -> "系列"
                else -> ""
            }
            val open = Modifier.onPreviewKeyEvent {
                if (tv && it.type == KeyEventType.KeyDown && it.key == Key.DirectionLeft && index % columns == 0) {
                    openMenu()
                    true
                } else false
            }.press(restore && state.focus == book.cardId, onFocus = { restore = false }) { state.open(book) }
            val label = book.groupIds.mapNotNull(groups::get).joinToString(" · ")
            val title: @Composable () -> Unit = {
                Text(book.title, if (tv) Modifier.padding(horizontal = 7.dp, vertical = 4.dp) else Modifier,
                    maxLines = if (columns == 1) 2 else 1, overflow = TextOverflow.Ellipsis,
                    fontWeight = FontWeight.SemiBold, fontSize = if (columns == 1) 17.sp else 15.sp)
                if (!tv && label.isNotEmpty()) Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    color = colors.onSurfaceVariant, fontSize = 12.sp, lineHeight = 17.sp)
            }
            if (columns == 1) {
                Row(open.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(15.dp)) {
                    Cover(shelf, book.cover, book.title, offline, Modifier.width(74.dp), badge, revision = state.refresh)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) { title() }
                }
            } else {
                Column(open.fillMaxWidth()) {
                    Cover(shelf, book.cover, book.title, offline, Modifier.fillMaxWidth(), badge,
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

@Composable
private fun Categories(
    state: Browse, tv: Boolean, close: () -> Unit, choose: (Group) -> Unit, settings: () -> Unit,
) {
    val groups = listOf(Updates, Recent) + state.catalog?.groups.orEmpty()
    val initial = groups.indexOfFirst { it.groupId == state.category.groupId }.coerceAtLeast(0)
    Dialog(close, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        val list = rememberLazyListState(initialFirstVisibleItemIndex = (initial - 3).coerceAtLeast(0))
        var restore by remember { mutableStateOf(tv) }
        Box(Modifier.fillMaxSize().onPreviewKeyEvent {
            if (it.type == KeyEventType.KeyDown && (it.key == Key.DirectionRight || it.key == Key.Menu)) {
                close()
                true
            } else false
        }) {
            Spacer(Modifier.fillMaxSize().clickable { close() })
            Column(Modifier.widthIn(max = if (tv) 290.dp else 336.dp).fillMaxWidth(if (tv) 1f else .88f)
                .fillMaxHeight().background(colors.surface, RoundedCornerShape(topEnd = 18.dp, bottomEnd = 18.dp))
                .padding(14.dp)) {
                Row(Modifier.height(52.dp).padding(start = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                    Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(33.dp))
                    Text("ucm Viewer", Modifier.padding(start = 10.dp), fontWeight = FontWeight.Bold, fontSize = 20.sp)
                }
                LazyColumn(Modifier.weight(1f), state = list, contentPadding = PaddingValues(vertical = 8.dp)) {
                    items(groups, key = Group::groupId) { group ->
                        if (group == groups.getOrNull(2)) {
                            HorizontalDivider(Modifier.padding(vertical = 10.dp), color = colors.onSurface.copy(alpha = .12f))
                            Hint("书库分组", Modifier.padding(start = 14.dp, bottom = 8.dp))
                        }
                        val active = group.groupId == state.category.groupId
                        Text(group.name, Modifier.fillMaxWidth().press(active && restore, onFocus = { restore = false }) {
                            choose(group)
                        }.background(if (active) colors.surfaceVariant else Color.Transparent)
                            .padding(horizontal = 14.dp, vertical = 13.dp),
                            fontWeight = if (active) FontWeight.Bold else FontWeight.Medium,
                            color = if (active) colors.primary else colors.onSurface)
                    }
                }
                HorizontalDivider(color = colors.onSurface.copy(alpha = .12f))
                Text("设置", Modifier.fillMaxWidth().press(action = settings).padding(14.dp), color = colors.primary)
            }
        }
    }
}
