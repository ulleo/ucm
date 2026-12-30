package com.ulleo.ucm.viewer.shelf

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.tween
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.twotone.Star
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.AbsoluteAlignment
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.zIndex
import com.ulleo.ucm.viewer.LocalPhoneNight
import com.ulleo.ucm.viewer.PhoneDialogBars
import com.ulleo.ucm.viewer.R
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.roundToInt

private enum class Drawer { Closed, Categories, Tags }

@Composable
internal fun ShelfDrawers(
    state: Browse, tv: Boolean, hasUpdate: Boolean,
    choose: (Group) -> Unit, settings: () -> Unit, favorites: TagFavorites, selectedTag: ShelfTag?, chooseTag: (ShelfTag) -> Unit,
    toggleNightMode: () -> Unit, random: (() -> Unit)?,
    content: @Composable (open: () -> Unit, openTags: () -> Unit) -> Unit,
) {
    var managing by remember { mutableStateOf(false) }
    val panel: @Composable (Drawer, Boolean, () -> Unit) -> Unit = { side, visible, close ->
        if (side == Drawer.Categories) {
            Categories(state, tv, visible, hasUpdate, favorites, selectedTag, toggleNightMode, random,
                close, { group ->
                    close()
                    if (group.kind == "pinned" && group.tag != null) chooseTag(group.tag) else choose(group)
                }, { close(); settings() })
        } else if (visible) {
            TagDrawer(favorites, selectedTag, tv, managing, { managing = it }, close) {
                close()
                chooseTag(it)
            }
        }
    }
    if (tv) {
        var menu by remember { mutableStateOf(Drawer.Closed) }
        val close = { managing = false; menu = Drawer.Closed }
        content({ menu = Drawer.Categories }, { menu = Drawer.Tags })
        if (menu != Drawer.Closed) Dialog(
            { if (managing) managing = false else close() }, properties = DialogProperties(usePlatformDefaultWidth = false),
        ) {
            val left = menu == Drawer.Categories
            Box(Modifier.fillMaxSize()) {
                Spacer(Modifier.matchParentSize().pointerInput(Unit) { detectTapGestures { close() } })
                Box(Modifier.align(if (left) AbsoluteAlignment.CenterLeft else AbsoluteAlignment.CenterRight)
                    .width(290.dp).fillMaxHeight().background(colors.surface)) {
                    panel(menu, true, close)
                }
            }
        }
        return
    }
    // A single horizontal gesture controls both sides. When a drawer is
    // open, a long swipe to close it cannot overshoot into the other one.
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val width = minOf(maxWidth * .88f, 336.dp)
        val px = with(LocalDensity.current) { width.roundToPx().toFloat() }
        val drawer = remember { AnchoredDraggableState(Drawer.Closed) }
        val settled = drawer.settledValue
        val anchors = remember(px, settled) {
            DraggableAnchors {
                if (settled != Drawer.Categories) Drawer.Tags at -px
                Drawer.Closed at 0f
                if (settled != Drawer.Tags) Drawer.Categories at px
            }
        }
        SideEffect { drawer.updateAnchors(anchors, settled) }
        val scope = rememberCoroutineScope()
        fun show(side: Drawer) {
            scope.launch { drawer.animateTo(side, tween(220)) }
        }
        // Remove the scrim as soon as the final visible pixel disappears.
        val visible by remember(drawer) {
            derivedStateOf {
                when {
                    drawer.offset >= .5f -> Drawer.Categories
                    drawer.offset <= -.5f -> Drawer.Tags
                    else -> Drawer.Closed
                }
            }
        }
        val open = visible != Drawer.Closed
        val focus = LocalFocusManager.current
        LaunchedEffect(visible) {
            if (open) focus.clearFocus()
            if (visible != Drawer.Tags) managing = false
        }
        Box(Modifier.fillMaxSize().anchoredDraggable(drawer, reverseDirection = false,
            orientation = Orientation.Horizontal)) {
            Box(if (open) Modifier.clearAndSetSemantics {} else Modifier) {
                content({ show(Drawer.Categories) }, { show(Drawer.Tags) })
            }
            BackHandler(open) { if (managing) managing = false else show(Drawer.Closed) }
            if (open) {
                val shade = DrawerDefaults.scrimColor
                Spacer(Modifier.matchParentSize().drawBehind {
                    drawRect(shade, alpha = abs(drawer.requireOffset()) / px)
                }.semantics { contentDescription = "关闭侧栏" }.clickable { show(Drawer.Closed) })
            }
            for (side in listOf(Drawer.Categories, Drawer.Tags)) {
                val left = side == Drawer.Categories
                val shown = side == visible
                // Premeasure the category list, but never place
                // hidden content or expose it to taps and screen readers.
                val hidden = if (shown) Modifier else Modifier.clearAndSetSemantics {}
                ModalDrawerSheet(Modifier.align(if (left) AbsoluteAlignment.CenterLeft else AbsoluteAlignment.CenterRight)
                    .width(width).absoluteOffset {
                        IntOffset((drawer.requireOffset() + if (left) -px else px).roundToInt(), 0)
                    }.then(hidden), drawerShape = RectangleShape,
                    drawerContainerColor = colors.surface, windowInsets = WindowInsets.systemBars) {
                    Box(Modifier.layout { measurable, constraints ->
                        val size = measurable.measure(constraints)
                        layout(size.width, size.height) { if (shown) size.place(0, 0) }
                    }) {
                        panel(side, shown) { show(Drawer.Closed) }
                    }
                }
            }
        }
    }
}

@Composable
private fun Categories(
    state: Browse, tv: Boolean, visible: Boolean, hasUpdate: Boolean,
    favorites: TagFavorites, selectedTag: ShelfTag?,
    toggleNightMode: () -> Unit, random: (() -> Unit)?,
    close: () -> Unit, choose: (Group) -> Unit, settings: () -> Unit,
) {
    var searching by remember(visible) { mutableStateOf(false) }
    var showPins by remember(visible) { mutableStateOf(false) }
    var query by remember { mutableStateOf("") }
    val all = state.catalog?.groups.orEmpty()
    val shortcuts = favorites.shortcuts
    val labels = remember(shortcuts) { TagLabels(shortcuts) }
    val groups = remember(all, query, shortcuts) { state.categories(query, shortcuts) }
    val pins = remember(groups) { groups.filter { it.kind == "pinned" } }
    val activePin = pins.firstOrNull { it.tag?.key == selectedTag?.key }
    val activeID = activePin?.groupId ?: state.category.groupId
    val initial = remember(all, activeID) { all.indexOfFirst { it.groupId == activeID }.coerceAtLeast(0) }
    val list = rememberLazyListState(initialFirstVisibleItemIndex = initial)
    var restore by remember { mutableStateOf(tv) }
    val focus = LocalFocusManager.current
    var editing by remember { mutableStateOf(false) }
    LaunchedEffect(visible, activeID, all, shortcuts) {
        if (!visible) {
            if (editing) focus.clearFocus()
            query = ""
            list.requestScrollToItem(initial)
        }
    }
    fun search(value: String) {
        query = value
        list.requestScrollToItem(0)
    }
    val exitRight = Modifier.onPreviewKeyEvent {
        if (it.type == KeyEventType.KeyDown && it.key == Key.DirectionRight) { close(); true } else false
    }
    val row: @Composable (Group) -> Unit = { group ->
        val active = group.groupId == activeID
        val tag = group.tag
        val name = if (group.kind == "pinned" && tag != null) labels[tag] else group.label
        val star: @Composable () -> Unit = {
            if (tag != null && group.kind == "folder") {
                val saved = tag in favorites
                Box(Modifier.size(48.dp).press(tv) { favorites.toggle(tag) },
                    contentAlignment = Alignment.Center) {
                    Icon(if (saved) Icons.Filled.Star else Icons.TwoTone.Star,
                        (if (saved) "取消收藏" else "收藏") + name,
                        modifier = Modifier.size(if (tv) 24.dp else 21.dp),
                        tint = if (saved) colors.primary else colors.onSurfaceVariant)
                }
            }
        }
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            // Keep Right on the TV group name available to close the drawer.
            if (tv) star()
            val label = Modifier.weight(1f).then(exitRight)
                .press(tv, active && restore, onFocus = { restore = false }) {
                    searching = false
                    showPins = false
                    choose(group)
                }
            val highlight = if (tv) colors.surfaceVariant else colors.primaryContainer
            Box(label.background(if (active) highlight else Color.Transparent)
                .heightIn(min = if (tv) 0.dp else 48.dp)
                .padding(horizontal = 14.dp, vertical = if (tv) 13.dp else 8.dp)
                .semantics { selected = active }, contentAlignment = Alignment.CenterStart) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (visible && tag != null) TagIcon(tag)
                    val fixedPin = group.kind == "pinned" && !searching && !showPins && query.isBlank()
                    Text(name, Modifier.weight(1f), fontWeight = if (active) FontWeight.Bold else FontWeight.Medium,
                        maxLines = if (fixedPin) 1 else Int.MAX_VALUE, overflow = TextOverflow.Ellipsis,
                        color = if (active) colors.primary else colors.onSurface)
                    if (tag != null) {
                        if (fixedPin) Text(tag.kind, Modifier.widthIn(max = 96.dp).padding(start = 4.dp),
                            fontSize = 13.sp, color = colors.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        else Hint(tag.kind, Modifier.padding(start = 4.dp))
                    }
                }
            }
            if (!tv) star()
        }
    }
    if (searching && visible && !tv) {
        GroupSearch(state, shortcuts, { searching = false }, row)
    }
    if (showPins && visible) {
        Dialog(onDismissRequest = { showPins = false }) {
            Surface(shape = corners, color = colors.surface) {
                LazyColumn(contentPadding = PaddingValues(12.dp)) {
                    items(pins, key = Group::groupId) { row(it) }
                }
            }
        }
    }
    BoxWithConstraints(Modifier.fillMaxSize().imePadding().onPreviewKeyEvent {
        if (it.type == KeyEventType.KeyDown && it.key == Key.Menu) { close(); true } else false
    }) {
        val showTitle = maxHeight >= 480.dp
        val compact = maxHeight < 360.dp
        Column(Modifier.fillMaxSize().padding(horizontal = 14.dp, vertical = if (tv) 14.dp else 8.dp)) {
            if (showTitle) Row(Modifier.heightIn(min = 52.dp).padding(start = 10.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(if (tv) 33.dp else 28.dp))
                Text("ucm Viewer", Modifier.padding(start = 10.dp), fontWeight = FontWeight.Bold,
                    fontSize = if (tv) 20.sp else 17.sp)
            }
            if (tv) OutlinedTextField(query, ::search, Modifier.fillMaxWidth().onFocusChanged { editing = it.isFocused },
                singleLine = true, shape = corners, placeholder = { Text("搜索分组") },
                leadingIcon = { Icon(Icons.Filled.Search, null, Modifier.size(24.dp)) },
                trailingIcon = if (query.isEmpty()) null else ({
                    IconButton(onClick = { search("") }) { Icon(Icons.Filled.Clear, "清空搜索") }
                }),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { focus.clearFocus() }))
            if (query.isBlank()) {
                if (compact) {
                    Row {
                        Box(Modifier.weight(1f)) { row(Updates) }
                        Box(Modifier.weight(1f)) { row(Recent) }
                    }
                } else {
                    row(Updates)
                    row(Recent)
                }
                Box(Modifier.fillMaxWidth().then(exitRight).press(tv, enabled = random != null) {
                    close()
                    random?.invoke()
                }.heightIn(min = 48.dp).padding(horizontal = 14.dp), contentAlignment = Alignment.CenterStart) {
                    Text("随便看看", fontWeight = FontWeight.Medium,
                        color = if (random == null) colors.onSurface.copy(alpha = .38f) else colors.onSurface)
                }
            }
            BoxWithConstraints(Modifier.fillMaxWidth().weight(1f)) {
                val pinHeight = with(LocalDensity.current) { 24.sp.toDp() } + if (tv) 26.dp else 16.dp
                // Reserve both headings and two folder rows before laying out pinned tags.
                val foldPins = pins.isNotEmpty() && maxHeight < 100.dp + maxOf(48.dp, pinHeight) * (pins.size + 2)
                Column {
                    if (query.isBlank()) {
                        if (pins.isNotEmpty() && !foldPins) {
                            GroupHeading("固定标签")
                            for (pin in pins) key(pin.groupId) { row(pin) }
                        }
                        HorizontalDivider(color = colors.outlineVariant)
                        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(start = 14.dp),
                            verticalAlignment = Alignment.CenterVertically) {
                            Hint("书库分组", Modifier.weight(1f))
                            if (foldPins) {
                                Row(Modifier.then(exitRight).press(tv, activePin != null && restore,
                                    onFocus = { restore = false }) { showPins = true }
                                    .heightIn(min = 48.dp).padding(horizontal = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically) {
                                    Text("固定标签", color = colors.primary, fontSize = 14.sp)
                                    Icon(Icons.Filled.KeyboardArrowDown, null, tint = colors.primary)
                                }
                            }
                            if (!tv) IconButton(onClick = { searching = true }) {
                                Icon(Icons.Filled.Search, "搜索分组", Modifier.size(21.dp), tint = colors.primary)
                            }
                        }
                    }
                    val entries = if (query.isBlank()) all else groups
                    // A partially scrolled row must not clip the search button's accessibility bounds.
                    LazyColumn(Modifier.weight(1f).zIndex(-1f), state = list) {
                        if (query.isNotBlank() && entries.isEmpty()) item { Hint("没有匹配的分组", Modifier.padding(14.dp)) }
                        items(entries, key = Group::groupId) { group ->
                            if (query.isNotBlank() && pins.isNotEmpty()) {
                                if (group == pins.first()) GroupHeading("固定标签")
                                if (group == entries.getOrNull(pins.size)) GroupHeading("书库分组")
                            }
                            row(group)
                        }
                    }
                }
            }
            HorizontalDivider(color = colors.onSurface.copy(alpha = .12f))
            val update = if (hasUpdate) Modifier.semantics { stateDescription = "有新版本" } else Modifier
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Row(Modifier.weight(1f).then(exitRight).press(tv, action = settings).then(update)
                    .heightIn(min = if (tv) 0.dp else 52.dp).padding(horizontal = 14.dp, vertical = if (tv) 14.dp else 8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    if (!tv) Icon(Icons.Filled.Settings, null, Modifier.size(20.dp), tint = colors.primary)
                    Text("设置", color = colors.primary)
                    if (hasUpdate) Spacer(Modifier.size(8.dp).background(colors.primary, CircleShape))
                }
                if (!tv) NightModeButton(toggleNightMode)
            }
        }
    }
}

@Composable
private fun GroupHeading(text: String) {
    HorizontalDivider(Modifier.padding(vertical = 10.dp), color = colors.onSurface.copy(alpha = .12f))
    Hint(text, Modifier.padding(start = 14.dp, bottom = 8.dp))
}

@Composable
private fun GroupSearch(
    state: Browse, shortcuts: List<ShelfTag>, dismiss: () -> Unit, row: @Composable (Group) -> Unit,
) {
    var query by remember { mutableStateOf("") }
    val results = remember(state.catalog, shortcuts, query) {
        state.categories(query, shortcuts).filterNot { it == Updates || it == Recent }
    }
    val list = rememberLazyListState()
    fun search(value: String) {
        query = value
        list.requestScrollToItem(0)
    }
    Dialog(onDismissRequest = dismiss, properties = DialogProperties(
        usePlatformDefaultWidth = false, decorFitsSystemWindows = false,
    )) {
        PhoneDialogBars(darkBackground = true)
        val input = remember { FocusRequester() }
        val focus = LocalFocusManager.current
        LaunchedEffect(Unit) { input.requestFocus() }
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
            Spacer(Modifier.matchParentSize().pointerInput(Unit) { detectTapGestures { dismiss() } })
            Surface(Modifier.safeDrawingPadding().padding(horizontal = 12.dp, vertical = 8.dp)
                .widthIn(max = 520.dp).fillMaxWidth(), shape = RoundedCornerShape(18.dp), color = colors.surface) {
                Column {
                    TextField(query, ::search, Modifier.fillMaxWidth().focusRequester(input),
                        singleLine = true, placeholder = { Text("搜索分组") },
                        leadingIcon = {
                            IconButton(onClick = dismiss) {
                                Icon(Icons.AutoMirrored.Filled.ArrowBack, "关闭分组搜索")
                            }
                        },
                        trailingIcon = if (query.isEmpty()) null else ({
                            IconButton(onClick = { search(""); input.requestFocus() }) {
                                Icon(Icons.Filled.Clear, "清空搜索")
                            }
                        }),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                        keyboardActions = KeyboardActions(onSearch = { focus.clearFocus() }))
                    val firstPin = results.firstOrNull { it.kind == "pinned" }
                    val firstGroup = results.firstOrNull { it.kind != "pinned" }
                    LazyColumn(Modifier.fillMaxWidth().heightIn(max = 456.dp), state = list,
                        contentPadding = PaddingValues(8.dp)) {
                        if (results.isEmpty()) item { Hint("没有匹配的分组", Modifier.padding(16.dp)) }
                        items(results, key = Group::groupId) { group ->
                            if (group == firstPin) Hint("固定标签", Modifier.padding(14.dp, 8.dp))
                            if (firstPin != null && group == firstGroup) GroupHeading("书库分组")
                            row(group)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun NightModeButton(toggle: () -> Unit) {
    val nightMode = LocalPhoneNight.current
    val label = if (nightMode) "切换到日间模式" else "切换到夜间模式"
    val tint = colors.primary
    val container = colors.primaryContainer
    IconButton(onClick = toggle, modifier = Modifier.size(48.dp).semantics { contentDescription = label }) {
        Canvas(Modifier.size(36.dp)) {
            val u = size.width / 36f
            drawCircle(container)
            if (nightMode) {
                drawCircle(tint, 4.75f * u)
                repeat(8) {
                    rotate(it * 45f) {
                        drawLine(tint, center - Offset(0f, 7.5f * u), center - Offset(0f, 10f * u), 2f * u, StrokeCap.Round)
                    }
                }
            } else {
                drawCircle(tint, 9.5f * u)
                drawCircle(container, 8.5f * u, center + Offset(4f * u, -4f * u))
            }
        }
    }
}

@Composable
internal fun ConfirmRemoval(name: String, tv: Boolean, keep: () -> Unit, tag: ShelfTag? = null, remove: () -> Unit) {
    val message: @Composable () -> Unit = {
        Row(Modifier.verticalScroll(rememberScrollState()), verticalAlignment = Alignment.CenterVertically) {
            if (tag != null) TagIcon(tag)
            Text("取消收藏「$name」？", style = MaterialTheme.typography.titleLarge, color = colors.onSurface)
        }
    }
    AlertDialog(
        onDismissRequest = keep,
        containerColor = colors.surface,
        title = if (tv) message else null,
        text = if (tv) null else message,
        dismissButton = {
            val focus = remember { FocusRequester() }
            val input = LocalInputModeManager.current
            LaunchedEffect(Unit) {
                if (tv) input.requestInputMode(InputMode.Keyboard)
                withFrameNanos { }
                focus.requestFocus()
            }
            TextButton(onClick = keep, modifier = Modifier.focusRequester(focus)) { Text("保留") }
        },
        confirmButton = { TextButton(onClick = remove) { Text("取消收藏") } },
    )
}
