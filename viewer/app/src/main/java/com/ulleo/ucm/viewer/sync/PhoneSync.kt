package com.ulleo.ucm.viewer.sync

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import com.ulleo.ucm.viewer.LocalPhoneNight
import com.ulleo.ucm.viewer.Login
import com.ulleo.ucm.viewer.PhoneDialogBars
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.StateFlow

internal val colors @Composable get() = MaterialTheme.colorScheme
internal val type @Composable get() = MaterialTheme.typography
internal val cardShape = RoundedCornerShape(16.dp)

internal class SyncEntry(
    val sync: EhSync,
    val state: StateFlow<SyncState> = sync.state,
    val refresh: () -> Unit = sync::refresh,
    val open: () -> Unit,
)
internal val LocalSyncEntry = staticCompositionLocalOf<SyncEntry?> { null }

// A busy peer is a retryable denial of this check, not a lost connection.
internal val SyncState.canCheck
    get() = phase == SyncPhase.Setup && available && directory.isNotBlank() && database.isNotBlank()

internal val SyncState.showShelfAction
    get() = phase != SyncPhase.Setup || canCheck && message.isNotBlank()

internal fun SyncState.heading() = if (authorizationEnded) "本机原登录已失效" else if (stopPending) "终止待保存" else when (phase) {
    SyncPhase.Setup -> "EhViewer 同步"
    SyncPhase.Checking -> "检查增量"
    SyncPhase.Preview -> "同步预览"
    SyncPhase.Preparing -> "准备同步"
    SyncPhase.Waiting -> if (activeRetry != null) "核对重试清单" else "等待电脑确认"
    SyncPhase.Sending -> if (activeRetry != null) "重试进度" else "同步进度"
    SyncPhase.Offline -> "等待重新连接"
    SyncPhase.Paused -> if (recovered) "上次同步未完成" else "已暂停"
    SyncPhase.Done -> "同步结果"
    SyncPhase.Stopped -> "本批已终止"
}

internal fun SyncState.shortcut(): String = when {
    stopPending -> "终止记录未保存 · 请重试终止"
    phase == SyncPhase.Setup && previous.any { it.waiting } -> "上次同步等待电脑核对"
    phase == SyncPhase.Setup && previous.any { it.localOnly && !it.folded } -> "查看上次同步的本机记录"
    phase == SyncPhase.Setup && previous.any { it.acknowledged } -> "查看上次同步核对结果"
    canCheck -> "EhViewer 同步 · 继续检查增量"
    phase == SyncPhase.Setup -> ""
    phase == SyncPhase.Checking -> if (books.isEmpty()) "正在检查增量" else "检查增量 · $checked/${books.size} 本"
    phase == SyncPhase.Preview -> "同步预览 · 已选 ${selected.size} 本"
    phase == SyncPhase.Preparing && selected.isEmpty() -> "准备更新导出库"
    phase == SyncPhase.Preparing -> "准备同步 · 已核对 $prepared/${selected.size} 本"
    ended && cleanup.isNotBlank() -> "${heading()} · 有临时文件待清理"
    authorizationEnded -> "${heading()} · 查看本机记录"
    books.isEmpty() && databaseBytes > 0 -> "${heading()} · " + if (exportReady) "导出库已更新" else "仅更新导出库"
    activeRetry != null -> {
        val progress = bookProgress()
        val retry = "本次重试 ${progress.processed}/${progress.total} 本"
        if (recovered && (phase == SyncPhase.Offline || phase == SyncPhase.Paused)) {
            "上次同步未完成 · 累计成功 $success 本 · $retry" +
                if (phase == SyncPhase.Offline) " · ${heading()}" else ""
        } else "${heading()} · $retry"
    }
    recovered && unfinished -> "上次同步未完成 · 已成功 $success 本"
    phase == SyncPhase.Sending && !exportReady && databaseBytes > 0 -> action.ifBlank { "正在同步导出库" }
    phase == SyncPhase.Sending -> "同步中 · 已处理 ${results.size}/${books.size} 本"
    else -> "${heading()} · 已成功 $success 本"
}

@Composable
internal fun PhoneSyncEntry(
    settings: Boolean = false, enabled: Boolean = true, compact: Boolean = false, closeDrawer: (() -> Unit)? = null,
) {
    val entry = LocalSyncEntry.current ?: return
    if (closeDrawer != null) LaunchedEffect(entry) { entry.refresh() }
    val state by entry.state.collectAsStateWithLifecycle()
    val summary = state.shortcut()
    if (!settings && summary.isEmpty()) return
    val active = enabled && (summary.isNotEmpty() || state.available)
    val tint = if (active) colors.primary else colors.outline
    val hint = when {
        summary.isNotEmpty() -> summary
        closeDrawer != null && state.available -> ""
        state.available -> "将完整导出库和所选漫画同步到电脑"
        state.message.isNotEmpty() -> state.message
        else -> "请先在电脑的「漫画来源 → 设置 EhViewer」配置下载目录，空目录也可以接收。"
    }
    val open = { closeDrawer?.invoke(); entry.open() }
    if (compact) {
        Box(Modifier.widthIn(min = 48.dp, max = 132.dp).clickable(active, role = Role.Button, onClick = open)
            .heightIn(min = 48.dp).semantics { if (hint.isNotEmpty()) stateDescription = hint }
            .padding(horizontal = 8.dp), contentAlignment = Alignment.Center) {
            Text("EhViewer 同步", style = type.labelLarge, color = tint, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        return
    }
    Surface(
        modifier = when {
            closeDrawer != null -> Modifier.padding(horizontal = 14.dp)
            settings -> Modifier
            else -> Modifier.padding(horizontal = 4.dp, vertical = 3.dp)
        },
        shape = RoundedCornerShape(11.dp), color = if (settings) colors.surface else colors.surfaceVariant,
    ) {
        Row(Modifier.fillMaxWidth().clickable(active, role = Role.Button, onClick = open)
            .heightIn(min = 48.dp)
            .padding(horizontal = if (settings) 0.dp else 10.dp, vertical = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.Filled.Refresh, null, Modifier.size(20.dp), tint = tint)
            Column(Modifier.weight(1f)) {
                if (settings) Text("EhViewer 同步", style = type.titleSmall, color = if (active) colors.onSurface else tint)
                if (hint.isNotEmpty()) Text(hint, style = type.bodySmall, color = if (settings) colors.onSurfaceVariant else tint,
                    maxLines = if (closeDrawer == null) Int.MAX_VALUE else 2, overflow = TextOverflow.Ellipsis)
            }
            if (active) Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, Modifier.size(20.dp), tint = tint)
        }
    }
}

// A progress dialog lives above both the bookshelf and settings. Closing it
// never cancels an accepted batch or replaces the current reader.
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PhoneSyncHost(login: Login?, settings: Boolean, open: Boolean, close: () -> Unit, toShelf: (() -> Unit)?) {
    val sync = LocalSyncEntry.current?.sync ?: return
    LaunchedEffect(login) { sync.connect(login) }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    if (open || settings) LaunchedEffect(lifecycle, login) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            while (true) {
                val state = sync.state.value
                if (!state.running && state.phase != SyncPhase.Checking) sync.refresh()
                delay(6_000)
            }
        }
    }
    val preview = rememberSaveableStateHolder()
    if (!open) return
    // Keep visibility independent of phase and recomposition. The controller
    // releases a preview on exit, but a preparation or batch may keep running.
    LifecycleResumeEffect(sync) {
        sync.previewVisible(true)
        onPauseOrDispose { sync.previewVisible(false) }
    }
    val state by sync.state.collectAsStateWithLifecycle()
    LaunchedEffect(state.phase) {
        if (state.phase != SyncPhase.Preview && state.phase != SyncPhase.Preparing) preview.removeState("preview")
    }
    fun leave() {
        if (state.phase == SyncPhase.Checking) sync.back()
        close()
    }
    Dialog(onDismissRequest = ::leave,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false, dismissOnClickOutside = false)) {
        PhoneDialogBars(darkBackground = LocalPhoneNight.current)
        BoxWithConstraints(Modifier.fillMaxSize().background(colors.background).safeDrawingPadding().imePadding()) {
            // A landscape keyboard may leave less than two rows. Keep the search
            // field in the same composition while reclaiming the toolbar height.
            val shortEditor = state.phase == SyncPhase.Preview && WindowInsets.isImeVisible && maxHeight < 180.dp
            Column(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally) {
                if (!shortEditor) Surface {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 6.dp, vertical = 3.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        IconButton(onClick = ::leave) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回") }
                        Text(state.heading(), Modifier.weight(1f).padding(start = 6.dp).semantics { heading() },
                            style = type.titleLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        if (state.phase != SyncPhase.Preview && state.previous.isNotEmpty()) PreviousBatches(sync, state.previous)
                        if (state.phase == SyncPhase.Preview)
                            TextButton({ sync.back() }) { Text("重新选取") }
                        if (state.phase == SyncPhase.Setup) IconButton(onClick = { sync.refresh() }) {
                            Icon(Icons.Filled.Refresh, "重新检查电脑")
                        }
                        if (toShelf != null && state.showShelfAction) TextButton({
                            leave()
                            toShelf()
                        }) { Text("去书架") }
                    }
                }
                Column(Modifier.widthIn(max = 640.dp).fillMaxSize()) {
                    when (state.phase) {
                        SyncPhase.Setup -> Setup(sync, state)
                        SyncPhase.Checking -> Checking(sync, state)
                        SyncPhase.Preview -> preview.SaveableStateProvider("preview") { Preview(sync, state) }
                        SyncPhase.Preparing -> Preparing(sync, state)
                        else -> Progress(sync, state, close)
                    }
                }
            }
        }
    }
}

@Composable
internal fun Notice(text: String, error: Boolean = false) {
    if (text.isNotEmpty()) Text(text, Modifier.fillMaxWidth().padding(vertical = 4.dp),
        color = if (error) colors.error else colors.onSurfaceVariant, style = type.bodySmall)
}

@Composable
private fun Setup(sync: EhSync, state: SyncState) {
    val directory = rememberLauncherForActivityResult(object : ActivityResultContracts.OpenDocumentTree() {
        override fun createIntent(context: Context, input: Uri?) =
            super.createIntent(context, input).putExtra(Intent.EXTRA_LOCAL_ONLY, true)
    }) { it?.let(sync::directory) }
    val database = rememberLauncherForActivityResult(object : ActivityResultContracts.OpenDocument() {
        override fun createIntent(context: Context, input: Array<String>) =
            super.createIntent(context, input).putExtra(Intent.EXTRA_LOCAL_ONLY, true)
    }) { it?.let(sync::database) }
    Column(Modifier.fillMaxSize()) {
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text("接收电脑", color = colors.primary, style = type.titleSmall)
            Surface(shape = cardShape) {
                Column(Modifier.fillMaxWidth().padding(16.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(state.computer.ifEmpty { "等待电脑连接" }, Modifier.weight(1f), style = type.titleMedium)
                        if (state.available) Text("局域网", color = colors.primary, style = type.labelMedium)
                    }
                    if (state.workspace.isNotBlank()) Notice("工作库 · ${state.workspace}")
                    if (state.download.isNotBlank()) Notice("接收目录 · ${state.download}")
                }
            }
            if (state.empty) Notice("已有 CBZ 书库？请先在电脑上使用「从 CBZ 恢复」补录登记，避免重复传输。")
            Text("手机文件", Modifier.padding(top = 10.dp), color = colors.primary, style = type.titleSmall)
            Surface(shape = cardShape) {
                Column {
                    FileChoice("漫画下载目录", state.directory, "选择各本漫画文件夹的上一级", "选择目录") {
                        directory.launch(null)
                    }
                    HorizontalDivider(Modifier.padding(horizontal = 16.dp))
                    FileChoice("EhViewer 备份数据库", state.database, "选择本次导出的 .db 文件", "选择文件") {
                        database.launch(arrayOf("*/*"))
                    }
                }
            }
            Notice("只读访问手机文件。下载目录会保留，每批请重新选择导出的 DB。电脑确认后会接收整份 DB，包括未勾选作品的记录。")
            Notice("同一时间只能有一部手机检查或同步。选择文件不影响其他手机。")
        }
        Surface {
            Column(Modifier.padding(horizontal = 16.dp, vertical = 10.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                SyncActionMessage(state.message)
                Button({ sync.preview() }, Modifier.fillMaxWidth(), enabled = state.canCheck) { Text("检查增量") }
                Text("电脑确认后才传输导出库和漫画原件", color = colors.onSurfaceVariant, style = type.bodySmall)
            }
        }
    }
}

// The prompt and retry action must stay together even after scrolling to
// select a file or searching hundreds of rows below the preview header.
@Composable
internal fun SyncActionMessage(message: String) {
    if (message.isNotEmpty()) key(message) {
        Box(Modifier.fillMaxWidth().heightIn(max = 84.dp).verticalScroll(rememberScrollState())) {
            Notice(message, error = true)
        }
    }
}

@Composable
private fun FileChoice(label: String, value: String, hint: String, select: String, pick: () -> Unit) {
    Row(Modifier.fillMaxWidth().clickable(role = Role.Button, onClick = pick).padding(16.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(label, style = type.titleSmall)
            Text(value.ifBlank { hint }, style = type.bodySmall, color = colors.onSurfaceVariant)
        }
        Text(if (value.isEmpty()) select else "更换", color = colors.primary, style = type.labelLarge)
    }
}

@Composable
private fun Checking(sync: EhSync, state: SyncState) {
    Column(Modifier.fillMaxSize().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically)) {
        if (state.books.isEmpty()) {
            CircularProgressIndicator()
            Text(state.action.ifBlank { "正在比对下载记录、目录和工作库" })
        } else {
            LinearProgressIndicator({ state.checked.toFloat() / state.books.size }, Modifier.fillMaxWidth())
            Text("已检查 ${state.checked} / ${state.books.size} 本")
        }
        Notice(state.message)
        Notice("返回会取消检查，其他手机即可使用同步。")
        TextButton({ sync.back() }) { Text("取消检查") }
    }
}

@Composable
internal fun requestSync(sync: EhSync, selected: Set<String>): () -> Unit {
    val context = LocalContext.current
    // The directory pass can finish during a notification permission prompt.
    // Never silently convert a manga request to an export-only update.
    var pending by remember(sync) { mutableStateOf<Set<String>?>(null) }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        pending?.let { sync.start(it) }
        pending = null
    }
    return {
        if (Build.VERSION.SDK_INT >= 33 &&
            context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            pending = selected
            permission.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else sync.start(selected)
    }
}
