package com.ulleo.ucm.viewer.shelf

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.Info
import androidx.compose.material3.*
import androidx.compose.material3.pulltorefresh.PullToRefreshDefaults
import androidx.compose.material3.pulltorefresh.pullToRefresh
import androidx.compose.material3.pulltorefresh.rememberPullToRefreshState
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.nestedscroll.*
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.edit
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.ulleo.ucm.viewer.CacheSize
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.sync.PhoneSyncEntry
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first

// Opening a tag from a detail is a new level. Changing the search from the
// results page replaces just that level and keeps the original return path.
private class ShelfPage(val state: Browse, val previous: ShelfPage? = null) {
    var completedRefresh by mutableIntStateOf(-1)
    var grid by mutableStateOf(LazyGridState())
    var barVisible by mutableStateOf(true)
    var position = DetailPosition()
    var message by mutableStateOf("")
    var offline by mutableStateOf(false)
}

// Observe actual grid drags without consuming any of the scroll or fling.
private class PhoneBar(private val page: ShelfPage, private val threshold: Float) : NestedScrollConnection {
    private var distance = 0f

    override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
        if (source != NestedScrollSource.UserInput) return Offset.Zero
        val dy = consumed.y + available.y.coerceAtLeast(0f)
        distance = if (page.barVisible) (distance + dy).coerceAtMost(0f) else (distance + dy).coerceAtLeast(0f)
        if (kotlin.math.abs(distance) >= threshold) {
            page.barVisible = distance > 0
            distance = 0f
        }
        return Offset.Zero
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ShelfScreen(
    remote: ViewerRemote, tv: Boolean, onSettings: () -> Unit, updateNotice: String?,
    budget: Long = CacheSize.Default.bytes(tv), prefetchAhead: Int = 3,
    toggleNightMode: () -> Unit = {}, selectPrefetch: (Int) -> Unit = {},
) {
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
    val shelf = remember(remote, history) { Shelf(remote, history, budget) }
    LaunchedEffect(shelf, budget) {
        withContext(Dispatchers.IO) { shelf.cache.resize(budget) }
    }
    val favorites = rememberTagFavorites(remote, device)
    val root = remember(history) { ShelfPage(Browse(history)) }
    var currentPage by remember(root) { mutableStateOf(root) }
    val page = currentPage
    val state = page.state
    val randomChoices = remember(root.state.catalog) { root.state.randomChoices() }
    val layoutKey = if (tv) "tv-layout" else "layout"
    var layout by remember(layoutKey) { mutableIntStateOf(device.getInt(layoutKey, if (tv) 0 else 3)) }
    val message = page.message
    val offline = page.offline
    val request = state.refresh
    val loading = state.detail == null && page.completedRefresh != request
    val counts = if (loading) null else remember(shelf, state, request) { PageCounts(shelf, message.isNotEmpty()) }

    // Changing filters is navigation, not a return from the background.
    // Keep completed requests with their page so coming back can reuse it.
    LifecycleResumeEffect(root) {
        currentPage.state.resume()
        onPauseOrDispose {}
    }
    LaunchedEffect(state, request) {
        if (request == 0 || request == page.completedRefresh) return@LaunchedEffect
        if (state.detail != null && (state.search != null || !state.catalog?.version.isNullOrEmpty())) {
            page.completedRefresh = request
            return@LaunchedEffect
        }
        page.message = ""
        try {
            // A short preview would clamp a saved grid position to its last row.
            val preview: (Catalog) -> Unit = { if (page.grid.firstVisibleItemIndex == 0) state.show(it) }
            val current = state.catalog?.takeIf { it.version.isNotEmpty() }
                ?: shelf.cachedCatalog(state.search, preview)?.also(state::show)
            val fresh = shelf.refresh(current, state.search, preview)
            state.show(fresh)
            if (state.search == null) {
                val key = "favorites-" + remote.shelfId()
                val old = device.getStringSet(key, null).orEmpty()
                val left = favorites.importGroups(fresh.groups, old)
                if (old != left) device.edit { putStringSet(key, left) }
                favorites.refresh(fresh.groups.mapNotNull { it.tag })
            }
            page.offline = false
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            page.offline = e is ViewerFailure && e.code == "offline"
            page.message = (e as? ViewerFailure)?.message ?: "暂时无法取得书目"
        } finally {
            if (isActive) page.completedRefresh = request
        }
    }

    fun select(group: Group) {
        if (root.state.detail != null) root.state.back()
        root.position = DetailPosition()
        root.grid = LazyGridState()
        root.barVisible = true
        root.state.select(group)
        if (page !== root && root.state.catalog?.version.isNullOrEmpty()) root.state.resume()
        currentPage = root
    }

    fun search(query: ShelfSearch) {
        val previous = if (state.detail == null) page.previous ?: page else page
        state.leaveForSearch()
        currentPage = ShelfPage(Browse(history, query).apply { resume() }, previous)
    }

    fun findTag(tag: ShelfTag) = search(ShelfSearch(tag))

    fun back() {
        when {
            state.detail != null -> {
                state.back()
                page.position = DetailPosition()
            }
            page.previous != null -> currentPage = page.previous
            else -> select(Updates)
        }
    }
    BackHandler(state.detail != null || page.previous != null || state.category != Updates, ::back)

    val backdrop = if (tv) Modifier.background(Brush.linearGradient(
        listOf(Color(0xFF142B34), colors.background, Color(0xFF0B1117)))) else Modifier.background(colors.background)
    CompositionLocalProvider(LocalContentColor provides colors.onBackground, LocalIconShelf provides shelf) {
        FavoriteDialogs(favorites, tv)
        BoxWithConstraints(Modifier.fillMaxSize().then(backdrop)) {
            val wide = tv && maxWidth >= 670.dp
            // Opening the TV drawer narrows the wall temporarily, without reflowing its rows.
            val bars = WindowInsets.systemBars.asPaddingValues()
            val width = maxWidth - bars.calculateLeftPadding(LayoutDirection.Ltr) - bars.calculateRightPadding(LayoutDirection.Ltr)
            val layouts = ShelfColumns(tv, width, wide, layout)
            val narrowTag = !state.search?.tags.isNullOrEmpty() && maxWidth < 360.dp
            val detail = state.detail
            if (detail != null) {
                key(detail.cardId) {
                    // The phone detail draws its chapter scrim behind the status bar.
                    val insets = if (tv) Modifier.systemBarsPadding() else Modifier
                    Box(Modifier.fillMaxSize().then(insets).imePadding()) {
                        BookDetail(remote, shelf, detail, tv, wide, offline, prefetchAhead, ::findTag, page.position, ::back,
                            favorites::refresh, selectPrefetch)
                    }
                }
            } else ShelfDrawers(root.state, tv, !tv && !updateNotice.isNullOrBlank(),
                ::select, onSettings, favorites, state.tag, ::findTag, toggleNightMode, loading, state::resume,
                random = if (offline || randomChoices.isEmpty()) null else ({ state.openRandom(randomChoices) }),
            ) { menuOpen, openMenu ->
                val showTitle = tv && maxWidth >= 500.dp
                val columns = layouts.count
                val roomy = tv && maxWidth >= 670.dp
                val showAmount = if (tv) roomy else maxWidth >= 360.dp
                // Narrower covers fit more rows. Near the end the grid must
                // scroll back to fill the pane. Keep that offset temporary.
                val grid = if (menuOpen) remember(page.grid) {
                    LazyGridState(page.grid.firstVisibleItemIndex, page.grid.firstVisibleItemScrollOffset)
                } else page.grid
                val pull = key(grid) { rememberPullToRefreshState() }
                val refresh = if (tv) Modifier else Modifier
                    .pullToRefresh(isRefreshing = loading, state = pull, onRefresh = state::resume)
                Column(Modifier.fillMaxSize().systemBarsPadding().padding(horizontal = if (roomy) 32.dp else 10.dp)
                    .onPreviewKeyEvent {
                        if (it.key != Key.Menu) false else {
                            if (it.type == KeyEventType.KeyDown && it.nativeKeyEvent.repeatCount == 0) openMenu()
                            true
                        }
                    }) {
                    val threshold = with(LocalDensity.current) { 8.dp.toPx() }
                    val bar = remember(grid, threshold) { PhoneBar(page, threshold) }
                    val incomplete = state.catalog?.version.isNullOrEmpty()
                    val amount = if (!incomplete && showAmount) "${state.cards.size} 部" else null
                    // Hiding the bar may make the last row fit. Only a reverse
                    // drag should reveal it again, not the grid's new bounds.
                    AnimatedVisibility(tv || page.barVisible || !loading && state.cards.isEmpty(),
                        enter = expandVertically(tween(160), expandFrom = Alignment.Top),
                        exit = shrinkVertically(tween(140), shrinkTowards = Alignment.Top)) {
                        Row(Modifier.fillMaxWidth().heightIn(min = if (wide) 68.dp else 60.dp),
                            verticalAlignment = Alignment.CenterVertically) {
                            if (tv) Tool(Symbol.Menu, true, request = !menuOpen && !loading && state.cards.isEmpty(), action = openMenu)
                            if (showTitle) Row(Modifier.weight(1f).padding(start = 5.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                Text(if (state.search != null) "搜索结果" else state.category.label,
                                    Modifier.weight(1f, fill = false), fontWeight = FontWeight.Bold,
                                    fontSize = 21.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                if (amount != null) Hint(amount, Modifier.padding(start = 10.dp))
                            }
                            Box(Modifier.weight(2f).padding(horizontal = if (tv) 12.dp else 4.dp)) {
                                TagSearchBar(shelf, state, favorites, tv, ::search, ::back, openMenu, !showTitle,
                                    amount = if (tv) null else amount)
                            }
                            if (tv || !narrowTag) ColumnPicker(layouts) { choice ->
                                layout = choice
                                device.edit { putInt(layoutKey, choice) }
                            }
                        }
                    }
                    if (!tv) PhoneSyncEntry()
                    val note = when {
                        message.isNotEmpty() -> if (tv) "$message · 请在左侧菜单刷新" else "$message · 请在顶部下拉刷新"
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
                    BoxWithConstraints(Modifier.weight(1f).fillMaxWidth().then(refresh)) {
                        if (state.cards.isEmpty()) {
                            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(24.dp),
                                verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                                val empty = when {
                                    incomplete -> if (message.isEmpty()) "" else "暂时无法取得完整书目"
                                    state.tag != null -> "没有带此标签的漫画"
                                    state.search != null -> "没有匹配的作品"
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
                            key(page.grid) {
                                val scroll = if (tv) Modifier else Modifier.nestedScroll(bar)
                                Wall(shelf, state, columns, tv, grid, offline, counts, maxHeight,
                                    Modifier.fillMaxSize().then(scroll), menuOpen, openMenu)
                            }
                        }
                        if (!tv) PullToRefreshDefaults.Indicator(
                            state = pull, isRefreshing = loading, modifier = Modifier.align(Alignment.TopCenter),
                        )
                    }
                    if (roomy) Hint("←  打开菜单         确认  查看详情         返回  上一级", Modifier.padding(10.dp))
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
    counts: PageCounts?, viewportHeight: Dp, modifier: Modifier, menuOpen: Boolean, openMenu: () -> Unit,
) {
    // A slow refresh may finish after the menu closes. Follow the card
    // only if focus is still in the grid, never back out of the toolbar.
    var inGrid by remember(menuOpen) { mutableStateOf(true) }
    val wall = if (tv) modifier.onFocusChanged { inGrid = it.hasFocus }.focusGroup() else modifier
    var restore by remember(menuOpen, state.cards) { mutableStateOf(tv && !menuOpen && inGrid) }
    // Refresh can move the selected card outside the saved viewport. The
    // card's focus requester only exists once the grid composes that row.
    if (restore) LaunchedEffect(grid, state.cards, state.focus) {
        val id = state.focus
        val index = state.cards.indexOfFirst { it.cardId == id }
        if (index >= 0) grid.revealForFocus(index)
    }
    val groups = remember(state.catalog) { state.catalog?.groups?.associate { it.groupId to it.name }.orEmpty() }
    LazyVerticalGrid(GridCells.Fixed(columns), wall.fillMaxWidth(), state = grid,
        contentPadding = PaddingValues(start = 5.dp, end = 5.dp, top = 5.dp, bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(if (tv) 10.dp else if (columns == 1) 8.dp else 12.dp),
        horizontalArrangement = Arrangement.spacedBy(if (tv) 15.dp else 10.dp)) {
        itemsIndexed(state.cards, key = { _, card -> card.cardId }) { index, book ->
            val unpacked = book.members.none { it.status == "packed" }
            val badge = when {
                unpacked -> "未入库"
                book.seriesId.isNotEmpty() -> "${book.members.size} 章"
                else -> ""
            }
            val progress = shelf.history.progress(book)
            val position = when {
                state.category != Recent -> ""
                progress == 1f -> "已读完"
                else -> shelf.history.positionLabel(book)
            }
            val keys = if (!tv) Modifier else Modifier.onPreviewKeyEvent {
                when {
                    it.type != KeyEventType.KeyDown -> false
                    it.key == Key.DirectionLeft && index % columns == 0 -> {
                        if (it.nativeKeyEvent.repeatCount == 0) openMenu()
                        true
                    }
                    it.key == Key.DirectionDown || it.key == Key.DirectionUp && index >= columns -> {
                        val next = if (it.key == Key.DirectionUp) index - columns
                            else nextRow(index, columns, state.cards.lastIndex)
                        if (next != index) {
                            state.focus(state.cards[next])
                            restore = true
                        }
                        true
                    }
                    else -> false
                }
            }
            val open = keys.press(tv, restore && state.focus == book.cardId, onFocus = {
                restore = false
                state.focus(book)
            }) { state.open(book) }
            val title: @Composable () -> Unit = {
                Text(book.title, if (tv) Modifier.padding(horizontal = 7.dp, vertical = 4.dp) else Modifier,
                    maxLines = if (columns == 1) 2 else 1, overflow = TextOverflow.Ellipsis,
                    fontWeight = FontWeight.SemiBold, fontSize = if (tv || columns == 1) 15.sp else 14.sp)
                if (position.isNotEmpty() || !tv) {
                    val label = position.ifEmpty { book.groupIds.mapNotNull(groups::get).joinToString(" · ") }
                    if (label.isNotEmpty()) Text(label,
                        if (tv) Modifier.padding(start = 7.dp, end = 7.dp, bottom = 4.dp) else Modifier,
                        maxLines = if (position.isEmpty()) 1 else 2, overflow = TextOverflow.Ellipsis,
                        color = if (position.isEmpty()) colors.onSurfaceVariant else colors.primary,
                        fontSize = if (tv) 13.sp else 12.sp, lineHeight = 17.sp)
                }
            }
            if (columns == 1) {
                Row(open.fillMaxWidth().background(colors.surface).padding(8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Cover(shelf, book.cover, book.title, offline, tv, Modifier.width(58.dp), revision = state.refresh,
                        progress = progress)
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
                // On a three-column TV wall, reserve the text's measured height first.
                // Center the whole card in the grid cell, keeping focus inside the gutters.
                val fit = tv && columns == 3
                val cell = if (fit) Modifier.wrapContentWidth()
                    .heightIn(max = (viewportHeight - 10.dp).coerceAtLeast(0.dp)) else Modifier.fillMaxWidth()
                Column(cell.then(open).padding(if (tv) 4.dp else 0.dp)) {
                    val cover = if (fit) Modifier.weight(1f, fill = false).align(Alignment.CenterHorizontally)
                        else Modifier.fillMaxWidth()
                    Cover(shelf, book.cover, book.title, offline, tv, cover, badge,
                        overlay = if (columns == 2) book.title else "", revision = state.refresh, progress = progress,
                        position = position)
                    if (columns != 2) {
                        Spacer(Modifier.height(6.dp))
                        title()
                    }
                }
            }
        }
    }
}
