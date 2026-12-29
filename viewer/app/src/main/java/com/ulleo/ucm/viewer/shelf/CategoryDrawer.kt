package com.ulleo.ucm.viewer.shelf

import android.content.SharedPreferences
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.twotone.Star
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.input.key.*
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.res.painterResource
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
    state: Browse, tv: Boolean, remote: ViewerRemote, device: SharedPreferences,
    choose: (Group) -> Unit, settings: () -> Unit, content: @Composable (open: () -> Unit) -> Unit,
) {
    val key = remember(remote) { "favorites-" + remote.shelfId() }
    var favorites by remember(key) { mutableStateOf(device.getStringSet(key, null).orEmpty()) }
    val panel: @Composable (close: () -> Unit) -> Unit = { close ->
        Categories(state, tv, favorites, { id ->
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
                    panel { menu = false }
                }
            }
        }
    } else {
        val drawer = rememberDrawerState(DrawerValue.Closed)
        val scope = rememberCoroutineScope()
        var width by remember { mutableIntStateOf(0) }
        // Keep the sheet measured for dragging, but drop search, scroll and
        // keyboard focus when it closes. Avoid recomposing on every pixel.
        val visible by remember(drawer) {
            derivedStateOf { drawer.isOpen || drawer.currentOffset > -width.toFloat() }
        }
        ModalNavigationDrawer(drawerState = drawer, drawerContent = {
            ModalDrawerSheet(drawer, Modifier.widthIn(max = 336.dp).fillMaxWidth(.88f)
                .onSizeChanged { width = it.width }, drawerShape = shape, drawerContainerColor = colors.surface) {
                if (visible) panel { scope.launch { drawer.close() } }
            }
        }) {
            content { scope.launch { drawer.open() } }
        }
    }
}

@Composable
private fun Categories(
    state: Browse, tv: Boolean, favorites: Set<String>, toggle: (String) -> Unit,
    close: () -> Unit, choose: (Group) -> Unit, settings: () -> Unit,
) {
    var query by remember { mutableStateOf("") }
    var removing by remember { mutableStateOf<Group?>(null) }
    val groups = remember(state.catalog?.groups, query, favorites) { state.categories(query, favorites) }
    val initial = groups.indexOfFirst { it.groupId == state.category.groupId }.coerceAtLeast(0)
    val list = rememberLazyListState(initialFirstVisibleItemIndex = (initial - 3).coerceAtLeast(0))
    var restore by remember { mutableStateOf(tv) }
    val focus = LocalFocusManager.current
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
        Column(Modifier.fillMaxSize().padding(14.dp)) {
            if (showTitle) Row(Modifier.height(52.dp).padding(start = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(33.dp))
                Text("ucm Viewer", Modifier.padding(start = 10.dp), fontWeight = FontWeight.Bold, fontSize = 20.sp)
            }
            OutlinedTextField(query, ::search, Modifier.fillMaxWidth(), singleLine = true, shape = corners,
                placeholder = { Text("搜索分组") },
                leadingIcon = { Icon(Icons.Filled.Search, null) },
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
                            Box(Modifier.size(48.dp).press {
                                if (pinned) removing = group else toggle(group.groupId)
                            }, contentAlignment = Alignment.Center) {
                                Icon(if (pinned) Icons.Filled.Star else Icons.TwoTone.Star,
                                    (if (pinned) "取消收藏" else "收藏") + group.name,
                                    tint = if (pinned) colors.primary else colors.onSurfaceVariant)
                            }
                        }
                    }
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        // Keep Right on the TV group name available to close the drawer.
                        if (tv) star()
                        Text(group.name, Modifier.weight(1f).then(exitRight)
                            .press(active && restore, onFocus = { restore = false }) { choose(group) }
                            .background(if (active) colors.surfaceVariant else Color.Transparent)
                            .padding(horizontal = 14.dp, vertical = 13.dp),
                            fontWeight = if (active) FontWeight.Bold else FontWeight.Medium,
                            color = if (active) colors.primary else colors.onSurface)
                        if (!tv) star()
                    }
                }
            }
            HorizontalDivider(color = colors.onSurface.copy(alpha = .12f))
            Text("设置", Modifier.fillMaxWidth().then(exitRight).press(action = settings).padding(14.dp), color = colors.primary)
        }
    }
    removing?.let { group ->
        val keep = { removing = null }
        AlertDialog(
            onDismissRequest = keep,
            containerColor = colors.surface,
            title = { Text("取消收藏「${group.name}」？") },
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
