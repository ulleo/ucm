package com.ulleo.ucm.viewer.sync

import android.app.Application
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.os.SystemClock
import android.provider.OpenableColumns
import androidx.core.content.edit
import com.ulleo.ucm.viewer.Device
import com.ulleo.ucm.viewer.Login
import com.ulleo.ucm.viewer.ViewerFailure
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.RequestBody
import java.security.MessageDigest
import java.util.UUID

internal suspend fun stopAndRemember(worker: Job?, release: () -> Unit, remember: () -> Unit): Boolean {
    // Even if storage is full, a confirmed stop must close the active
    // transfer and must never permit the following book to start.
    worker?.cancel()
    release()
    val saved = runCatching(remember).isSuccess
    worker?.join()
    return saved
}

// Process-scoped, separate from reading and from the Activity. User controls
// are serialized. At most one worker may own the database copy or any ZIPs.
internal class EhSync private constructor(private val context: Application) {
    companion object {
        const val openAction = "com.ulleo.ucm.viewer.OPEN_EH_SYNC"
        private var instance: EhSync? = null
        @Synchronized fun current(): EhSync? = instance
        @Synchronized fun get(context: Context) = instance ?: EhSync(context.applicationContext as Application).also { instance = it }

        // Login storage may change before the phone UI starts (e.g. when
        // deleting the only saved connection without LAN permission).
        suspend fun endStoredGrant(context: Context, session: Login) = withContext(NonCancellable + Dispatchers.IO) {
            val sync = current() ?: if (context.getDatabasePath(syncLedgerName).isFile) get(context) else return@withContext
            val saved = CompletableDeferred<Unit>()
            sync.enqueue {
                try {
                    sync.retireGrant(session)
                } finally {
                    saved.complete(Unit)
                }
            }
            saved.await()
        }
    }

    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private val controls = Channel<suspend () -> Unit>(Channel.UNLIMITED)
    private val mutable = MutableStateFlow(SyncState())
    val state = mutable.asStateFlow()
    private val ledger = SyncLedger(context)
    private val files = EhFiles(context)
    private val archive = SyncArchive(context, files, ledger)
    private val prefs = context.getSharedPreferences("eh-source", Context.MODE_PRIVATE)
    private var worker: Job? = null
    private var login: Login? = null
    @Volatile private var plan: SyncPlan? = null
    @Volatile private var preparing: SyncPlan? = null
    private var draft: SyncDraft? = null
    val currentBatch get() = plan?.batch ?: preparing?.batch
    @Volatile private var tree: Uri? = null
    private var db: Uri? = null
    private var previewScope = ""
    private var digest = ""
    @Volatile private var visible = false
    @Volatile private var lastActivity = 0L
    private val claims: SyncClaims = SyncClaims(scope, ::activeClaim, ::claimLost)

    fun previewActivity() { lastActivity = SystemClock.elapsedRealtime() }

    fun previewVisible(value: Boolean) = enqueue {
        visible = value
        if (value) previewActivity()
        else if (state.value.phase == SyncPhase.Preview) claims.release()
    }

    private fun activeClaim() =
        state.value.phase.holdClaim(visible, SystemClock.elapsedRealtime() - lastActivity)

    private fun claimLost(slot: SyncClaim, error: Exception?) = enqueue {
        if (state.value.phase !in setOf(SyncPhase.Checking, SyncPhase.Preview, SyncPhase.Preparing)) return@enqueue
        if (claims.current !== slot || error == null && activeClaim()) return@enqueue
        claims.release()
        if (error == null) return@enqueue
        val reason = safeReason(error, "与电脑的连接已中断，请检查 Wi-Fi 后重试")
        when (state.value.phase) {
            SyncPhase.Checking -> {
                worker?.cancelAndJoin()
                setup(reason)
            }
            SyncPhase.Preparing -> {
                worker?.cancelAndJoin()
                returnToPreview(reason)
            }
            SyncPhase.Preview -> mutable.update { it.copy(message = reason) }
            else -> Unit
        }
    }

    init {
        scope.launch(Dispatchers.Main) {
            state.clearEndedActions { EhSyncService.removeIdleAction(context) }
        }
        scope.launch {
            guarded { restore() }
            for (next in controls) guarded(next)
        }
        scope.launch {
            while (isActive) {
                delay(12_000)
                val view = state.value
                if (view.ended && view.cleanup.isNotBlank() || view.unfinished && !view.running ||
                    !view.running && view.previous.any { it.waiting }) refresh()
            }
        }
    }

    private suspend fun guarded(action: suspend () -> Unit) {
        try {
            action()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update { it.copy(message = safeReason(e, "无法保存同步进度，请检查手机可用空间")) }
        }
    }

    private fun enqueue(action: suspend () -> Unit) { controls.trySend(action) }

    private fun restore() {
        val saved = ledger.load()
        plan = saved?.plan
        if (saved == null) {
            ledger.clearSelection()
            draft = ledger.draft()
        }
        val inputs = plan ?: draft?.plan
        tree = (inputs?.tree ?: prefs.getString("tree", null))?.let(Uri::parse)
        db = inputs?.db?.let(Uri::parse)
        val clean = cleanup()
        val current = SyncState(directory = label(tree), database = inputs?.databaseName.orEmpty().ifBlank {
            label(db).substringAfterLast('/')
        }, previous = ledger.pending())
        mutable.value = if (saved == null) current.copy(message = clean) else {
            val results = saved.results
            current.copy(
                phase = when (saved.terminal) {
                    "stopped", "unverified" -> SyncPhase.Stopped
                    "done", "superseded" -> SyncPhase.Done
                    else -> SyncPhase.Offline
                },
                computer = saved.plan.computer, workspace = saved.plan.workspace, download = saved.plan.download,
                books = saved.books, results = results, selected = saved.books.mapTo(mutableSetOf()) { it.gid },
                message = saved.reason.ifBlank { if (saved.terminal.isEmpty()) "等待原电脑连接" else "" },
                authorizationEnded = saved.terminal == "unverified",
                cleanup = clean.ifBlank { if (saved.acknowledged || saved.terminal == "unverified") "" else waitingForCleanup },
                sent = saved.received, retryRound = ledger.retryRound(saved.retry),
                databaseBytes = saved.plan.databaseBytes, exportReady = saved.export.ready,
                effectiveScope = saved.export.scope, exportBytes = saved.export.bytes,
                directoryWarning = if (saved.terminal == "done") saved.export.warning else "",
                superseded = saved.terminal == "superseded",
                recovered = saved.terminal.isEmpty(), current = saved.inFlight,
            ).withStage(ledger.staged(), saved.desktopStaged > 0)
        }
    }

    private fun cleanup(): String {
        val dbClean = runCatching { files.discardDatabase() }.isSuccess
        val zipClean = runCatching { ledger.clean() }.isSuccess
        return if (dbClean && zipClean) "" else PendingCleanup().message.orEmpty()
    }

    private fun label(uri: Uri?): String = uri?.lastPathSegment?.substringAfter(':')?.ifBlank { "已选择目录" }.orEmpty()

    private fun owner(connection: Login): String =
        connection.computer().id + MessageDigest.getInstance("SHA-256").digest(connection.token.encodeToByteArray()).toHexString()

    private fun connection(): Login = login ?: throw ViewerFailure("offline", "请先连接原电脑")

    private fun requireOwner(session: Login) {
        if (plan?.let { it.owner != owner(session) } == true) {
            throw ViewerFailure("offline", "请连接原电脑并使用原授权，或终止本批后重新检查增量")
        }
    }

    private fun wire(): SyncWire {
        val current = connection()
        requireOwner(current)
        return SyncWire(context, current)
    }

    private fun transfer(batch: SyncPlan, wire: SyncWire) =
        SyncTransfer(batch, ledger, wire, files, archive, mutable)

    private suspend fun flushPending(link: SyncWire) {
        for (old in state.value.previous) {
            if (!old.canReconcile(owner(connection()))) continue
            val next = try {
                val op = if (old.terminal == "stopped") "stop" else "status"
                old.reconcile(link.action(old.plan, op, clean = true, failed = old.results.unsentFailures()))
            } catch (e: ViewerFailure) {
                if (e.code != "unknown" || old.known) throw e
                old.copy(acknowledged = true)
            }
            ledger.reconcile(old, next)
            mutable.update { it.copy(previous = ledger.pending()) }
            if (!next.acknowledged) throw TransferPaused("请等待电脑核对并清理上次同步")
        }
    }

    fun viewed(batch: String, confirmedLocalOnly: Boolean = false) = enqueue {
        ledger.viewed(batch, confirmedLocalOnly)
        mutable.update { it.copy(previous = ledger.pending()) }
    }

    // A worker must not wait for a command that joins the worker itself.
    private fun authorizationEnded(session: Login) = enqueue { retireGrant(session) }

    private suspend fun retireGrant(session: Login) {
        val key = owner(session)
        val active = plan?.owner == key
        if (active || login?.let(::owner) == key) {
            claims.cancelWorker(worker)
            preparing = null
        }
        if (login?.let(::owner) == key) login = null
        ledger.authorizationEnded(key)
        if (active) restore()
        else mutable.update { it.copy(previous = ledger.pending()) }
    }

    fun connect(next: Login?) = enqueue {
        val previous = login
        if (previous != null && next != null && previous.root.contentEquals(next.root) &&
            previous.token == next.token && previous.address == next.address &&
            previous.session.library.workspaceId == next.session.library.workspaceId && previous.useBackup == next.useBackup) {
            login = next
            return@enqueue
        }
        claims.cancelWorker(worker)
        preparing = null
        if (plan != null && state.value.running) paused("连接已变化，请重新核对原电脑", offline = true)
        login = next
        if (plan == null) {
            if (next != null && draft?.plan?.let { it.owner != owner(next) } == true) forgetDraft()
            setup()
            mutable.update { it.copy(computer = next?.computerName.orEmpty(), available = false, workspace = "", download = "") }
        }
        refreshNow()
    }

    fun refresh() = enqueue {
        if (!state.value.running && worker?.isActive != true) refreshNow()
    }

    private fun refreshNow() {
        if (state.value.stopPending) return
        if (state.value.authorizationEnded) {
            if (state.value.cleanup.isNotBlank()) {
                val local = cleanup()
                val staged = ledger.staged()
                mutable.update { it.copy(cleanup = local).withStage(staged, it.desktopStaged > 0) }
            }
            return
        }
        val batch = plan
        val finished = state.value.ended && state.value.cleanup.isBlank()
        if (finished && state.value.previous.none { it.waiting }) return
        worker = scope.launch {
            try {
                // A disconnected peer must not keep local files alive, even
                // when cleanup is retried after an offline termination.
                if (batch != null && state.value.cleanup.isNotBlank()) {
                    val local = cleanup()
                    val staged = ledger.staged()
                    mutable.update { it.copy(cleanup = local.ifBlank { waitingForCleanup })
                        .withStage(staged, it.desktopStaged > 0) }
                }
                val link = SyncWire(context, connection())
                flushPending(link)
                if (finished) return@launch
                requireOwner(connection())
                if (batch != null) {
                    val command = if (state.value.phase == SyncPhase.Stopped) "stop" else "pause"
                    syncIdle(batch, link, command)
                } else {
                    val source = link.source()
                    currentCoroutineContext().ensureActive()
                    if (draft?.plan?.let { it.scope != source.scope } == true) forgetDraft()
                    if (previewScope.isNotEmpty() && source.scope != previewScope) setup("电脑下载目录已变化，请重新检查增量")
                    mutable.update { it.copy(
                        available = true, workspace = source.workspace, download = source.download, empty = source.empty,
                        message = when {
                            draft != null && it.phase == SyncPhase.Setup && (!it.available || it.message.isBlank()) ->
                                "上次准备未完成，点「检查增量」重新比对并恢复勾选"
                            !it.available -> ""
                            else -> it.message
                        },
                    ) }
                }
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                if (batch != null && login?.let { owner(it) } != batch.owner) {
                    if (!state.value.ended) paused("请连接原电脑并使用原授权，或终止本批后重新检查增量", offline = true)
                    return@launch
                }
                handleIdleError(e)
            }
        }
    }

    private fun handleIdleError(e: Exception) {
        val reason = safeReason(e, "等待电脑连接，请检查 Wi-Fi 和远程阅读服务")
        if (e is ViewerFailure && e.code == "unauthorized") {
            login?.let(::authorizationEnded)
            if (plan != null) return
        }
        if (plan == null) {
            claims.release()
            if (e is SecurityException || e is ViewerFailure && e.code in setOf("unauthorized", "source", "changed")) {
                setup(reason)
            }
            mutable.update { it.copy(available = false, message = reason) }
        } else if (e is SourceChanged) {
            stopLocally(reason)
        } else if (!state.value.ended) {
            paused(reason, offline = e !is ViewerFailure || e.code != "unavailable")
        }
    }

    private suspend fun syncIdle(batch: SyncPlan, link: SyncWire, command: String) {
        val clean = cleanup()
        val report = transfer(batch, link).reconcile(command, clean.isBlank())
        val view = state.value
        if (!view.ended) {
            val message = view.idleMessage(report)
            mutable.update { it.copy(available = true, phase = SyncPhase.Paused, message = message,
                cleanup = if (report == null) clean else it.cleanup) }
        }
        if (clean.isNotEmpty()) mutable.update { it.copy(cleanup = clean) }
    }

    fun directory(uri: Uri) = choose(uri, true)
    fun database(uri: Uri) = choose(uri, false)

    private fun choose(uri: Uri, directory: Boolean) = enqueue {
        if (plan != null || preparing != null) return@enqueue
        worker?.cancelAndJoin()
        val previous = if (directory) tree else db
        context.contentResolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
        if (draft != null) {
            ledger.saveDraft(null)
            draft = null
        }
        val name = if (directory) label(uri) else runCatching {
            context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
                if (it.moveToFirst()) it.getString(0) else null
            }
        }.getOrNull().orEmpty().ifBlank { label(uri).substringAfterLast('/') }
        setup()
        if (directory) {
            tree = uri
            prefs.edit { putString("tree", uri.toString()) }
            mutable.update { it.copy(directory = name) }
        } else {
            db = uri
            mutable.update { it.copy(database = name) }
        }
        if (previous != uri) releasePermission(previous)
    }

    private fun releasePermission(uri: Uri?) {
        if (uri != null) runCatching {
            context.contentResolver.releasePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
        }
    }

    private fun forgetDraft() {
        ledger.saveDraft(null)
        draft = null
        releasePermission(db)
        db = null
        mutable.update { it.copy(database = "") }
    }

    private fun inputs(view: SyncState) =
        SyncPlan(claims.current?.batch ?: UUID.randomUUID().toString(), owner(connection()), view.computer, view.workspace, view.download,
            previewScope, checkNotNull(tree).toString(), checkNotNull(db).toString(), digest,
            view.database, view.databaseBytes)

    fun preview() = enqueue {
        if (plan != null || preparing != null) return@enqueue
        val folder = tree ?: return@enqueue
        val database = db ?: return@enqueue
        worker?.cancelAndJoin()
        setup()
        mutable.update { it.copy(phase = SyncPhase.Checking) }
        worker = scope.launch {
            try {
                val link = wire()
                val source = link.source()
                flushPending(link)
                val slot = SyncClaim(UUID.randomUUID().toString(), source.scope)
                claims.reserve(slot, link)
                val export = files.read(folder, database) { ensureActive() }
                ensureActive()
                val rows = export.books.chunked(256).flatMap { part -> compareBooks(part, link.preview(slot, part)) }
                ensureActive()
                previewScope = source.scope
                digest = export.digest
                val original = inputs(state.value.copy(databaseBytes = export.bytes))
                original.export.validate()
                val restored = draft?.matching(original, rows)
                previewActivity()
                // The first interactive list depends only on GID comparison.
                // Statistics never open an original or block a selection.
                mutable.update { it.preview(rows, restored).copy(
                    databaseBytes = export.bytes,
                    empty = source.empty, workspace = source.workspace, download = source.download,
                    message = if (restored == null) "" else "已恢复 ${restored.size} 本勾选，请核对清单后重新请求",
                ) }
                if (!visible) claims.release()
                statistics(folder)
            } catch (e: Exception) {
                ensureActive()
                setup(safeReason(e, "请检查导出库、手机目录和电脑连接"))
            }
        }
    }

    private suspend fun statistics(folder: Uri) {
        val job = currentCoroutineContext()
        val view = state.value
        val rows = view.books.toMutableList()
        var last = System.nanoTime()
        for (index in view.checked until rows.size) {
            job.ensureActive()
            val book = rows[index]
            if (book.transfer) rows[index] = try {
                book.withSizes(files.files(folder, book) { job.ensureActive() })
            } catch (error: Exception) {
                job.ensureActive()
                if (error is SecurityException) {
                    setup(safeReason(error, "手机读取权限已失效"))
                    return
                }
                book.copy(kind = "skip", reason = safeReason(error, "手机原件无法读取"))
            }
            if (index == rows.lastIndex || System.nanoTime() - last > 200_000_000L) {
                job.ensureActive()
                val snapshot = rows.toList()
                mutable.update {
                    if (it.phase == SyncPhase.Preview) it.preview(snapshot, it.selected).copy(checked = index + 1)
                    else it
                }
                last = System.nanoTime()
            }
        }
    }

    fun back() = enqueue {
        if (plan != null || preparing != null) return@enqueue
        claims.cancelWorker(worker)
        if (draft != null) {
            ledger.saveDraft(null)
            draft = null
        }
        setup()
    }

    private fun setup(message: String = "") {
        claims.release()
        previewScope = ""
        digest = ""
        mutable.update { it.copy(
            phase = SyncPhase.Setup, books = emptyList(), checked = 0, selected = emptySet(), message = message,
            action = "", current = "", prepared = 0, preparedBytes = 0,
            databaseBytes = -1,
        ) }
    }

    fun select(gids: Set<String>, checked: Boolean) = enqueue {
        previewActivity()
        mutable.update { it.select(gids, checked) }
    }

    suspend fun thumbnail(gid: String): Bitmap? = withContext(Dispatchers.IO) {
        val folder = tree ?: return@withContext null
        val book = state.value.books.firstOrNull { it.gid == gid } ?: return@withContext null
        files.thumbnail(folder, book)
    }

    fun start(expected: Set<String>) = enqueue {
        if (state.value.phase != SyncPhase.Preview || plan != null) return@enqueue
        worker?.cancelAndJoin()
        val view = state.value
        if (view.phase != SyncPhase.Preview || !view.available) return@enqueue
        val books = view.choice()
        if (expected != view.selected || books.size != expected.size || view.databaseBytes <= 0) {
            returnToPreview("清单已变化，请核对勾选后重新请求")
            return@enqueue
        }
        if (books.size > 20_000) {
            returnToPreview("每批最多选择 20,000 本")
            return@enqueue
        }
        val batch = inputs(view)
        preparing = batch
        mutable.update { it.copy(phase = SyncPhase.Preparing, action = "正在核对清单", message = "",
            prepared = 0, preparedBytes = 0, current = "") }
        worker = scope.launch {
            try {
                context.startForegroundService(Intent(context, EhSyncService::class.java))
                val snapshot = SyncDraft(batch, books.associate { it.gid to it.kind })
                ledger.saveDraft(snapshot)
                draft = snapshot
                if (cleanup().isNotEmpty()) throw PendingCleanup()
                val link = wire()
                flushPending(link)
                if (link.source().scope != batch.scope) throw SourceChanged("工作库或电脑下载目录已变化，请重新检查增量")
                val slot = SyncClaim(batch.batch, batch.scope)
                claims.reserve(slot, link)
                checkMetadata(batch, books) { ensureActive() }
                val folder = checkNotNull(tree)
                val bound = prepareSelection(books, folder, link, slot)
                mutable.update { it.copy(action = "正在复核导出库", current = "") }
                verifyExport(batch, bound, files.read(folder, checkNotNull(db), batch.digest) { ensureActive() })
                val body = invite(batch, bound) { ensureActive() }
                ensureActive()
                link.checkNetwork()
                mutable.update { it.copy(action = "正在保存清单") }
                ledger.stageSelection(bound) { ensureActive() }
                ensureActive()
                // Cancellation and activation share the controller queue. A
                // canceled worker cannot start an old selection or replace a
                // newer draft, even if it finished an HTTP call concurrently.
                enqueue {
                    if (preparing !== batch) return@enqueue
                    try {
                        ledger.activate(batch)
                    } catch (e: Exception) {
                        returnToPreview(safeReason(e, "无法保存本批清单，请检查手机可用空间"))
                        return@enqueue
                    }
                    plan = batch
                    draft = null
                    preparing = null
                    mutable.update { it.copy(books = bound) }
                    send(batch, body, view)
                }
            } catch (e: Exception) {
                ensureActive()
                val gid = (e as? InventoryIssue)?.gid ?: state.value.current
                val reason = safeReason(e, "无法完成准备，请检查手机原件、电脑连接和可用空间")
                enqueue {
                    if (preparing !== batch) return@enqueue
                    if (e is InventoryIssue) mutable.update { it.excluding(e) }
                    if (e is SecurityException) {
                        preparing = null
                        setup(reason)
                    } else returnToPreview(if (gid.isBlank() || reason.contains("GID $gid")) reason else "GID $gid · $reason")
                    if (e is InventoryIssue) draft?.let { old ->
                        val corrected = old.copy(selected = old.selected - e.gid)
                        draft = corrected
                        ledger.saveDraft(corrected)
                    }
                }
            }
        }
    }

    private suspend fun prepareSelection(
        books: List<EhBook>, folder: Uri, link: SyncWire, slot: SyncClaim,
    ): List<EhBook> = coroutineScope {
        // A register read can take minutes. Don't wait for the response or a
        // read timeout to cancel the pinned connection after leaving Wi-Fi.
        val monitor = launch {
            while (isActive) {
                delay(500)
                link.checkNetwork()
            }
        }
        var bytes = 0L
        var processed = 0
        var last = System.nanoTime()
        fun current(book: EhBook) {
            mutable.update { it.copy(prepared = processed, preparedBytes = bytes, current = book.gid,
                action = if (book.transfer) "正在核对手机原件" else "正在核对电脑原件") }
            last = System.nanoTime()
        }
        try {
            val pending = books.count { it.transfer && it.fingerprint.isEmpty() }
            var checked = 0
            val bound = bindSelection(books, inventory = { book ->
                checked++
                mutable.update { it.copy(current = book.gid, action = "正在检查所选目录 $checked / $pending") }
                files.files(folder, book) { ensureActive() }
            }, bind = { book ->
                current(book)
                files.bind(folder, book, onBytes = { count ->
                    bytes += count
                    if (System.nanoTime() - last > 200_000_000L) current(book)
                }) { ensureActive() }.also { processed++ }
            }, register = { book ->
                current(book)
                link.prepare(slot, book).also { processed++ }
            })
            mutable.update { it.copy(prepared = processed, preparedBytes = bytes) }
            bound
        } finally {
            monitor.cancel()
        }
    }

    private fun returnToPreview(reason: String) {
        claims.release()
        preparing = null
        mutable.update { it.copy(phase = SyncPhase.Preview, current = "", action = "", message = reason,
            prepared = 0, preparedBytes = 0) }
        ledger.clearSelection()
        val folder = tree ?: return
        if (state.value.checked < state.value.books.size) worker = scope.launch { statistics(folder) }
    }

    fun cancelPreparation() = enqueue { cancelNow() }

    private suspend fun cancelNow() {
        if (preparing == null) return
        claims.cancelWorker(worker)
        returnToPreview("已取消准备，勾选已保留")
    }

    fun resume() = retryFailed(null)
    fun retry(gid: String) = retryFailed(gid)

    private fun retryFailed(gid: String?) = enqueue {
        val batch = plan ?: return@enqueue
        val view = state.value
        if (view.running || view.stopPending || view.phase == SyncPhase.Stopped || view.superseded || view.ended && view.failed == 0) return@enqueue
        if (gid != null && (!view.ended || view.results[gid]?.ok != false)) return@enqueue
        worker?.cancelAndJoin()
        if (state.value.superseded || state.value.phase == SyncPhase.Stopped) return@enqueue
        if (view.ended) ledger.requestRetry(gid)
        send(batch)
    }

    private fun send(batch: SyncPlan, invitation: RequestBody? = null, preview: SyncState? = null) {
        val retry = if (invitation == null) ledger.retryRound(ledger.retry()) else null
        mutable.update { it.copy(phase = SyncPhase.Waiting, action = "正在核对清单", message = "",
            directoryWarning = "", retryRound = retry) }
        worker = scope.launch {
            try {
                if (invitation == null) context.startForegroundService(Intent(context, EhSyncService::class.java))
                if (cleanup().isNotEmpty()) throw PendingCleanup()
                val link = wire()
                flushPending(link)
                val transfer = transfer(batch, link)
                transfer.run(invitation, claims, scope)
                if (state.value.ended && state.value.cleanup.isNotEmpty()) {
                    syncIdle(batch, link, if (state.value.phase == SyncPhase.Stopped) "stop" else "status")
                }
            } catch (e: Exception) {
                ensureActive()
                claims.release()
                val reason = safeReason(e, "连接中断，请重新连接原电脑后继续同步")
                if (e is ViewerFailure && e.code == "occupied" && preview != null && !ledger.known()) {
                    enqueue {
                        if (plan !== batch || state.value.phase != SyncPhase.Waiting) return@enqueue
                        val original = SyncDraft(batch, preview.choice().associate { it.gid to it.kind })
                        ledger.rejected(original)
                        draft = original
                        plan = null
                        mutable.update { preview.copy(previous = it.previous) }
                        returnToPreview(reason)
                    }
                    return@launch
                }
                if (e is ViewerFailure && e.code == "unauthorized") {
                    login?.let(::authorizationEnded)
                    return@launch
                }
                val invalid = e is SourceChanged || e is SecurityException ||
                    e is ViewerFailure && e.code in setOf("source", "changed", "invalid")
                if (invalid) stopLocally(reason)
                else if (!state.value.ended) paused(reason, offline = e !is TransferPaused && e !is NoSpace &&
                    e !is PendingCleanup && !(e is ViewerFailure && e.code in setOf("unavailable", "occupied", "retry")))
                try {
                    if (state.value.stopPending) wire().action(batch, "stop")
                    else syncIdle(batch, wire(), if (state.value.phase == SyncPhase.Stopped) "stop" else "pause")
                } catch (_: Exception) {
                    ensureActive()
                }
            } finally {
                claims.release()
            }
        }
    }

    private fun paused(reason: String, offline: Boolean) {
        val clean = cleanup()
        mutable.update { it.copy(
            phase = if (offline) SyncPhase.Offline else SyncPhase.Paused,
            available = !offline, message = reason, action = "", next = "", uploading = 0, exportUploading = 0,
            cleanup = clean.ifBlank { if (it.desktopStaged > 0) waitingForCleanup else "" },
        ).withStage(ledger.staged(), it.desktopStaged > 0) }
    }

    private fun stopLocally(reason: String, saved: Boolean = runCatching { ledger.mark("stopped", reason) }.isSuccess) {
        val clean = cleanup()
        val staged = runCatching { ledger.staged() }.getOrNull()
        mutable.update {
            val next = it.copy(phase = if (saved) SyncPhase.Stopped else SyncPhase.Paused, stopPending = !saved,
                directoryWarning = "",
                message = if (saved) reason else "传输已停止，终止记录尚未保存。请检查手机可用空间后重试终止。",
                action = "", next = "", uploading = 0, exportUploading = 0,
                cleanup = clean.ifBlank { waitingForCleanup })
            if (staged == null) next else next.withStage(staged, it.desktopStaged > 0)
        }
    }

    fun terminate() = enqueue {
        val batch = plan ?: return@enqueue
        if (!state.value.unfinished) return@enqueue
        val reason = "本批已终止，已同步的漫画会保留"
        val saved = stopAndRemember(worker, claims::release) { ledger.mark("stopped", reason) }
        stopLocally(reason, saved)
        if (saved) refreshNow() else worker = scope.launch {
            // Best effort only. Keep the local retry prompt until both the
            // decision and any final receipts can be durably reconciled.
            runCatching { wire().action(batch, "stop") }
        }
    }

    fun pause() = enqueue {
        if (preparing != null) {
            cancelNow()
            return@enqueue
        }
        if (plan == null || !state.value.running) return@enqueue
        claims.cancelWorker(worker)
        if (!state.value.ended) paused("已暂停，继续时将重新处理当前这一本", false)
        refreshNow()
    }

    fun reset(keepResults: Boolean = false) = enqueue {
        val batch = plan ?: return@enqueue
        if (!state.value.ended) return@enqueue
        worker?.cancelAndJoin()
        val pending = cleanup()
        if (pending.isNotBlank()) {
            mutable.update { it.copy(cleanup = pending) }
            return@enqueue
        }
        // The peer might have responded while we were joining the worker.
        // A reselect gesture never means the user saw that final receipt.
        ledger.dismiss(batch, keepResults)
        plan = null
        releasePermission(db)
        db = null
        EhSyncService.dismiss(context)
        mutable.value = SyncState(computer = login?.computerName.orEmpty(), directory = label(tree), previous = ledger.pending())
        setup()
        refreshNow()
    }

    fun notificationAction(batch: String?, command: String?) = enqueue {
        if (batch == null || batch != currentBatch) return@enqueue
        if (command == "cancel") cancelNow()
        if (command == "pause") pause()
        if (command == "resume" && state.value.unfinished && !state.value.running) {
            if (login == null) login = Device(context).restore() as? Login
            resume()
        }
    }
}
