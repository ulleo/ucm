package com.ulleo.ucm.viewer.shelf

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusDirection
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import com.ulleo.ucm.viewer.PhoneDialogBars
import com.ulleo.ucm.viewer.ViewerFailure
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay

@Composable
internal fun TagSearchBar(
    shelf: Shelf, state: Browse, favorites: TagFavorites, tv: Boolean,
    submit: (ShelfSearch) -> Unit, back: () -> Unit, openMenu: () -> Unit,
    showCategory: Boolean, amount: String?,
) {
    val search = state.search
    val filtered = search != null || state.category != Updates
    var editing by remember(search) { mutableStateOf(false) }
    val selected = search?.singleTag
    val tag = selected?.let { favorites.tags.firstOrNull { it.key == selected.key } ?: selected }
    Surface(Modifier.fillMaxWidth().padding(vertical = 6.dp),
        shape = if (tv) corners else RoundedCornerShape(24.dp), color = colors.surface, shadowElevation = 2.dp) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            if (!tv) Tool(Symbol.Menu, false, action = openMenu)
            else if (search != null) Tool(Symbol.Back, true, action = back)
            Row(Modifier.weight(1f).press(tv) { editing = true }.heightIn(min = 48.dp)
                .padding(horizontal = if (tv) 12.dp else 2.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically) {
                if (search == null && (!filtered || !showCategory)) {
                    Icon(Icons.Filled.Search, "搜索", Modifier.size(20.dp), tint = colors.onSurfaceVariant)
                    Spacer(Modifier.width(6.dp))
                }
                if (search != null && tag == null && search.tags.isNotEmpty()) {
                    CombinedSummary(search)
                } else {
                    if (tag != null) TagIcon(tag)
                    else if (search == null && showCategory) state.category.tag?.let { TagIcon(it) }
                    val label = when {
                        tag != null -> if (tv) "${tag.kind} · ${tag.label}" else tag.label
                        search != null -> search.query
                        showCategory -> state.category.label
                        else -> "搜索作品名或标签"
                    }
                    Text(label, Modifier.weight(1f, fill = false), color = if (filtered) colors.onSurface else colors.onSurfaceVariant,
                        maxLines = if (!tv && search != null) 2 else 1, overflow = TextOverflow.Ellipsis)
                    if (amount != null) Hint(amount, Modifier.padding(start = 8.dp))
                }
            }
            if (!tv && filtered) {
                IconButton(onClick = back) {
                    Icon(Icons.Filled.Clear, "清除筛选", Modifier.size(20.dp), tint = colors.onSurfaceVariant)
                }
            }
            if (tag != null) {
                val saved = tag in favorites
                Box(Modifier.size(48.dp).press(tv) {
                    favorites.toggle(tag)
                }, contentAlignment = Alignment.Center) {
                    Icon(if (saved) Icons.Filled.Check else Icons.Filled.Add,
                        (if (saved) "取消收藏标签" else "收藏标签") + tag.label, tint = colors.primary)
                }
            }
        }
    }
    if (editing) SearchInput(shelf, tv, search, { editing = false }) {
        editing = false
        favorites.refresh(it.tags)
        submit(it)
    }
}

@Composable
private fun CombinedSummary(search: ShelfSearch) {
    val labels = remember(search) { TagLabels(search.tags) }
    val terms = buildList {
        if (search.query.isNotEmpty()) add(search.query to null)
        search.tags.forEach { add(labels[it] to it) }
    }
    Row(Modifier.fillMaxWidth().semantics {
        contentDescription = terms.joinToString(" · ") { it.first }
    }, verticalAlignment = Alignment.CenterVertically) {
        // Keep both the query and one tag legible. The full set is editable
        // in the dialog, even when there are many filters on a small phone.
        terms.take(2).forEachIndexed { i, (name, tag) ->
            if (i != 0) Text(" · ")
            Row(Modifier.weight(1f, fill = false), verticalAlignment = Alignment.CenterVertically) {
                if (tag != null) TagIcon(tag)
                Text(name, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
        if (terms.size > 2) Hint(" 等${terms.size}项")
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun SearchInput(
    shelf: Shelf, tv: Boolean, initial: ShelfSearch?, dismiss: () -> Unit, submit: (ShelfSearch) -> Unit,
) {
    var text by remember { mutableStateOf(initial?.query.orEmpty()) }
    var selected by remember { mutableStateOf(initial?.tags.orEmpty()) }
    val focus = remember { FocusRequester() }
    val query = text.trim()
    var tags by remember(query) { mutableStateOf(emptyList<ShelfTag>()) }
    var hint by remember(query) { mutableStateOf("") }
    LaunchedEffect(query) {
        if (query.isEmpty()) return@LaunchedEffect
        delay(250)
        try {
            tags = shelf.suggestions(query).distinctBy(ShelfTag::key)
            if (tags.isEmpty()) hint = "没有匹配的标签"
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            hint = if (e is ViewerFailure && e.code == "unavailable") "请更新电脑端 UCM 后再搜索标签"
                else "暂时无法获取标签"
        }
    }
    fun applySearch() {
        if (query.isNotEmpty() || selected.isNotEmpty()) submit(ShelfSearch(query, selected))
    }
    val candidates = remember(tags, selected) {
        val keys = selected.map { it.key }.toSet()
        tags.filterNot { it.key in keys }
    }
    Dialog(onDismissRequest = dismiss, properties = DialogProperties(
        usePlatformDefaultWidth = false, decorFitsSystemWindows = false,
    )) {
        // The dialog scrim also darkens the area behind the status bar in day mode.
        if (!tv) PhoneDialogBars(darkBackground = true)
        val keyboard = LocalSoftwareKeyboardController.current
        val manager = LocalFocusManager.current
        val exit = remember { FocusRequester() }
        val input = LocalInputModeManager.current
        fun leaveField() {
            keyboard?.hide()
            input.requestInputMode(InputMode.Keyboard)
            if ((query.isEmpty() && selected.isEmpty()) || !manager.moveFocus(FocusDirection.Down)) {
                exit.requestFocus()
            }
        }
        if (tv) BackHandler(WindowInsets.isImeVisible) { leaveField() }
        // Back on a button nested inside TextField would otherwise move
        // focus to its parent editor and reopen the keyboard.
        val button = if (!tv) Modifier else Modifier.onPreviewKeyEvent {
            if (it.key != Key.Back) return@onPreviewKeyEvent false
            if (it.type == KeyEventType.KeyUp) dismiss()
            true
        }
        val list = rememberLazyListState()
        LaunchedEffect(Unit) { focus.requestFocus() }
        LaunchedEffect(query, selected) { list.scrollToItem(0) }
        Box(Modifier.fillMaxSize().systemBarsPadding().imePadding().padding(horizontal = 10.dp, vertical = 6.dp),
            contentAlignment = if (tv) Alignment.Center else Alignment.TopCenter) {
            Box(Modifier.matchParentSize().pointerInput(Unit) { detectTapGestures { dismiss() } })
            Surface(Modifier.widthIn(max = if (tv) 480.dp else 560.dp).fillMaxWidth(),
                shape = RoundedCornerShape(18.dp), color = colors.surface) {
                Column {
                    // Single-line editors can consume D-pad Down even when the IME is closed.
                    val navigation = if (!tv) Modifier else Modifier.onPreviewKeyEvent {
                        if (it.key != Key.DirectionDown) return@onPreviewKeyEvent false
                        if (it.type == KeyEventType.KeyDown && it.nativeKeyEvent.repeatCount == 0) leaveField()
                        true
                    }
                    TextField(text, { text = it }, Modifier.fillMaxWidth().then(navigation).focusRequester(focus),
                        placeholder = { Text("搜索作品名或标签") }, singleLine = true,
                        colors = if (tv) TextFieldDefaults.colors(focusedIndicatorColor = tvFocusColor)
                            else TextFieldDefaults.colors(),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                        keyboardActions = KeyboardActions(onSearch = {
                            if (tv && query.isEmpty() && selected.isEmpty()) leaveField() else applySearch()
                        }),
                        leadingIcon = {
                            if (tv) {
                                Box(button.size(48.dp).focusRequester(exit).press(true, action = dismiss),
                                    contentAlignment = Alignment.Center) {
                                    Icon(Icons.AutoMirrored.Filled.ArrowBack, "退出搜索")
                                }
                            } else IconButton(onClick = dismiss) {
                                Icon(Icons.AutoMirrored.Filled.ArrowBack, "退出搜索")
                            }
                        },
                        trailingIcon = {
                            if (text.isNotEmpty()) IconButton(modifier = button.tvFocusFrame(tv), onClick = { text = ""; focus.requestFocus() }) {
                                Icon(Icons.Filled.Clear, "清空搜索")
                            }
                        })
                    val labels = remember(tags, selected) { TagLabels(tags + selected) }
                    LazyColumn(Modifier.heightIn(max = 456.dp), state = list) {
                        if (selected.isNotEmpty()) item {
                            SelectedTags(selected, tv) { remove ->
                                selected = selected.filterNot { it.key == remove.key }
                                focus.requestFocus()
                            }
                        }
                        if (query.isNotEmpty() || selected.isNotEmpty()) item {
                            SearchAction(query, selected.size, tv, ::applySearch)
                        }
                        if (candidates.isEmpty()) item {
                            val tip = when {
                                query.isEmpty() && selected.isEmpty() -> "输入文字查标题和标签，点标签搜索，点 ＋ 组合多个标签。"
                                query.isEmpty() -> "可继续输入文字或添加标签，系列内各章合并匹配。"
                                hint.isNotEmpty() -> hint
                                tags.isNotEmpty() -> "匹配的标签已选中"
                                else -> "正在查找标签…"
                            }
                            Hint(tip, Modifier.padding(horizontal = 16.dp, vertical = 12.dp))
                        }
                        items(candidates, key = { it.key }) { tag ->
                            TagSuggestion(tag, labels[tag], tv,
                                choose = { submit(ShelfSearch(selected = selected + tag)) },
                                include = {
                                    selected = selected + tag
                                    text = ""
                                    focus.requestFocus()
                                    if (!tv) keyboard?.show()
                                })
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SearchAction(query: String, count: Int, tv: Boolean, apply: () -> Unit) {
    Row(Modifier.fillMaxWidth().press(tv, action = apply).heightIn(min = 48.dp).padding(horizontal = 16.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Icon(Icons.Filled.Search, null, tint = colors.primary)
        val action = when {
            query.isEmpty() -> "搜索包含全部 $count 个标签的作品"
            count == 0 -> "搜索「$query」"
            else -> "在已选标签中搜索「$query」"
        }
        Text(action, Modifier.padding(start = 8.dp), color = colors.primary,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun TagSuggestion(tag: ShelfTag, name: String, tv: Boolean, choose: () -> Unit, include: () -> Unit) {
    HorizontalDivider(Modifier.padding(horizontal = 12.dp))
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Row(Modifier.weight(1f).press(tv, action = choose).heightIn(min = 48.dp)
            .padding(start = 16.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
            verticalAlignment = Alignment.CenterVertically) {
            TagIcon(tag)
            Column {
                val raw = tag.key.name.trim()
                val prefix = if (tag.namespace.isBlank()) "" else "${tag.namespace}:"
                Text(prefix + raw.ifEmpty { tag.label })
                val extra = if (tag.key.nameHash.isEmpty()) "" else " · 原名带图"
                val translation = if (raw.isEmpty() || raw == tag.label) tag.kind else "${tag.kind} · ${tag.label}"
                Hint(translation + extra)
            }
        }
        Box(Modifier.size(48.dp).press(tv, action = include), contentAlignment = Alignment.Center) {
            Icon(Icons.Filled.Add, "加入筛选${tag.kind} · $name", tint = colors.primary)
        }
    }
}

@Composable
private fun SelectedTags(tags: List<ShelfTag>, tv: Boolean, remove: (ShelfTag) -> Unit) {
    val labels = remember(tags) { TagLabels(tags) }
    val list = rememberLazyListState()
    LaunchedEffect(tags.size) { list.scrollToItem(tags.lastIndex) }
    LazyRow(Modifier.fillMaxWidth().padding(top = 4.dp), state = list,
        contentPadding = PaddingValues(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        items(tags, key = { it.key }) { tag ->
            val name = "${tag.kind} · ${labels[tag]}"
            Row(Modifier.press(tv) { remove(tag) }.heightIn(min = 48.dp)
                .background(colors.primaryContainer, corners).padding(horizontal = 10.dp),
                verticalAlignment = Alignment.CenterVertically) {
                TagIcon(tag)
                Text(name, Modifier.widthIn(max = 180.dp), color = colors.onPrimaryContainer,
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                Spacer(Modifier.width(6.dp))
                Icon(Icons.Filled.Clear, "移除筛选$name", Modifier.size(18.dp), tint = colors.onPrimaryContainer)
            }
        }
    }
}
