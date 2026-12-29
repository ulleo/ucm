package com.ulleo.ucm.viewer.shelf

import android.content.SharedPreferences
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.twotone.Star
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.input.key.*
import androidx.compose.ui.layout.layout
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.edit
import com.ulleo.ucm.viewer.R
import com.ulleo.ucm.viewer.ViewerRemote
import kotlinx.coroutines.launch

@Composable
internal fun CategoryDrawer(
    state: Browse, tv: Boolean, remote: ViewerRemote, device: SharedPreferences, hasUpdate: Boolean,
    choose: (Group) -> Unit, settings: () -> Unit, content: @Composable (open: () -> Unit) -> Unit,
) {
    val key = remember(remote) { "favorites-" + remote.shelfId() }
    var favorites by remember(key) { mutableStateOf(device.getStringSet(key, null).orEmpty()) }
    val panel: @Composable (visible: Boolean, close: () -> Unit) -> Unit = { visible, close ->
        Categories(state, tv, visible, hasUpdate, favorites, { id ->
            favorites = if (id in favorites) favorites - id else favorites + id
            device.edit { putStringSet(key, favorites) }
        }, close, { close(); choose(it) }, { close(); settings() })
    }
    val shape = RoundedCornerShape(topEnd = 18.dp, bottomEnd = 18.dp)
    if (tv) {
        var menu by remember { mutableStateOf(false) }
        content { menu = true }
        if (menu) Dialog({ menu = false }, properties = DialogProperties(usePlatformDefaultWidth = false)) {
            Box(Modifier.fillMaxSize()) {
                Spacer(Modifier.matchParentSize().clickable { menu = false })
                Box(Modifier.width(290.dp).fillMaxHeight().background(colors.surface, shape)) {
                    panel(true) { menu = false }
                }
            }
        }
    } else {
        val drawer = rememberDrawerState(DrawerValue.Closed)
        val scope = rememberCoroutineScope()
        var width by remember { mutableIntStateOf(0) }
        // Measure the search field and list before a drag. A closed drawer
        // doesn't place them, so they can't take focus or receive touches.
        val visible by remember(drawer) {
            derivedStateOf { drawer.isOpen || drawer.currentOffset > -width.toFloat() }
        }
        // A spring can keep the modal scrim above the shelf after the last
        // visible pixel has gone. Finish only that invisible closing tail.
        LaunchedEffect(drawer) {
            snapshotFlow {
                width > 0 && drawer.isAnimationRunning && drawer.targetValue == DrawerValue.Closed &&
                    drawer.currentOffset <= -width + .5f
            }.collect { hidden -> if (hidden) drawer.snapTo(DrawerValue.Closed) }
        }
        ModalNavigationDrawer(drawerState = drawer, drawerContent = {
            ModalDrawerSheet(drawer, Modifier.widthIn(max = 336.dp).fillMaxWidth(.88f)
                .onSizeChanged { width = it.width }, drawerShape = shape, drawerContainerColor = colors.surface) {
                val hidden = if (visible) Modifier else Modifier.clearAndSetSemantics {}
                Box(hidden.layout { measurable, constraints ->
                    val panelSize = measurable.measure(constraints)
                    layout(panelSize.width, panelSize.height) {
                        if (visible) panelSize.place(0, 0)
                    }
                }) {
                    panel(visible) { scope.launch { drawer.close() } }
                }
            }
        }) {
            content { scope.launch { drawer.open() } }
        }
    }
}

@Composable
private fun Categories(
    state: Browse, tv: Boolean, visible: Boolean, hasUpdate: Boolean,
    favorites: Set<String>, toggle: (String) -> Unit,
    close: () -> Unit, choose: (Group) -> Unit, settings: () -> Unit,
) {
    var query by remember { mutableStateOf("") }
    var removing by remember { mutableStateOf<Group?>(null) }
    val groups = remember(state.catalog?.groups, query, favorites) { state.categories(query, favorites) }
    fun initial(entries: List<Group>) = (entries.indexOfFirst { it.groupId == state.category.groupId } - 3).coerceAtLeast(0)
    val list = rememberLazyListState(initialFirstVisibleItemIndex = remember { initial(groups) })
    var restore by remember { mutableStateOf(tv) }
    val focus = LocalFocusManager.current
    var editing by remember { mutableStateOf(false) }
    LaunchedEffect(visible, state.category, state.catalog?.groups) {
        if (!visible) {
            if (editing) focus.clearFocus()
            removing = null
            query = ""
            list.requestScrollToItem(initial(state.categories("", favorites)))
        }
    }
    fun search(value: String) {
        query = value
        list.requestScrollToItem(0)
    }
    val exitRight = Modifier.onPreviewKeyEvent {
        if (it.type == KeyEventType.KeyDown && it.key == Key.DirectionRight) { close(); true } else false
    }
    BoxWithConstraints(Modifier.fillMaxSize().imePadding().onPreviewKeyEvent {
        if (it.type == KeyEventType.KeyDown && it.key == Key.Menu) { close(); true } else false
    }) {
        val showTitle = maxHeight >= 480.dp
        Column(Modifier.fillMaxSize().padding(horizontal = 14.dp, vertical = if (tv) 14.dp else 8.dp)) {
            if (showTitle) Row(Modifier.heightIn(min = 52.dp).padding(start = 10.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(if (tv) 33.dp else 28.dp))
                Text("ucm Viewer", Modifier.padding(start = 10.dp), fontWeight = FontWeight.Bold,
                    fontSize = if (tv) 20.sp else 17.sp)
            }
            OutlinedTextField(query, ::search, Modifier.fillMaxWidth().onFocusChanged { editing = it.isFocused },
                singleLine = true, shape = corners,
                colors = if (tv) OutlinedTextFieldDefaults.colors() else OutlinedTextFieldDefaults.colors(
                    unfocusedContainerColor = colors.background, unfocusedBorderColor = colors.outlineVariant),
                placeholder = { Text("搜索分组") },
                leadingIcon = { Icon(Icons.Filled.Search, null, Modifier.size(if (tv) 24.dp else 20.dp)) },
                trailingIcon = if (query.isEmpty()) null else ({
                    IconButton(onClick = { search("") }) { Icon(Icons.Filled.Clear, "清空搜索") }
                }),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { focus.clearFocus() }))
            val firstOther = groups.firstOrNull { it.kind.isNotEmpty() && it.groupId !in favorites }
            LazyColumn(Modifier.weight(1f), state = list, contentPadding = PaddingValues(vertical = 8.dp)) {
                if (groups.isEmpty()) item { Hint("没有匹配的分组", Modifier.padding(14.dp)) }
                items(groups, key = Group::groupId) { group ->
                    if (query.isBlank() && group == firstOther) {
                        HorizontalDivider(Modifier.padding(vertical = 10.dp), color = colors.onSurface.copy(alpha = .12f))
                        Hint("书库分组", Modifier.padding(start = 14.dp, bottom = 8.dp))
                    }
                    val active = group.groupId == state.category.groupId
                    val star: @Composable () -> Unit = {
                        if (group.kind.isNotEmpty()) {
                            val pinned = group.groupId in favorites
                            Box(Modifier.size(48.dp).press(tv) {
                                if (pinned) removing = group else toggle(group.groupId)
                            }, contentAlignment = Alignment.Center) {
                                Icon(if (pinned) Icons.Filled.Star else Icons.TwoTone.Star,
                                    (if (pinned) "取消收藏" else "收藏") + group.name,
                                    modifier = Modifier.size(if (tv) 24.dp else 21.dp),
                                    tint = if (pinned) colors.primary else colors.onSurfaceVariant)
                            }
                        }
                    }
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        // Keep Right on the TV group name available to close the drawer.
                        if (tv) star()
                        val label = Modifier.weight(1f).then(exitRight)
                            .press(tv, active && restore, onFocus = { restore = false }) { choose(group) }
                        val highlight = if (tv) colors.surfaceVariant else colors.primaryContainer
                        Box(label.background(if (active) highlight else Color.Transparent)
                            .heightIn(min = if (tv) 0.dp else 48.dp)
                            .padding(horizontal = 14.dp, vertical = if (tv) 13.dp else 8.dp)
                            .semantics { selected = active }, contentAlignment = Alignment.CenterStart) {
                            Text(group.name, fontWeight = if (active) FontWeight.Bold else FontWeight.Medium,
                                color = if (active) colors.primary else colors.onSurface)
                        }
                        if (!tv) star()
                    }
                }
            }
            HorizontalDivider(color = colors.onSurface.copy(alpha = .12f))
            val update = if (hasUpdate) Modifier.semantics { stateDescription = "有新版本" } else Modifier
            Row(Modifier.fillMaxWidth().then(exitRight).press(tv, action = settings).then(update)
                .heightIn(min = if (tv) 0.dp else 52.dp).padding(horizontal = 14.dp, vertical = if (tv) 14.dp else 8.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                if (!tv) Icon(Icons.Filled.Settings, null, Modifier.size(20.dp), tint = colors.primary)
                Text("设置", color = colors.primary)
                if (hasUpdate) Spacer(Modifier.size(8.dp).background(colors.primary, CircleShape))
            }
        }
    }
    removing?.let { group ->
        val keep = { removing = null }
        AlertDialog(
            onDismissRequest = keep,
            containerColor = colors.surface,
            title = if (tv) ({ Text("取消收藏「${group.name}」？") }) else null,
            text = if (tv) null else ({
                Text("取消收藏「${group.name}」？", Modifier.verticalScroll(rememberScrollState()),
                    style = MaterialTheme.typography.titleLarge, color = colors.onSurface)
            }),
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
            confirmButton = {
                TextButton(onClick = {
                    removing = null
                    toggle(group.groupId)
                }) { Text("取消收藏") }
            },
        )
    }
}
