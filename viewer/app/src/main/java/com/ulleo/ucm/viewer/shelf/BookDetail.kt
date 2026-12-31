package com.ulleo.ucm.viewer.shelf

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.AnchoredDraggableState
import androidx.compose.foundation.gestures.DraggableAnchors
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.anchoredDraggable
import androidx.compose.foundation.gestures.animateTo
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.AbsoluteAlignment
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.ulleo.ucm.viewer.LocalPhoneNight
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.reader.ReaderScreen
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

private fun Member.number() = when {
    special -> if (chapter.isBlank()) "特典" else "特典 $chapter"
    chapter.isNotBlank() -> "第 ${chapter} 章"
    else -> ""
}

private fun Member.chapterName(series: String) = listOf(subtitle.trim(), title.trim()).firstOrNull {
    it.isNotEmpty() && it != series && it != number()
}.orEmpty()

private fun Member.statusName() = when (status) {
    "packed" -> "已入库"
    "pending" -> "待整理"
    "organized" -> "已整理"
    "error" -> "有错误"
    else -> "未入库"
}

// A tag search replaces this screen. Keep the two return positions independently,
// without retaining covers, a reader session or the previous detail response.
internal class DetailPosition {
    val main = DetailPage()
    var chapter by mutableStateOf<DetailPage?>(null)
    val chapters = LazyListState()
    var choosingChapter = false
}

internal class DetailPage(val bookId: String? = null) {
    val grid = LazyGridState()
    var expanded by mutableStateOf(false)
    var origin: DetailTarget? = null
}

internal sealed interface DetailTarget {
    data object Back : DetailTarget
    data object Start : DetailTarget
    data object Resume : DetailTarget
    data class Cover(val bookId: String) : DetailTarget
    data class Read(val bookId: String) : DetailTarget
    data class Tag(val key: ShelfTagKey) : DetailTarget
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun BookDetail(
    remote: ViewerRemote, shelf: Shelf, selected: Card, tv: Boolean, wide: Boolean, offline: Boolean,
    prefetchAhead: Int, onTag: (ShelfTag) -> Unit, position: DetailPosition, back: () -> Unit,
    refreshTags: (List<ShelfTag>) -> Unit = {}, selectPrefetch: (Int) -> Unit = {},
) {
    var detail by remember { mutableStateOf<Detail?>(null) }
    var retry by remember { mutableIntStateOf(0) }
    var message by remember { mutableStateOf("") }
    var reading by remember { mutableStateOf<ReadingStart?>(null) }
    val page = position.chapter ?: position.main
    val leave: () -> Unit = { if (page.bookId != null) position.chapter = null else back() }
    BackHandler(page.bookId != null, leave)

    LaunchedEffect(retry) {
        detail = null
        message = ""
        try {
            if (offline && retry == 0) {
                try {
                    detail = shelf.detail(selected.cardId, offline = true)
                    message = detail?.message.orEmpty()
                } catch (_: ViewerFailure) {
                    // Without a cached detail, try the computer again.
                }
            }
            val latest = shelf.detail(selected.cardId)
            detail = latest
            message = latest.message
            if (latest.message.isEmpty()) refreshTags(latest.card.members.flatMap { it.tagDetails.orEmpty() })
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            detail = null
            message = when {
                e !is ViewerFailure -> "暂时无法取得详情"
                e.code == "gone" -> "这张卡片已失效，请返回书架刷新"
                else -> e.message
            }
        }
    }
    val active = reading
    if (active != null) {
        Box(if (tv) Modifier else Modifier.systemBarsPadding()) {
            ReaderScreen(remote, tv, active, {
                if (reading === active) shelf.history.displayed(it)
            }, { reading = null }, shelf.cache, prefetchAhead, selectPrefetch)
        }
        return
    }

    val card = detail?.card
    val chapter = remember(page, card) { page.bookId?.let { id -> card?.members?.find { it.bookId == id } } }
    val series = selected.seriesId.isNotEmpty() && page.bookId == null
    // Use this member's own progress, but keep the series for continuous reading.
    val entry = remember(card, page) {
        when {
            page.bookId == null -> card
            card == null || chapter == null -> null
            else -> card.copy(title = chapter.title.ifBlank { card.title },
                cover = chapter.cover, members = listOf(chapter))
        }
    }
    val plan = entry?.let { shelf.history.plan(it) }
    var pending by remember(page, card) { mutableStateOf(tv && message.isEmpty()) }
    val target = when {
        !pending || card == null -> null
        plan == null -> DetailTarget.Back
        page.origin != null -> page.origin
        plan.resume != null -> DetailTarget.Resume
        plan.start != null -> DetailTarget.Start
        else -> DetailTarget.Back
    }
    val window = LocalWindowInfo.current.containerSize
    val landscape = !tv && window.width > window.height
    val sheet = if (!tv && series && !landscape) rememberStandardBottomSheetState(
        initialValue = if (position.choosingChapter) SheetValue.Expanded else SheetValue.PartiallyExpanded
    ) else null
    val scope = rememberCoroutineScope()
    val expanded = sheet?.targetValue == SheetValue.Expanded
    if (sheet != null) {
        SideEffect { position.choosingChapter = expanded }
    }
    val close: () -> Unit = {
        if (expanded) scope.launch { sheet.partialExpand() } else leave()
    }
    BackHandler(expanded, close)
    val inset = if (wide) 40.dp else 16.dp
    // The system bars reappear after the reader closes. Keep the same viewport
    // during that transition so a grid scrolled to the bottom stays there.
    val safe = WindowInsets.systemBarsIgnoringVisibility.union(WindowInsets.displayCutout)
    val frame = if (tv) Modifier else Modifier.windowInsetsPadding(safe)
    val header: @Composable () -> Unit = {
        if (tv) Row(Modifier.padding(horizontal = inset).height(if (wide) 50.dp else 56.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Tool(Symbol.Back, tv, request = target == DetailTarget.Back, action = close)
            val title = when {
                series -> "系列详情"
                page.bookId != null -> "章节详情"
                else -> "单本详情"
            }
            Hint(title, Modifier.weight(1f))
            if (wide) Hint(if (page.bookId == null) "返回  上一级" else "返回  系列详情")
        }
        if (message.isNotEmpty()) {
            Row(Modifier.fillMaxWidth().padding(horizontal = inset).background(colors.surfaceVariant, corners).padding(start = 12.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Hint(message, Modifier.weight(1f))
                Tool(Symbol.Refresh, tv, request = tv) { retry++ }
            }
        }
    }
    if (card == null || entry == null || plan == null) {
        Column(frame.fillMaxSize()) {
            header()
            if (card != null) Hint("该章节已移出系列，请返回系列详情", Modifier.padding(horizontal = inset))
            else if (message.isEmpty()) CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally)
                .padding(20.dp).then(if (tv) Modifier else Modifier.size(24.dp)))
        }
    } else {
        val info = remember(entry, series) { detailFields(entry.members, series) }
        fun search(tag: ShelfTag) {
            page.origin = DetailTarget.Tag(tag.key)
            onTag(tag)
        }
        val focused = { pending = false }
        fun read(id: DetailTarget, start: ReadingStart?) {
            if (start == null) return
            page.origin = id
            reading = if (chapter != null) start.copy(manual = true) else start
        }

        val art = rememberCover(shelf, entry.cover, message.isNotEmpty())
        val cover: @Composable (Modifier) -> Unit = { modifier ->
            CoverArt(art, entry.title, tv,
                (if (tv) modifier else modifier.shadow(4.dp, corners)).semantics { contentDescription = "《${entry.title}》封面" })
        }
        val chapterRow: @Composable (Member) -> Unit = { member ->
            // Measure the closed sheet without requesting chapter thumbnails.
            val coverId = if (tv || landscape || expanded || sheet?.currentValue == SheetValue.Expanded) member.cover else ""
            ChapterRow(shelf, tv, card.title, member, coverId, message.isNotEmpty(),
                member.registration == plan.lastRead?.registration, target, focused,
                details = {
                    page.origin = DetailTarget.Cover(member.bookId)
                    position.chapter = DetailPage(member.bookId)
                },
                read = {
                    read(DetailTarget.Read(member.bookId), ReadingStart(card.seriesId, member, manual = true))
                })
        }
        val body: @Composable (Modifier) -> Unit = { modifier ->
            Row(modifier.padding(horizontal = inset), horizontalArrangement = Arrangement.spacedBy(32.dp)) {
                if (wide) cover(Modifier.fillMaxWidth(.245f).padding(top = 8.dp))
                LazyVerticalGrid(
                    columns = if (tv && series) GridCells.Adaptive(200.dp) else GridCells.Fixed(1),
                    state = page.grid, modifier = Modifier.weight(1f),
                    contentPadding = PaddingValues(top = if (tv) 8.dp else 16.dp, bottom = if (tv) 24.dp else 18.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    item(key = "summary", span = { GridItemSpan(maxLineSpan) }) {
                        Row(horizontalArrangement = Arrangement.spacedBy(if (tv) 18.dp else 16.dp)) {
                            if (!wide && !landscape) {
                                if (tv) cover(Modifier.fillMaxWidth(.32f))
                                else cover(Modifier.weight(.33f))
                            }
                            val alignment = if (!tv && info.primary.isEmpty()) Alignment.CenterVertically else Alignment.Top
                            Column(Modifier.weight(if (tv) 1f else .67f).align(alignment), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                val member = entry.members.first()
                                val pages = "${pageLabel(entry.members)} 页"
                                val label = if (series) "共 ${entry.members.size} 章" else member.number()
                                if (tv && label.isNotEmpty()) Row(verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                                    Text(label, color = colors.primary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                                    if (series) Hint(pages)
                                }
                                Text(entry.title, fontSize = if (wide) 26.sp else if (tv) 23.sp else 20.sp,
                                    lineHeight = if (tv) 30.sp else 27.sp, fontWeight = FontWeight.Bold)
                                if (!series && member.subtitle.isNotBlank() && member.subtitle != entry.title) {
                                    Hint(member.subtitle)
                                }
                                if (tv) {
                                    if (!series) Hint("${member.statusName()} · $pages")
                                } else {
                                    FlowRow(Modifier.padding(top = 3.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                                        if (label.isNotEmpty()) Text(label, color = colors.primary, fontSize = 13.sp,
                                            lineHeight = 19.sp, fontWeight = FontWeight.SemiBold)
                                        Hint(if (series) pages else "${member.statusName()} · $pages")
                                    }
                                    if (info.primary.isNotEmpty()) Spacer(Modifier.height(5.dp))
                                }
                                if (!series && !member.readable && message.isEmpty()) {
                                    Text(member.reason.ifEmpty { "暂时不可读" },
                                        color = if (tv) Color(0xFFFFD39C) else colors.error,
                                        fontSize = 13.sp, lineHeight = 18.sp)
                                }
                                SummaryFields(info, page, wide, tv, target, focused, ::search)
                            }
                        }
                    }
                    if (tv) {
                        item(key = "commands", span = { GridItemSpan(maxLineSpan) }) {
                            ReadingCommands(plan, tv, series, message.isNotEmpty(), target, focused, ::read)
                        }
                    }
                    if (tv && series) {
                        item(key = "chapters", span = { GridItemSpan(maxLineSpan) }) {
                            SectionHeading("章节", tv, Modifier.padding(vertical = 6.dp))
                        }
                        items(card.members, key = Member::bookId) { chapterRow(it) }
                    }
                    if (info.additional.isNotEmpty()) {
                        item(key = "fields", span = { GridItemSpan(maxLineSpan) }) {
                            SectionHeading("作品资料", tv, Modifier.padding(top = 8.dp))
                        }
                        items(info.additional, key = { "field:" + it.label }, span = { GridItemSpan(maxLineSpan) }) { field ->
                            FieldRow(field, false, tv, target, focused, ::search)
                        }
                    }
                }
            }
        }
        val content: @Composable (Modifier) -> Unit = { modifier ->
            Column(modifier.then(frame)) {
                header()
                body(Modifier.weight(1f))
                if (!tv && !series) ReadingCommands(plan, tv, series, message.isNotEmpty(), target, focused, ::read)
            }
        }
        Box(Modifier.fillMaxSize()) {
            if (!tv && art != null) {
                // Use the same decoded thumbnail behind both the insets and scrolling content.
                val sparse = remember(entry) {
                    entry.members.none { it.notes.isNotBlank() || !it.tagDetails.isNullOrEmpty() || it.tags.isNotEmpty() }
                }
                val night = LocalPhoneNight.current
                val tint = colors.background
                Image(art, contentDescription = null, modifier = Modifier.matchParentSize(),
                    contentScale = ContentScale.Crop, alpha = when {
                        sparse -> if (night) .18f else .23f
                        else -> if (night) .075f else .10f
                    })
                if (sparse) Spacer(Modifier.matchParentSize().background(Brush.verticalGradient(
                    0f to tint.copy(alpha = .65f), .35f to tint.copy(alpha = .53f),
                    .68f to Color.Transparent, 1f to tint.copy(alpha = .20f))))
            }
            when {
                landscape -> LandscapeDetail(position, safe, series, card.members, cover, chapterRow, header, body) { open, toggle ->
                    ReadingCommands(plan, tv, series, message.isNotEmpty(), target, focused, ::read, open, side = true, choose = toggle)
                }
                sheet != null -> ChapterSheet(sheet, safe, position, card.members, chapterRow, content) {
                    ReadingCommands(plan, tv, series, message.isNotEmpty(), target, focused, ::read, expanded) {
                        if (expanded) close() else scope.launch { sheet.expand() }
                    }
                }
                else -> content(Modifier.fillMaxSize())
            }
        }
    }
}

@Composable
private fun LandscapeDetail(
    position: DetailPosition, safe: WindowInsets, series: Boolean, members: List<Member>,
    cover: @Composable (Modifier) -> Unit, chapter: @Composable (Member) -> Unit,
    header: @Composable () -> Unit, body: @Composable (Modifier) -> Unit,
    commands: @Composable (Boolean, (() -> Unit)?) -> Unit,
) {
    BoxWithConstraints(Modifier.fillMaxSize().clipToBounds()) {
        val padding = safe.asPaddingValues()
        val right = padding.calculateRightPadding(LayoutDirection.Ltr)
        val available = maxWidth - padding.calculateLeftPadding(LayoutDirection.Ltr) - right
        val coverWidth = available * .34f
        val panes: @Composable (Modifier, @Composable () -> Unit) -> Unit = { modifier, actions ->
            Row(modifier.fillMaxSize().windowInsetsPadding(safe)) {
                Box(Modifier.width(coverWidth).fillMaxHeight().padding(16.dp), contentAlignment = Alignment.Center) {
                    cover(Modifier)
                }
                Column(Modifier.weight(1f)) {
                    header()
                    body(Modifier.weight(1f))
                    actions()
                }
            }
        }
        if (!series) {
            panes(Modifier) { commands(false, null) }
            return@BoxWithConstraints
        }

        // Cover the details pane exactly, including the system bar on the right.
        val width = available - coverWidth + right
        val px = with(LocalDensity.current) { width.roundToPx().toFloat() }
        val drawer = remember(px) {
            AnchoredDraggableState(position.choosingChapter, DraggableAnchors { true at 0f; false at px })
        }
        val target = drawer.targetValue
        SideEffect { position.choosingChapter = target }
        val showing by remember(drawer) { derivedStateOf { drawer.offset < px - .5f } }
        val scope = rememberCoroutineScope()
        fun show(open: Boolean) {
            scope.launch { drawer.animateTo(open, tween(220)) }
        }
        BackHandler(showing) { show(false) }
        Box(Modifier.fillMaxSize().anchoredDraggable(drawer, reverseDirection = false,
            orientation = Orientation.Horizontal)) {
            val hidden = if (showing) Modifier.clearAndSetSemantics {} else Modifier
            panes(hidden) { commands(false) { show(true) } }
            if (showing) {
                Box(Modifier.matchParentSize()
                    .graphicsLayer { alpha = (1f - drawer.requireOffset() / px).coerceIn(0f, 1f) }
                    .background(Color.Black.copy(alpha = .24f))
                    .clickable(onClickLabel = "收起章节") { show(false) })
                Surface(Modifier.align(AbsoluteAlignment.CenterRight).width(width).fillMaxHeight()
                    .absoluteOffset { IntOffset(drawer.requireOffset().roundToInt(), 0) },
                    shape = RectangleShape,
                    color = colors.background, shadowElevation = 8.dp) {
                    Column(Modifier.windowInsetsPadding(safe.only(WindowInsetsSides.Right + WindowInsetsSides.Vertical))) {
                        commands(true) { show(false) }
                        ChapterList(Modifier.weight(1f), position, members, chapter)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ChapterSheet(
    sheet: SheetState, safe: WindowInsets, position: DetailPosition, members: List<Member>, chapter: @Composable (Member) -> Unit,
    body: @Composable (Modifier) -> Unit, commands: @Composable () -> Unit,
) {
    val density = LocalDensity.current
    val height = LocalWindowInfo.current.containerSize.height
    val minimum = with(density) { (height - height / 3).toDp() }
    val sides = Modifier.windowInsetsPadding(safe.only(WindowInsetsSides.Horizontal))
    var peek by remember { mutableStateOf(78.dp) }
    val scope = rememberCoroutineScope()
    val open = sheet.targetValue == SheetValue.Expanded
    val showing = open || sheet.currentValue == SheetValue.Expanded
    BottomSheetScaffold(
        // Keep the collapsed list out of the translucent system navigation bar.
        modifier = Modifier.windowInsetsPadding(safe.only(WindowInsetsSides.Bottom)).clipToBounds(),
        scaffoldState = rememberBottomSheetScaffoldState(bottomSheetState = sheet),
        containerColor = Color.Transparent,
        sheetContainerColor = if (showing) colors.background else Color.Transparent,
        sheetPeekHeight = peek,
        sheetDragHandle = null,
        sheetShape = RectangleShape,
        sheetShadowElevation = if (showing) 8.dp else 0.dp,
        sheetContent = {
            Box(sides.onSizeChanged { peek = with(density) { it.height.toDp() } }) {
                commands()
            }
            BoxWithConstraints(sides.fillMaxWidth()) {
                // The command row has already taken its share of the expanded sheet.
                val available = (maxHeight - safe.asPaddingValues().calculateTopPadding()).coerceAtLeast(0.dp)
                val minList = (minimum - peek).coerceIn(0.dp, available)
                val maxList = (maxHeight * .82f).coerceIn(minList, available)
                val visible = if (showing) Modifier else Modifier.clearAndSetSemantics {}
                ChapterList(visible.heightIn(min = minList, max = maxList), position, members, chapter)
            }
        },
    ) { padding ->
        Box(Modifier.fillMaxSize()) {
            val detail = Modifier.fillMaxSize().padding(padding)
            body(if (showing) detail.clearAndSetSemantics {} else detail)
            if (showing) Box(Modifier.matchParentSize().background(Color.Black.copy(alpha = .12f))
                .clickable(onClickLabel = "收起章节") { scope.launch { sheet.partialExpand() } })
        }
    }
}

@Composable
private fun ChapterList(modifier: Modifier, position: DetailPosition, members: List<Member>, chapter: @Composable (Member) -> Unit) {
    val list = position.chapters
    // After a rotation inside a chapter, the old offset may no longer show the selected row.
    // Consume the return target once, after measuring the new viewport.
    val restore = modifier.onSizeChanged {
        val book = when (val origin = position.main.origin) {
            is DetailTarget.Cover -> origin.bookId
            is DetailTarget.Read -> origin.bookId
            else -> return@onSizeChanged
        }
        position.main.origin = null
        if (list.layoutInfo.visibleItemsInfo.none { it.key == book }) {
            val index = members.indexOfFirst { it.bookId == book }
            if (index >= 0) list.requestScrollToItem(index)
        }
    }
    LazyColumn(restore, state = list,
        contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)) {
        items(members, key = Member::bookId) { chapter(it) }
    }
}

@Composable
private fun SectionHeading(title: String, tv: Boolean, modifier: Modifier) {
    Row(modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(title, fontSize = 17.sp, fontWeight = FontWeight.Bold)
        if (!tv) HorizontalDivider(Modifier.weight(1f), color = colors.onSurface.copy(alpha = .10f))
    }
}

@Composable
private fun ChapterRow(
    shelf: Shelf, tv: Boolean, series: String, member: Member, coverId: String, offline: Boolean, lastRead: Boolean,
    target: DetailTarget?, focused: () -> Unit, details: () -> Unit, read: () -> Unit,
) {
    val name = member.chapterName(series)
    val number = member.number()
    val label = number.ifEmpty { name.ifEmpty { member.title } }
    val background = if (tv) colors.surfaceVariant else if (lastRead) colors.primaryContainer else colors.surface
    Row(Modifier.fillMaxWidth().background(background, corners).padding(if (tv) 6.dp else 8.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        Cover(shelf, coverId, member.title, offline, tv,
            Modifier.width(48.dp).semantics { contentDescription = "查看${label}详情" }
                .press(tv, target == DetailTarget.Cover(member.bookId), onFocus = focused, action = details))
        Row(Modifier.weight(1f).press(tv, target == DetailTarget.Read(member.bookId), member.readable, focused, action = read)
            .heightIn(min = 64.dp).padding(6.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(label, Modifier.weight(1f), fontWeight = FontWeight.SemiBold, fontSize = 15.sp,
                        lineHeight = 21.sp, maxLines = if (tv) 2 else Int.MAX_VALUE, overflow = TextOverflow.Ellipsis)
                    if (tv) Hint("${pageLabel(listOf(member))} 页")
                }
                if (name.isNotEmpty() && name != label) Text(name, color = colors.onSurfaceVariant, fontSize = 13.sp,
                    lineHeight = 19.sp, maxLines = if (tv) 2 else Int.MAX_VALUE, overflow = TextOverflow.Ellipsis)
            }
            if (!tv) Hint("${pageLabel(listOf(member))} 页")
        }
    }
}

@Composable
private fun ReadingCommands(
    plan: ReadingPlan, tv: Boolean, series: Boolean, offline: Boolean,
    target: DetailTarget?, focused: () -> Unit, read: (DetailTarget, ReadingStart?) -> Unit,
    expanded: Boolean = false, side: Boolean = false, choose: (() -> Unit)? = null,
) {
    val modifier = if (tv) Modifier.padding(vertical = 6.dp) else Modifier
        .fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 10.dp, bottom = 14.dp)
        .wrapContentWidth().then(if (side) Modifier else Modifier.widthIn(max = 480.dp))
        .fillMaxWidth().height(IntrinsicSize.Min)
    Row(modifier, horizontalArrangement = Arrangement.spacedBy(9.dp)) {
        val seen = plan.lastRead != null
        Command(tv, if (seen) "从头阅读" else "开始阅读", "", Modifier.weight(1f), !seen,
            plan.start != null, target == DetailTarget.Start, focused) {
            read(DetailTarget.Start, plan.start)
        }
        if (seen) {
            val next = plan.resume
            val destination = when {
                offline -> "暂时不可读"
                next == null -> "等待更新"
                else -> "第 ${next.page} 页"
            }
            val chapter = if (!offline && series && next != null) next.member.number().ifBlank { next.member.title } else ""
            Command(tv, "继续阅读", destination, Modifier.weight(if (choose == null) 1.6f else 1.4f), true,
                next != null, target == DetailTarget.Resume, focused, chapter) {
                read(DetailTarget.Resume, next)
            }
        }
        if (choose != null) {
            Box(Modifier.width(54.dp).fillMaxHeight().shadow(2.dp, corners)
                .press(false, action = choose).background(colors.primaryContainer), contentAlignment = Alignment.Center) {
                Icon(if (expanded) Icons.Filled.KeyboardArrowDown else Icons.AutoMirrored.Filled.List,
                    contentDescription = if (expanded) "收起章节" else "选章",
                    modifier = Modifier.size(26.dp).rotate(if (expanded && side) -90f else 0f), tint = colors.primary)
            }
        }
    }
}

@Composable
private fun Command(
    tv: Boolean, title: String, subtitle: String, modifier: Modifier,
    primary: Boolean, enabled: Boolean, focus: Boolean, onFocus: () -> Unit, chapter: String = "", action: () -> Unit,
) {
    val active = primary && enabled
    val background = if (active) colors.primary else colors.surfaceVariant
    val foreground = if (active) colors.onPrimary else if (enabled) colors.onSurface else colors.onSurfaceVariant
    val box = if (tv) modifier else modifier.fillMaxHeight().shadow(if (active) 6.dp else 2.dp, corners)
    val button = box.press(tv, focus, enabled, onFocus, if (active) colors.onBackground else colors.primary, action)
        .background(background)
    if (tv) {
        Column(button.heightIn(min = 59.dp).padding(7.dp), verticalArrangement = Arrangement.Center,
            horizontalAlignment = Alignment.CenterHorizontally) {
            Text(title, color = foreground, fontWeight = FontWeight.Bold, fontSize = 15.sp)
            if (subtitle.isNotEmpty()) {
                Text(if (chapter.isEmpty()) subtitle else "$chapter · $subtitle", color = foreground,
                    fontSize = 12.sp, lineHeight = 17.sp, textAlign = TextAlign.Center)
            }
        }
        return
    }
    Column(button.heightIn(min = 54.dp).padding(horizontal = 6.dp, vertical = 5.dp),
        verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (active && subtitle.isEmpty()) BookIcon(foreground)
            Text(title, color = foreground, fontWeight = FontWeight.SemiBold,
                fontSize = if (primary) 16.sp else 15.sp, lineHeight = 22.sp, textAlign = TextAlign.Center)
        }
        if (subtitle.isNotEmpty()) Row {
            val tint = foreground.copy(alpha = .90f)
            if (chapter.isNotEmpty()) {
                Text(chapter, Modifier.weight(1f, fill = false), color = tint, fontSize = 12.sp, lineHeight = 17.sp,
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(" · ", color = tint, fontSize = 12.sp, lineHeight = 17.sp)
            }
            Text(subtitle, color = tint, fontSize = 12.sp, lineHeight = 17.sp, maxLines = 1)
        }
    }
}

@Composable
private fun BookIcon(color: Color) {
    Canvas(Modifier.size(21.dp)) {
        val u = size.width / 24f
        val pages = Path().apply {
            moveTo(12*u, 6*u)
            quadraticTo(7*u, 3*u, 2*u, 5*u)
            lineTo(2*u, 19*u)
            quadraticTo(7*u, 17*u, 12*u, 20*u)
            quadraticTo(17*u, 17*u, 22*u, 19*u)
            lineTo(22*u, 5*u)
            quadraticTo(17*u, 3*u, 12*u, 6*u)
            lineTo(12*u, 20*u)
        }
        drawPath(pages, color, style = Stroke(1.8f * u, join = StrokeJoin.Round))
    }
}
