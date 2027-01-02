package com.ulleo.ucm.viewer.sync

import androidx.core.net.toUri
import com.ulleo.ucm.viewer.ViewerFailure
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import okhttp3.RequestBody
import java.io.File
import java.io.IOException
import java.util.Base64

internal class TransferPaused(message: String) : IOException(message)

// A complete status can recover a lost receipt. A book response only updates
// that GID. A later failed or stale attempt must never undo an accepted book.
internal fun mergedResults(
    known: Map<String, SyncResult>, selected: Set<String>, incoming: List<SyncResult>,
): Map<String, SyncResult> {
    if (incoming.any { it.gid !in selected || it.bytes < 0 }) throw IOException("无法核对电脑回执")
    val changes = incoming.filter { result ->
        val prior = known[result.gid]
        prior != result && prior?.ok != true && (prior?.local != true || result.ok || prior.reason == result.reason)
    }
    return if (changes.isEmpty()) known else known + changes.associateBy { it.gid }
}

internal fun remainingBooks(
    books: List<EhBook>, results: Map<String, SyncResult>, retry: String?, round: RetryRound? = null,
) = books.filter {
    results[it.gid]?.ok != true && (retry == null || retry == it.gid) && round?.pending(it.gid) != false
}

internal fun Map<String, SyncResult>.unsentFailures() = values.filter { it.local && !it.ok }

internal fun SyncState.withStage(ids: Set<String>, desktop: Boolean): SyncState {
    val accepted = books.count { it.transfer && it.gid !in ids && results[it.gid]?.ok == true }
    val uncertain = desktop && current !in ids && (current.isEmpty() || results[current]?.ok == true)
    return copy(staged = ids.size, desktopStaged = if (desktop) 1 else 0,
        cleared = (accepted - if (uncertain) 1 else 0).coerceAtLeast(0))
}

internal const val waitingForCleanup = "等待电脑核对接收结果和清理状态"
internal const val waitingForApproval = "请在电脑上确认接收，再继续同步"

internal fun SyncState.idleMessage(report: SyncReport?): String = when {
    report?.state == "waiting" -> waitingForApproval
    report?.busy == true && !report.exportReady -> "等待电脑核对导出库"
    report?.busy == true -> "等待电脑核对上一本的接收结果"
    report?.state == "paused" && report.reason.isNotBlank() &&
        (phase == SyncPhase.Offline || recovered) -> report.reason
    message == waitingForApproval && report?.state in setOf("ready", "paused") -> "电脑已确认，点「继续同步」恢复"
    phase == SyncPhase.Offline -> "已连接原电脑，点「继续同步」恢复"
    else -> message
}

internal fun SyncReport.verifyReceipt(plan: SyncPlan, prior: SyncState) {
    if (batch != plan.batch || staged !in 0..1 || exportBytes !in 0..plan.databaseBytes ||
        exportReady && effectiveScope.isBlank() || !exportReady && (state == "done" || results.any { it.ok }) ||
        prior.exportReady && (!exportReady || prior.effectiveScope != effectiveScope))
        throw TransferPaused("无法核对电脑的导出库回执，请重试")
}

internal fun SyncState.confirmScope(plan: SyncPlan, actual: String) {
    val expected = if (exportReady) effectiveScope else plan.scope
    if (expected.isBlank() || expected != actual)
        throw SourceChanged("工作库或电脑同步来源已变化，请重新检查增量")
}

internal fun SyncState.requireExport() {
    if (!exportReady || effectiveScope.isBlank()) throw TransferPaused("等待电脑核验并切换导出库")
}

internal fun SyncReport.terminal(retry: RetrySelection?, stopped: Boolean): String = when {
    state != "stopped" && state != "done" -> ""
    stopped || state == "stopped" -> "stopped"
    superseded -> "superseded"
    retry?.opening == true -> "" // The desktop hasn't accepted the requested retry yet.
    else -> "done"
}

// A slow SAF provider must not delay approval, pause or termination. Only
// this loop can send results. Its separate read worker never owns a socket.
private val coverIO = Dispatchers.IO.limitedParallelism(1)

internal suspend fun waitForApproval(
    first: SyncReport, view: SyncState, scope: CoroutineScope,
    read: (EhBook, () -> Unit) -> ByteArray?, poll: suspend (Map<String, String>) -> SyncReport,
): SyncReport {
    val selected by lazy { view.books.filter { it.transfer && it.gid in view.selected }.associateBy { it.gid } }
    var report = first
    val workers = mutableMapOf<String, Deferred<String>>()
    try {
        while (report.state == "waiting") {
            val visible = report.coverGids
            val ids = visible.take(8).distinct().filter { it in selected }
            for (gid in workers.keys - ids) workers.remove(gid)?.cancel()
            for (gid in ids) {
                workers.getOrPut(gid) {
                    scope.async(coverIO) {
                        ensureActive()
                        try {
                            val jpeg = read(selected.getValue(gid)) { ensureActive() }
                            if (jpeg == null || jpeg.size > 32 * 1024) "" else Base64.getEncoder().encodeToString(jpeg)
                        } catch (_: OutOfMemoryError) {
                            ""
                        } catch (_: Exception) {
                            ensureActive()
                            ""
                        }
                    }
                }
            }
            // Keep a single decoder, but deliver completed rows on each poll.
            // A slow row that stays visible keeps its original read in flight.
            if (workers.isEmpty()) delay(1400)
            else withTimeoutOrNull(1400) { workers.values.awaitAll() }
            val covers = workers.filterValues { it.isCompleted }.mapValues { it.value.await() }
            report = poll(covers)
            if (covers.isNotEmpty() && report.state == "waiting" && report.coverGids == visible) delay(1400)
        }
        return report
    } finally {
        workers.values.forEach { it.cancel() }
    }
}

internal class SyncTransfer(
    private val plan: SyncPlan,
    private val ledger: SyncLedger,
    private val wire: SyncWire,
    private val files: EhFiles,
    private val archive: SyncArchive,
    private val state: MutableStateFlow<SyncState>,
) {
    private val tree = plan.tree.toUri()
    private val books = state.value.books

    private fun apply(report: SyncReport, clean: Boolean, retryDeclined: Boolean = false, attempted: String? = null) {
        report.verifyReceipt(plan, state.value)
        val old = state.value.results
        val receipts = mergedResults(old, state.value.selected, report.results)
        val failedAgain = state.value.activeRetry?.failure(report, attempted)
        ledger.receipts(report.results.filter { old[it.gid] != receipts[it.gid] }, report.received, report, failedAgain)
        val stopped = state.value.phase == SyncPhase.Stopped
        // Until resume is accepted the computer still reports the previous
        // completion. Keep the requested retry scope through pauses and exits.
        val end = report.terminal(if (report.state == "done" && !retryDeclined) ledger.retry() else null, stopped)
        val terminal = end.isNotEmpty()
        val reason = when {
            stopped -> state.value.message.ifBlank { report.reason }
            end == "superseded" -> "电脑已开始新批次，原批次不能重试。已成功的结果会保留，请重新检查增量。"
            else -> report.reason
        }
        val dirty = report.dirty || report.busy
        if (!dirty) ledger.inFlight("")
        val confirmed = clean && report.acknowledged(receipts)
        if (terminal) ledger.mark(end, reason, confirmed)
        val ids = ledger.staged()
        state.update {
            it.copy(
                results = receipts,
                retryRound = if (terminal) null else it.retryRound?.recorded(failedAgain),
                sent = maxOf(it.sent, report.received), uploading = 0,
                exportReady = report.exportReady, effectiveScope = report.effectiveScope,
                exportBytes = report.exportBytes, exportUploading = 0,
                directoryWarning = if (end == "done") report.warning else "",
                phase = if (stopped) SyncPhase.Stopped else when (end) {
                    "stopped" -> SyncPhase.Stopped
                    "done", "superseded" -> SyncPhase.Done
                    else -> it.phase
                },
                superseded = end == "superseded",
                message = if (terminal) reason else it.message,
                cleanup = when {
                    report.busy && !report.exportReady -> "电脑正在核对导出库"
                    report.busy -> "电脑正在核对当前一本"
                    dirty -> report.reason.ifBlank { "电脑暂存待清理" }
                    terminal && !confirmed -> waitingForCleanup
                    else -> ""
                },
            ).withStage(ids, report.staged == 1)
        }
    }

    private fun pending(report: SyncReport) {
        if (report.busy || report.dirty)
            throw TransferPaused(report.reason.ifBlank { "等待电脑核对并清理暂存文件" })
    }

    // Reconciliation is also used at startup, when the phone must never send
    // another book until the user explicitly chooses to resume.
    suspend fun reconcile(op: String, clean: Boolean = false, covers: Map<String, String> = emptyMap()): SyncReport? {
        val report = try {
            wire.action(plan, op, clean = clean, failed = state.value.results.unsentFailures(), covers = covers)
        } catch (e: ViewerFailure) {
            if (e.code != "unknown") throw e
            val known = ledger.known() || state.value.results.isNotEmpty()
            if (op == "stop" && !known && clean) {
                val message = "电脑没有本批接收记录，手机已清理暂存"
                ledger.mark("stopped", message, true)
                state.update { it.copy(message = message, cleanup = "") }
            } else if (known) {
                throw TransferPaused("电脑未找到原批次，请核对原电脑和接收记录")
            }
            return null
        }
        apply(report, clean)
        return report
    }

    suspend fun run(invitation: RequestBody?, claims: SyncClaims, scope: CoroutineScope) {
        val fresh = invitation != null
        val retry = ledger.retry()
        var report = if (fresh) null else reconcile("status", clean = true)
        if (state.value.ended) return
        if (report != null) pending(report)
        state.value.confirmScope(plan, wire.source().scope)
        if (report == null) {
            val job = currentCoroutineContext()
            val recover: (suspend () -> Unit)? = if (fresh) null else ({ verifySelection(books) })
            report = claims.submit(SyncClaim(plan.batch, plan.scope), wire, recover) {
                val body = invitation ?: invite(plan, books) { job.ensureActive() }
                wire.request(plan, body)
            }
            apply(report, false)
        }
        if (report.state == "waiting") {
            state.update { it.copy(action = "等待电脑确认") }
            report = waitForApproval(report, state.value, scope, { book, check -> files.previewCover(tree, book, check) }) {
                reconcile("status", covers = it) ?: throw SourceChanged("电脑接收请求已失效，请重新检查增量")
            }
        }
        if (state.value.ended) return
        if (report.state == "paused" || report.state == "done") {
            if (fresh) throw TransferPaused(report.reason)
            val previous = report
            report = try {
                reconcile("resume")
            } catch (e: ViewerFailure) {
                if (e.code != "occupied" || previous.state != "done") throw e
                apply(previous.copy(reason = e.message), clean = true, retryDeclined = true)
                return
            }
        }
        if (state.value.ended) return
        if (report?.state != "ready") throw TransferPaused("请先在电脑上确认接收")
        pending(report)
        ledger.accepted()
        ledger.mark("")
        state.update { it.copy(phase = SyncPhase.Sending, recovered = false, message = "", cleanup = "",
            action = "正在核对导出库") }
        sendBooks(remainingBooks(books, state.value.results, retry?.gid, state.value.activeRetry))
        state.value.requireExport()
        ledger.clean()
        val errors = state.value.results.values.filterNot { it.ok }
        val final = wire.action(plan, "finish", clean = true, failed = errors)
        apply(final, true)
        if (!state.value.ended) throw TransferPaused(final.reason.ifBlank { "等待电脑确认整批结果" })
        state.update { it.copy(current = "", next = "", action = "") }
    }

    private suspend fun verifySelection(selected: List<EhBook>) {
        val job = currentCoroutineContext()
        verifyExport(plan, selected, files.read(tree, plan.db.toUri(), plan.digest) { job.ensureActive() })
        job.ensureActive()
        wire.checkNetwork()
    }

    private suspend fun verifyAndTransferExport(queue: List<EhBook>) {
        val job = currentCoroutineContext()
        if (state.value.exportReady) {
            if (state.value.exportBytes == plan.databaseBytes) files.recheck(plan, queue) { job.ensureActive() }
            else verifySelection(queue)
        } else {
            // The upload always owns a fresh, verified, seekable copy of the
            // exact SAF stream whose digest was shown before approval.
            files.snapshot(tree, plan.db.toUri(), plan.digest) { job.ensureActive() }.use { snapshot ->
                verifyExport(plan, queue, snapshot.export)
                job.ensureActive()
                wire.checkNetwork()
                state.update { it.copy(action = "正在传输导出库", exportBytes = 0, exportUploading = 0) }
                val reply = wire.export(plan, snapshot) { sent ->
                    state.update { it.copy(exportUploading = sent,
                        action = if (sent == plan.databaseBytes) "正在核对电脑回复" else it.action) }
                }
                apply(reply, false)
                pending(reply)
                if (reply.state != "ready") throw TransferPaused(reply.reason.ifBlank { "电脑已暂停接收" })
            }
        }
        job.ensureActive()
        state.value.requireExport()
        state.value.confirmScope(plan, wire.source().scope)
    }

    private suspend fun sendBooks(queue: List<EhBook>) = coroutineScope {
        // This child interrupts compression as well as HTTP when the network,
        // desktop or grant changes. It never cleans or updates the manifest.
        val monitor = launch {
            var ticks = 0
            while (isActive) {
                delay(400)
                wire.checkNetwork()
                if (++ticks % 5 != 0) continue
                val status = wire.action(plan, "status", brief = true)
                if (status.batch != plan.batch || status.state != "ready") {
                    throw TransferPaused(status.reason.ifEmpty { "电脑已暂停接收" })
                }
                if (status.staged in 0..1) state.update { it.copy(desktopStaged = status.staged) }
            }
        }
        var ahead: Deferred<Result<File>>? = null
        try {
            // Desktop confirmation can take an arbitrarily long time. Reopen
            // the chosen DB and check the top-level folders after approval.
            verifyAndTransferExport(queue)
            for ((index, book) in queue.withIndex()) {
                ensureActive()
                state.value.requireExport()
                val future = ahead
                ahead = null
                state.update {
                    it.copy(current = book.gid, next = "", action = if (book.transfer) "正在压缩" else "正在建档")
                }
                val zip = try {
                    if (book.transfer) {
                        val prepared = future?.await()
                        val file = if (prepared?.exceptionOrNull() is NoSpace) {
                            // A speculative ZIP ran out of space. The previous
                            // ZIP is now gone, so retry as a serial transfer.
                            release(book)
                            prepare(book)
                        } else prepared?.getOrThrow() ?: prepare(book)
                        ledger.verify(book.gid, file)
                        archive.verify(tree, book)
                        file
                    } else null
                } catch (e: Exception) {
                    ensureActive()
                    if (e is NoSpace || e is SourceChanged || e is PendingCleanup || e is SecurityException) throw e
                    val failed = SyncResult(book.gid, false, safeReason(e, "无法压缩手机原件"), local = true)
                    val failedAgain = state.value.activeRetry?.failure(failed)
                    ledger.receipts(listOf(failed), failedAgain = failedAgain)
                    state.update { it.copy(results = it.results + (book.gid to failed),
                        retryRound = it.retryRound?.recorded(failedAgain)) }
                    release(book)
                    val updated = reconcile("failed") ?: throw TransferPaused("等待电脑记录本书失败原因")
                    if (updated.state != "ready" || state.value.results[book.gid]?.local == true)
                        throw TransferPaused(updated.reason.ifBlank { "等待电脑核对本书失败原因" })
                    pending(updated)
                    continue
                }
                ensureActive()
                wire.checkNetwork()
                val next = queue.getOrNull(index + 1)
                if (zip != null && next != null && next.transfer && next.bytes >= 0 && archive.room(next)) {
                    state.update { it.copy(next = next.gid) }
                    ahead = async { runCatching { prepare(next) } }
                }
                ledger.inFlight(book.gid)
                if (zip != null) {
                    state.update { it.copy(action = "正在传输") }
                }
                val report = wire.book(plan, book, zip) { n -> state.update { it.copy(uploading = n) } }
                apply(report, false, attempted = book.gid)
                if (zip != null) release(book)
                if (report.state != "ready") throw TransferPaused(report.reason.ifBlank { "电脑已暂停接收" })
                pending(report)
                if (report.results.singleOrNull()?.gid != book.gid) throw TransferPaused("等待电脑核对本书回执")
            }
        } finally {
            monitor.cancel()
            ahead?.cancel()
        }
    }

    private suspend fun prepare(book: EhBook): File = archive.prepare(tree, book) {
        val count = ledger.staged().size
        state.update { it.copy(staged = count) }
    }

    private fun release(book: EhBook) {
        ledger.release(book.gid)
        val staged = ledger.staged()
        state.update { it.withStage(staged, it.desktopStaged != 0) }
    }
}

internal fun safeReason(e: Exception, fallback: String): String = when (e) {
    is CancellationException -> throw e
    is SecurityException -> "手机读取权限已失效，请重新选择下载目录和导出库"
    is ViewerFailure -> e.message
    is IOException -> e.message?.takeIf { it.any { c -> c in '一'..'龥' } }?.take(300) ?: fallback
    else -> fallback
}
