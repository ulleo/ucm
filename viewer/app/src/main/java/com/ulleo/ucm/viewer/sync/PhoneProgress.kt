package com.ulleo.ucm.viewer.sync

import android.app.NotificationManager
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp

private const val failures = "失败"
private const val unprocessed = "未处理"

// Only shown for batches dismissed before the peer could confirm the result.
@Composable
internal fun PreviousBatches(sync: EhSync, pending: List<DeferredSync>) {
    var open by rememberSaveable { mutableStateOf(false) }
    var local by rememberSaveable { mutableStateOf<String?>(null) }
    TextButton({ open = true }) {
        Text(when {
            pending.any { it.waiting } -> "待核对"
            pending.any { it.localOnly } -> "本机记录"
            else -> "核对结果"
        })
    }
    if (!open) return
    AlertDialog(
        onDismissRequest = { open = false },
        title = { Text("上次同步记录") },
        text = {
            LazyColumn(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for (batch in pending) {
                    item(key = batch.plan.batch) {
                        val success = batch.results.values.count { it.ok }
                        val failed = batch.results.size - success
                        Text("${batch.plan.computer} · ${batch.plan.workspace}", style = type.titleSmall)
                        if (batch.plan.databaseName.isNotEmpty())
                            Text("${batch.plan.databaseName} · ${byteLabel(batch.plan.databaseBytes)}", style = type.bodySmall)
                        Notice(when {
                            batch.localOnly -> lostGrantMessage
                            batch.waiting -> "等待连接原电脑核对逐本结果和暂存清理"
                            !batch.known -> "电脑没有本批接收记录，手机已清理暂存"
                            else -> "两端已核对结果并清理暂存"
                        }, error = !batch.acknowledged)
                        Text(when {
                            batch.exportReady -> "导出库已更新 · ${byteLabel(batch.exportBytes)}"
                            batch.localOnly -> "导出库更新结果未知"
                            batch.acknowledged -> "本批未更新导出库"
                            else -> "导出库更新结果待核对"
                        })
                        Notice(batch.warning)
                        if (batch.gids.isNotEmpty()) {
                            val remaining = if (batch.localOnly) "结果未知" else "未处理"
                            Text("成功 $success 本，失败 $failed 本，$remaining ${batch.gids.size - batch.results.size} 本")
                            Text("电脑累计接收 ZIP ${byteLabel(batch.received)}", style = type.bodySmall)
                        }
                        if (batch.localOnly && !batch.folded) TextButton({ local = batch.plan.batch }) { Text("收起本机提示") }
                    }
                    items(batch.gids.toList(), key = { "${batch.plan.batch}:$it" }) { id ->
                        val result = batch.results[id]
                        val label = when {
                            result == null && batch.localOnly -> "结果未知"
                            result == null && batch.waiting -> "待核对"
                            result == null -> unprocessed
                            result.ok -> "已成功"
                            else -> "失败 · ${result.reason}"
                        }
                        Text("GID $id　$label", style = type.bodySmall)
                    }
                }
            }
        },
        confirmButton = {
            TextButton({
                pending.filter { it.acknowledged }.forEach { sync.viewed(it.plan.batch) }
                open = false
            }) { Text(if (pending.any { it.acknowledged }) "已读" else "关闭") }
        },
        dismissButton = {
            if (pending.any { it.waiting }) TextButton({ sync.refresh() }) { Text("重试核对") }
        },
    )
    local?.let { id ->
        AlertDialog(
            onDismissRequest = { local = null },
            title = { Text("收起本机提示？") },
            text = { Text("此批手机暂存已清理。收起后可在「本机记录」查看明细。电脑接收和清理结果仍需在原电脑上确认。") },
            dismissButton = { TextButton({ local = null }) { Text("取消") } },
            confirmButton = { Button({
                sync.viewed(id, confirmedLocalOnly = true)
                local = null
            }) { Text("确认收起") } },
        )
    }
}

internal fun SyncState.groups(): Map<String, List<EhBook>> = books.groupBy { book ->
    when {
        book.gid !in results -> unprocessed
        results[book.gid]?.ok == false -> failures
        book.kind == "register" -> "仅建档"
        book.kind == "restore" -> "已补回原件"
        else -> "新增到待整理"
    }
}

private fun SyncState.remaining() = (books.size - results.size).coerceAtLeast(0)

internal fun SyncState.stopSummary(): String {
    if (books.isEmpty()) return "本批仅更新导出库。"
    val summary = "成功 $success 本，失败 $failed 本，未处理 ${remaining()} 本。"
    return if (activeRetry == null) summary else "${bookProgress().detail}\n本批累计回执 · $summary"
}

internal fun SyncState.exportStatus(): String = when {
    exportReady -> "导出库已更新"
    authorizationEnded -> "导出库更新结果未知"
    ended && cleanup.isNotBlank() || stopPending -> "导出库更新结果待核对"
    ended -> "本批未更新导出库"
    phase == SyncPhase.Waiting -> action.ifBlank { "等待电脑确认导出库" }
    phase == SyncPhase.Paused || phase == SyncPhase.Offline -> "继续时先核对电脑记录，未更新的导出库会从头传输"
    else -> action.ifBlank { "正在核对导出库" }
}

internal val SyncState.exportFraction: Float
    get() = if (exportReady) 1f
        else (maxOf(exportUploading, exportBytes).toFloat() / databaseBytes.coerceAtLeast(1)).coerceIn(0f, 1f)

@Composable
internal fun Preparing(sync: EhSync, state: SyncState) {
    val count = state.selected.size
    val current = remember(state.books, state.current) { state.books.firstOrNull { it.gid == state.current } }
    Column(Modifier.fillMaxSize()) {
        LazyColumn(Modifier.weight(1f), contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            item {
                Surface(shape = cardShape) {
                    Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(state.action.ifBlank { "正在核对所选清单" }, style = type.titleMedium)
                        ExportDescription(state, disclose = false)
                        if (count == 0) LinearProgressIndicator(Modifier.fillMaxWidth())
                        else {
                            LinearProgressIndicator({ state.prepared.toFloat() / count }, Modifier.fillMaxWidth())
                            FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                Text("已核对 ${state.prepared} / $count 本", color = colors.primary, style = type.bodyMedium)
                                Text("已读取 ${byteLabel(state.preparedBytes)}", style = type.bodyMedium)
                            }
                        }
                        if (current != null) {
                            HorizontalDivider()
                            Text(current.label(), style = type.titleSmall, maxLines = 2)
                            Text("ehv:${current.gid}", style = type.bodySmall, color = colors.onSurfaceVariant)
                        }
                    }
                }
                Notice("核对完成后将请求电脑确认。电脑同意后才会传输整份导出库和所选原件。")
                Notice("返回阅读或锁屏后会继续准备。取消准备会保留勾选，可重新调整范围。")
            }
        }
        Surface {
            OutlinedButton({ sync.cancelPreparation() }, Modifier.fillMaxWidth().padding(16.dp, 10.dp)) {
                Text("取消准备")
            }
        }
    }
}

internal val SyncState.canRetryFailures get() = phase == SyncPhase.Done && !superseded && !stopPending && failed > 0

@Composable
internal fun Progress(sync: EhSync, state: SyncState, close: () -> Unit) {
    var confirmStop by rememberSaveable { mutableStateOf(false) }
    var expanded by rememberSaveable { mutableStateOf(failures) }
    val notifications = LocalContext.current.getSystemService(NotificationManager::class.java).areNotificationsEnabled()
    val groups = remember(state.ended, state.books, state.results) {
        if (state.ended) state.groups() else emptyMap()
    }
    val retry = state.canRetryFailures
    Column(Modifier.fillMaxSize()) {
        LazyColumn(Modifier.weight(1f), contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            item {
                ProgressCard(state)
                Notice(state.warning)
                state.activeRetry?.let {
                    Notice(if (it.single != null) "本次仅重试 GID ${it.single}" else "本次重试上一轮失败的 ${it.gids.size} 本")
                }
                Notice(state.message, error = state.phase != SyncPhase.Sending)
                if (state.cleanup.isNotEmpty()) Notice(state.cleanup, error = true)
            }
            if (state.stopPending) {
                item { Notice("已停止传输，终止记录尚未保存。请重试终止，已接收的内容会保留。", error = true) }
            } else if (state.ended) {
                item {
                    if (state.superseded && state.message.isBlank())
                        Notice("电脑已有后续批次。已成功的漫画会保留，请重新检查增量。")
                    else if (state.phase == SyncPhase.Stopped && !state.authorizationEnded)
                        Notice("已切换的导出库和已接收的漫画会保留。下次请重新检查增量。")
                    else if (retry)
                        Notice("可以逐本重试，也可以重试全部失败项。已成功的漫画不会重传。")
                    if (state.authorizationEnded && state.cleanup.isEmpty())
                        Notice("手机暂存已清理。点「重新选取」后，仍可在「本机记录」查看已知结果。")
                    else if (state.cleanup.isEmpty() && state.staged == 0 && state.desktopStaged == 0)
                        Notice("手机和电脑已清理本批临时文件。手机原件未改动。")
                    if (state.books.isNotEmpty())
                        Text("处理明细", Modifier.padding(top = 12.dp), color = colors.primary, style = type.titleSmall)
                }
                for (category in listOf(failures, unprocessed, "新增到待整理", "仅建档", "已补回原件")) {
                    val books = groups[category] ?: continue
                    val open = category == expanded
                    item(key = category) {
                        Surface(shape = cardShape) {
                            Row(Modifier.fillMaxWidth().clickable { expanded = if (open) "" else category }
                                .padding(16.dp, 14.dp), verticalAlignment = Alignment.CenterVertically) {
                                Text(if (state.authorizationEnded && category == unprocessed) "结果未知" else category,
                                    Modifier.weight(1f), style = type.titleSmall,
                                    color = if (category == failures) colors.error else colors.onSurface)
                                Text("${books.size} 本", style = type.bodySmall)
                                Icon(if (open) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown, null)
                            }
                        }
                    }
                    if (open) items(books, key = { it.gid }) { book ->
                        val receipt = state.results[book.gid]
                        Row(Modifier.fillMaxWidth().padding(horizontal = 6.dp), verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            BookLabel(sync, book, receipt?.reason.orEmpty(), category == failures)
                            if (category == failures && retry)
                                TextButton({ sync.retry(book.gid) }, enabled = state.cleanup.isEmpty()) { Text("重试") }
                        }
                    }
                }
            } else {
                if (state.phase == SyncPhase.Waiting && state.activeRetry == null) item {
                    Notice(if (state.books.isEmpty()) "本批仅更新导出库，请在电脑上核对设备和工作库。"
                        else "请在电脑上核对设备、工作库和接收目录。本批共 ${state.books.size} 本，${originals(state.books)}。")
                }
                if (state.current.isNotEmpty()) item {
                    Text("当前任务", color = colors.primary, style = type.titleSmall)
                    Surface(Modifier.padding(top = 8.dp), shape = cardShape) {
                        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                            for (id in listOf(state.current, state.next)) {
                                val book = state.books.firstOrNull { it.gid == id } ?: continue
                                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                                    BookLabel(sync, book)
                                    Text(when {
                                        !state.running -> "暂停中"
                                        id == state.next -> "提前压缩"
                                        else -> state.action
                                    }, color = colors.primary, style = type.bodySmall)
                                }
                            }
                        }
                    }
                }
                item {
                    when {
                        state.phase == SyncPhase.Offline ->
                            Notice("请打开原电脑和工作库，重新连接原 Wi-Fi。进度已保留，不会使用移动流量。")
                        state.recovered || state.phase == SyncPhase.Paused ->
                            Notice(if (state.exportReady) "导出库已更新，不会重传。继续时先核对接收记录，跳过已成功的漫画。"
                                else "请点「继续同步」核对接收记录。")
                        notifications ->
                            Notice("返回或锁屏后仍可同步。可在通知或书架顶部查看进度。")
                        else -> Notice("未开启通知。离开此页后可从书架顶部返回同步进度。")
                    }
                }
            }
        }
        Row(Modifier.fillMaxWidth().background(colors.surface).padding(16.dp, 8.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            if (state.stopPending) {
                Button({ sync.terminate() }, Modifier.weight(1f)) { Text("重试终止") }
            } else if (state.ended) {
                if (state.cleanup.isNotBlank()) {
                    TextButton({ sync.refresh() }, Modifier.weight(1f)) { Text("重试清理") }
                    if (state.staged == 0) TextButton({ sync.reset(keepResults = true) }, Modifier.weight(1f)) { Text("重新选取") }
                } else if (retry) {
                    Button({ sync.resume() }, Modifier.weight(1f)) { Text("重试 ${state.failed} 本") }
                }
                if (state.authorizationEnded && state.cleanup.isBlank()) {
                    Button({ sync.reset(keepResults = true) }, Modifier.weight(1f)) { Text("重新选取") }
                } else if (state.superseded && state.cleanup.isBlank()) {
                    Button({ sync.reset() }, Modifier.weight(1f)) { Text("重新检查增量") }
                } else FilledTonalButton({
                    if (state.cleanup.isBlank()) sync.reset()
                    close()
                }, Modifier.weight(1f)) { Text(if (state.cleanup.isBlank()) "完成" else "稍后核对") }
            } else {
                TextButton({ confirmStop = true }, colors = ButtonDefaults.textButtonColors(contentColor = colors.error)) {
                    Text("终止本批")
                }
                when {
                    state.running -> Button({ sync.pause() }, Modifier.weight(1f)) { Text("暂停同步") }
                    state.cleanup.isNotBlank() -> Button({ sync.refresh() }, Modifier.weight(1f)) { Text("重试清理") }
                    else -> Button({ sync.resume() }, Modifier.weight(1f)) {
                        Text(if (state.phase == SyncPhase.Offline) "重新连接并继续" else "继续同步")
                    }
                }
            }
        }
    }
    if (confirmStop && !state.ended && !state.stopPending) AlertDialog(
        onDismissRequest = { confirmStop = false },
        title = { Text("终止本批同步？") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(state.stopSummary(), style = type.titleSmall)
                Text(if (state.exportReady) "电脑已更新导出库，终止不会撤销切换，可在电脑上手动回退。"
                    else "电脑若已切换导出库，会保留切换结果。尚未切换则继续使用原配置。")
                Text("将停止传输，清理临时文件。手机原件、电脑已接收的漫画和资料都会保留。本批不能再续传。")
                Text("如已断线，将先清理手机暂存。电脑重连后再核对接收结果并清理。")
            }
        },
        dismissButton = { TextButton({ confirmStop = false }) { Text("取消") } },
        confirmButton = {
            Button({ confirmStop = false; sync.terminate() }, colors = ButtonDefaults.buttonColors(containerColor = colors.error)) {
                Text("确认终止")
            }
        },
    )
}

@Composable
private fun ProgressCard(state: SyncState) {
    val books = remember(state.activeRetry, state.results, state.books.size) { state.bookProgress() }
    Surface(shape = cardShape) {
        Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(state.computer, style = type.titleMedium)
            if (state.workspace.isNotBlank()) Text(state.workspace, color = colors.onSurfaceVariant, style = type.bodySmall)
            ExportDescription(state, disclose = state.phase == SyncPhase.Waiting && !state.exportReady)
            Text(state.exportStatus(), color = colors.primary, style = type.titleSmall)
            LinearProgressIndicator({ state.exportFraction }, Modifier.fillMaxWidth())
            Text(if (!state.exportReady && state.exportUploading > 0) "本次已上传导出库 ${byteLabel(state.exportUploading)}"
                else "电脑已接收导出库 ${byteLabel(state.exportBytes)}", style = type.bodySmall)
            if (books.total == 0) return@Column
            HorizontalDivider()
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(if (state.ended) "${books.succeeded} 本成功" else "${(100 * books.fraction).toInt()}%",
                    Modifier.weight(1f), style = type.headlineSmall, color = colors.primary)
                Text("${books.label} ${books.processed} / ${books.total} 本", style = type.bodySmall, color = colors.onSurfaceVariant)
            }
            LinearProgressIndicator({ books.fraction }, Modifier.fillMaxWidth())
            FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text("电脑累计接收 ZIP ${byteLabel(state.sent)}", style = type.bodySmall)
                if (state.uploading > 0) Text("本次上传 ${byteLabel(state.uploading)}", style = type.bodySmall)
                if (books.failed > 0) Text("失败 ${books.failed} 本", color = colors.error, style = type.bodySmall)
                if (state.ended && state.remaining() > 0) {
                    val remaining = if (state.authorizationEnded) "结果未知" else "未处理"
                    Text("$remaining ${state.remaining()} 本", style = type.bodySmall)
                }
            }
            if (state.books.any { it.transfer }) {
                HorizontalDivider()
                Text("每本确认接收后，两端立即清理临时文件。", style = type.bodySmall, color = colors.onSurfaceVariant)
                FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    Text("手机暂存 ${state.staged} 本", color = colors.primary, style = type.labelMedium)
                    if (state.authorizationEnded) Text("电脑清理结果未知", style = type.labelMedium)
                    else {
                        Text("电脑暂存 ${state.desktopStaged} 本", color = colors.primary, style = type.labelMedium)
                        Text("已清理 ${state.cleared} 本", color = colors.primary, style = type.labelMedium)
                    }
                }
            }
        }
    }
}
