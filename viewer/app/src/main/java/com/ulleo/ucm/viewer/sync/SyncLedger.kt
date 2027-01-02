package com.ulleo.ucm.viewer.sync

import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import android.system.ErrnoException
import android.system.Os
import android.system.OsConstants
import androidx.core.database.sqlite.transaction
import com.ulleo.ucm.viewer.protocol
import kotlinx.serialization.Serializable
import java.io.File
import java.io.IOException
import java.util.UUID

@Serializable
internal data class SyncPlan(
    val batch: String,
    val owner: String,
    val computer: String,
    val workspace: String,
    val download: String,
    val scope: String,
    val tree: String,
    val db: String,
    val digest: String,
    val databaseName: String = "",
    val databaseBytes: Long = -1,
) {
    val export get() = ExportDescriptor(databaseName, databaseBytes, digest)
}

@Serializable
internal data class ExportReceipt(
    val ready: Boolean = false,
    val bytes: Long = 0,
    val scope: String = "",
    val warning: String = "",
)

// A preparation interrupted before a request does not have a desktop batch.
// Only restore checkboxes after matching the original inputs and classifying
// the books again. Neither the identity nor the digest of a book is reused.
@Serializable
internal data class SyncDraft(val plan: SyncPlan, val selected: Map<String, String>) {
    fun matching(current: SyncPlan, rows: List<EhBook>): Set<String> {
        if (plan.owner != current.owner || plan.scope != current.scope || plan.db != current.db ||
            plan.tree != current.tree || plan.digest != current.digest) return emptySet()
        return rows.filter { it.selectable && it.kind == selected[it.gid] }.mapTo(mutableSetOf()) { it.gid }
    }
}

internal data class SavedSync(
    val plan: SyncPlan,
    val books: List<EhBook>,
    val results: Map<String, SyncResult>,
    val terminal: String,
    val reason: String,
    val acknowledged: Boolean,
    val inFlight: String,
    val received: Long,
    val retry: RetrySelection?,
    val export: ExportReceipt,
    val desktopStaged: Int,
)

// A pending retry must survive a pause even before the desktop switches
// from "done" to "ready". An all-failures retry has a null gid.
@Serializable
internal data class RetrySelection(val gid: String?, val opening: Boolean = true)

internal const val lostGrantMessage = "本机已无法使用原登录，只能查看已知结果。请在原电脑核对接收和清理状态。若本批仍未结束，请在原电脑上终止。"

internal data class DeferredSync(
    val plan: SyncPlan,
    val terminal: String,
    val gids: Set<String>,
    val results: Map<String, SyncResult>,
    val received: Long,
    val known: Boolean,
    val acknowledged: Boolean,
    val export: ExportReceipt = ExportReceipt(),
) {
    val exportReady get() = export.ready
    val exportBytes get() = export.bytes
    val warning get() = if (terminal == "done") export.warning else ""
    val folded get() = terminal == "local"
    val localOnly get() = terminal == "unverified" || folded
    val waiting get() = !acknowledged && !localOnly
    fun canReconcile(owner: String) = waiting && plan.owner == owner

    fun reconcile(report: SyncReport): DeferredSync {
        check(!localOnly)
        if (report.batch != plan.batch) throw IOException("电脑回执批次不匹配")
        val selection = gids.ifEmpty { report.results.mapTo(mutableSetOf()) { it.gid } }
        val merged = mergedResults(results, selection, report.results)
        return copy(gids = selection, results = merged, received = maxOf(received, report.received),
            export = report.exportReceipt,
            known = true, acknowledged = report.acknowledged(merged))
    }
}

internal class PendingCleanup : IOException("手机暂存待清理，请检查可用空间及文件占用后重试")

internal fun temporaryIdentity(root: File, file: File): String? {
    if (!OsConstants.S_ISDIR(Os.lstat(root.path).st_mode)) throw PendingCleanup()
    if (file.parentFile != root || file.canonicalFile != File(root.canonicalFile, file.name)) throw PendingCleanup()
    val info = try {
        Os.lstat(file.path)
    } catch (error: ErrnoException) {
        if (error.errno == OsConstants.ENOENT) return null
        throw PendingCleanup()
    }
    if (!OsConstants.S_ISREG(info.st_mode) || info.st_nlink != 1L) throw PendingCleanup()
    return "${info.st_dev}:${info.st_ino}"
}

internal const val syncLedgerName = "eh-sync.db"

// One row per book, so accepting a ZIP never rewrites a several-thousand-book
// manifest. The process may die between any of the durable steps below.
internal class SyncLedger(context: Context) : SQLiteOpenHelper(context, syncLedgerName, null, 5) {
    private val root = context.noBackupFilesDir

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL("CREATE TABLE plan(body TEXT, terminal TEXT DEFAULT '', reason TEXT DEFAULT '', ack INTEGER DEFAULT 0, sending TEXT DEFAULT '')")
        db.execSQL("CREATE TABLE books(gid TEXT UNIQUE, body TEXT, receipt TEXT)")
        db.execSQL("CREATE TABLE stage(gid TEXT PRIMARY KEY, name TEXT UNIQUE, owner TEXT)")
        db.execSQL("CREATE TABLE outbox(batch TEXT PRIMARY KEY, body TEXT, terminal TEXT)")
        onUpgrade(db, 1, 5)
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        if (oldVersion < 2) {
            db.execSQL("ALTER TABLE plan ADD COLUMN received INTEGER NOT NULL DEFAULT 0")
            db.execSQL("ALTER TABLE plan ADD COLUMN known INTEGER NOT NULL DEFAULT 1")
            db.execSQL("ALTER TABLE plan ADD COLUMN retry TEXT")
            db.execSQL("ALTER TABLE outbox ADD COLUMN received INTEGER NOT NULL DEFAULT 0")
            db.execSQL("ALTER TABLE outbox ADD COLUMN known INTEGER NOT NULL DEFAULT 1")
            db.execSQL("ALTER TABLE outbox ADD COLUMN ack INTEGER NOT NULL DEFAULT 0")
            db.execSQL("CREATE TABLE outbox_books(batch TEXT,gid TEXT,receipt TEXT,PRIMARY KEY(batch,gid))")
        }
        if (oldVersion < 3) db.execSQL("CREATE TABLE draft(slot INTEGER PRIMARY KEY,body TEXT)")
        if (oldVersion < 4) {
            db.execSQL("ALTER TABLE plan ADD COLUMN export_receipt TEXT NOT NULL DEFAULT '{}'")
            db.execSQL("ALTER TABLE plan ADD COLUMN staged INTEGER NOT NULL DEFAULT 0")
            db.execSQL("ALTER TABLE outbox ADD COLUMN export_receipt TEXT NOT NULL DEFAULT '{}'")
        }
        if (oldVersion < 5) {
            // 0 outside the requested retry, 1 selected, 2 failed again.
            // A success is always authoritative in the ordinary receipt.
            db.execSQL("ALTER TABLE books ADD COLUMN retry INTEGER NOT NULL DEFAULT 0")
            db.retrySelection()?.let { db.beginRetry(it) }
        }
    }

    fun draft(): SyncDraft? = readableDatabase.rawQuery("SELECT body FROM draft", null).use {
        if (it.moveToFirst()) protocol.decodeFromString<SyncDraft>(it.getString(0)) else null
    }

    fun saveDraft(draft: SyncDraft?) {
        if (draft == null) writableDatabase.execSQL("DELETE FROM draft")
        else writableDatabase.execSQL("INSERT OR REPLACE INTO draft(slot,body) VALUES(1,?)",
            arrayOf(protocol.encodeToString(draft)))
    }

    // A positive refusal before the first receipt means the desktop did
    // not create a batch. Transport failures still require status recovery.
    fun rejected(draft: SyncDraft) {
        writableDatabase.transaction {
            check(!known() && staged().isEmpty())
            execSQL("DELETE FROM plan")
            execSQL("DELETE FROM books")
            saveDraft(draft)
        }
    }

    // The potentially long insertion pass runs on the cancellable worker.
    // An interrupted preparation leaves the draft, never an active batch.
    fun stageSelection(books: List<EhBook>, checkActive: () -> Unit) {
        writableDatabase.transaction {
            check(staged().isEmpty())
            check(!rawQuery("SELECT 1 FROM plan", null).use { it.moveToFirst() })
            execSQL("DELETE FROM books")
            compileStatement("INSERT INTO books(gid, body) VALUES(?,?)").use { insert ->
                for (book in books) {
                    checkActive()
                    insert.bindString(1, book.gid)
                    insert.bindString(2, protocol.encodeToString(book))
                    insert.executeInsert()
                }
            }
            checkActive()
        }
    }

    fun clearSelection() {
        writableDatabase.execSQL("DELETE FROM books WHERE NOT EXISTS(SELECT 1 FROM plan)")
    }

    fun activate(plan: SyncPlan) {
        writableDatabase.transaction {
            execSQL("DELETE FROM draft")
            execSQL("INSERT INTO plan(body,known) VALUES(?,0)", arrayOf(protocol.encodeToString(plan)))
        }
    }

    fun load(): SavedSync? {
        val books = mutableListOf<EhBook>()
        val receipts = mutableMapOf<String, SyncResult>()
        readableDatabase.rawQuery("SELECT body,terminal,reason,ack,sending,received,export_receipt,staged FROM plan", null).use { head ->
            if (!head.moveToFirst()) return null
            readableDatabase.rawQuery("SELECT body,receipt FROM books ORDER BY rowid", null).use { rows ->
                while (rows.moveToNext()) {
                    val book = protocol.decodeFromString<EhBook>(rows.getString(0))
                    books += book
                    if (!rows.isNull(1)) receipts[book.gid] = protocol.decodeFromString(rows.getString(1))
                }
            }
            return SavedSync(protocol.decodeFromString(head.getString(0)), books, receipts,
                head.getString(1), head.getString(2), head.getInt(3) > 0, head.getString(4), head.getLong(5), retry(),
                protocol.decodeFromString(head.getString(6)), head.getInt(7))
        }
    }

    fun inFlight(gid: String) {
        writableDatabase.execSQL("UPDATE plan SET sending=? WHERE sending!=?", arrayOf(gid, gid))
    }

    fun known(): Boolean = readableDatabase.rawQuery("SELECT known OR sending!='' OR received>0 FROM plan", null)
        .use { it.moveToFirst() && it.getInt(0) != 0 }

    private fun SQLiteDatabase.retrySelection() = rawQuery("SELECT retry FROM plan", null).use {
        if (it.moveToFirst() && !it.isNull(0)) protocol.decodeFromString<RetrySelection>(it.getString(0)) else null
    }

    fun retry(): RetrySelection? = readableDatabase.retrySelection()

    private fun SQLiteDatabase.beginRetry(selection: RetrySelection) {
        val gids = mutableListOf<String>()
        rawQuery("SELECT gid,receipt FROM books WHERE receipt IS NOT NULL", null).use { rows ->
            while (rows.moveToNext()) {
                val gid = rows.getString(0)
                if (selection.gid != null && gid != selection.gid) continue
                if (!protocol.decodeFromString<SyncResult>(rows.getString(1)).ok) gids += gid
            }
        }
        execSQL("UPDATE books SET retry=0 WHERE retry!=0")
        compileStatement("UPDATE books SET retry=1 WHERE gid=?").use { update ->
            for (gid in gids) {
                update.bindString(1, gid)
                check(update.executeUpdateDelete() == 1)
            }
        }
    }

    fun retryRound(selection: RetrySelection?): RetryRound? {
        if (selection == null) return null
        val ids = mutableSetOf<String>()
        val failed = mutableSetOf<String>()
        readableDatabase.rawQuery("SELECT gid,retry FROM books WHERE retry!=0", null).use { rows ->
            while (rows.moveToNext()) {
                val gid = rows.getString(0)
                ids.add(gid)
                if (rows.getInt(1) == 2) failed.add(gid)
            }
        }
        return RetryRound(selection.gid, ids, failed)
    }

    fun requestRetry(gid: String?) {
        val selection = RetrySelection(gid)
        writableDatabase.transaction {
            compileStatement("UPDATE plan SET retry=?,terminal='',ack=0 WHERE terminal='done'").use { update ->
                update.bindString(1, protocol.encodeToString(selection))
                if (update.executeUpdateDelete() == 1) beginRetry(selection)
            }
        }
    }

    fun accepted() {
        val selection = retry()?.takeIf { it.opening } ?: return
        writableDatabase.execSQL("UPDATE plan SET retry=? WHERE terminal=''",
            arrayOf(protocol.encodeToString(selection.copy(opening = false))))
    }

    fun receipts(results: Collection<SyncResult>, received: Long? = null, report: SyncReport? = null,
                 failedAgain: String? = null) {
        if (results.isEmpty() && received == null && report == null && failedAgain == null) return
        writableDatabase.transaction {
            if (failedAgain != null)
                execSQL("UPDATE books SET retry=2 WHERE gid=? AND retry=1", arrayOf(failedAgain))
            if (received != null) execSQL(
                "UPDATE plan SET known=1,received=MAX(received,?) WHERE known=0 OR received<?", arrayOf(received, received))
            if (report != null) {
                val encoded = protocol.encodeToString(report.exportReceipt)
                execSQL("UPDATE plan SET export_receipt=?, staged=? WHERE export_receipt!=? OR staged!=?",
                    arrayOf<Any>(encoded, report.staged, encoded, report.staged))
            }
            if (results.isEmpty()) return@transaction
            compileStatement("UPDATE books SET receipt=? WHERE gid=?").use { update ->
                for (result in results) {
                    update.bindString(1, protocol.encodeToString(result))
                    update.bindString(2, result.gid)
                    check(update.executeUpdateDelete() == 1)
                }
            }
        }
    }

    fun mark(state: String, reason: String = "", clean: Boolean = false) {
        // A late response (or a canceled background task) cannot reopen a stopped batch.
        writableDatabase.execSQL(
            "UPDATE plan SET terminal=?,reason=?,ack=?,retry=CASE WHEN ?='' THEN retry END WHERE terminal!='unverified' AND (terminal!='stopped' OR ?='stopped')",
            arrayOf<Any>(state, reason, if (clean) 1 else 0, state, state),
        )
    }

    // Losing a credential can end local work. It cannot create a receipt or
    // acknowledge desktop cleanup. Keep previously observed results intact.
    fun authorizationEnded(owner: String) {
        writableDatabase.transaction {
            val active = rawQuery("SELECT body FROM plan", null).use {
                it.moveToFirst() && protocol.decodeFromString<SyncPlan>(it.getString(0)).owner == owner
            }
            if (active) {
                execSQL("UPDATE plan SET terminal='unverified',reason=?,retry=NULL WHERE ack=0", arrayOf(lostGrantMessage))
                execSQL("UPDATE plan SET terminal='superseded',reason=? WHERE ack=1 AND terminal='done'",
                    arrayOf("本机已无法使用原登录，已核对的批次不能再重试。"))
            }
            val batches = rawQuery("SELECT body FROM outbox WHERE ack=0 AND terminal NOT IN ('unverified','local')", null).use { rows ->
                buildList {
                    while (rows.moveToNext()) {
                        val old = protocol.decodeFromString<SyncPlan>(rows.getString(0))
                        if (old.owner == owner) add(old.batch)
                    }
                }
            }
            for (batch in batches) execSQL("UPDATE outbox SET terminal='unverified' WHERE batch=?", arrayOf(batch))
        }
    }

    fun dismiss(plan: SyncPlan, keepResults: Boolean = false) {
        writableDatabase.transaction {
            check(staged().isEmpty())
            // Copy the exact selection and local receipts before freeing the
            // active slot. Never retain the DB URI, metadata or temporary paths.
            val minimal = plan.copy(tree = "", db = "", digest = "", scope = "", download = "", databaseName = "")
            execSQL("""INSERT INTO outbox(batch,body,terminal,received,known,ack,export_receipt)
                SELECT ?,?,terminal,received,known OR sending!='',ack,export_receipt FROM plan WHERE (ack=0 OR ?=1) AND terminal!=''""",
                arrayOf<Any>(plan.batch, protocol.encodeToString(minimal), if (keepResults) 1 else 0))
            execSQL("""INSERT INTO outbox_books(batch,gid,receipt) SELECT ?,gid,receipt FROM books
                WHERE EXISTS(SELECT 1 FROM outbox WHERE batch=?)""", arrayOf(plan.batch, plan.batch))
            execSQL("DELETE FROM books WHERE EXISTS(SELECT 1 FROM plan WHERE terminal!='')")
            execSQL("DELETE FROM plan WHERE terminal!=''")
        }
    }

    fun pending(): List<DeferredSync> {
        val result = mutableListOf<DeferredSync>()
        readableDatabase.rawQuery("SELECT body,terminal,received,known,ack,export_receipt FROM outbox ORDER BY rowid DESC", null).use { rows ->
            while (rows.moveToNext()) {
                val plan = protocol.decodeFromString<SyncPlan>(rows.getString(0))
                val selection = mutableSetOf<String>()
                val results = mutableMapOf<String, SyncResult>()
                readableDatabase.rawQuery("SELECT gid,receipt FROM outbox_books WHERE batch=? ORDER BY rowid",
                    arrayOf(plan.batch)).use { items ->
                    while (items.moveToNext()) {
                        val id = items.getString(0)
                        selection += id
                        if (!items.isNull(1)) results[id] = protocol.decodeFromString(items.getString(1))
                    }
                }
                result += DeferredSync(plan, rows.getString(1), selection, results, rows.getLong(2),
                    rows.getInt(3) != 0 || results.isNotEmpty(), rows.getInt(4) != 0, protocol.decodeFromString(rows.getString(5)))
            }
        }
        return result
    }

    fun reconcile(previous: DeferredSync, next: DeferredSync) {
        val batch = previous.plan.batch
        require(next.plan.batch == batch)
        writableDatabase.transaction {
            compileStatement("INSERT OR REPLACE INTO outbox_books(batch,gid,receipt) VALUES(?,?,?)").use { update ->
                for ((gid, result) in next.results) {
                    if (previous.results[gid] == result) continue
                    update.bindString(1, batch)
                    update.bindString(2, gid)
                    update.bindString(3, protocol.encodeToString(result))
                    update.executeInsert()
                }
            }
            execSQL("UPDATE outbox SET received=?,ack=?,known=?,export_receipt=? WHERE batch=?",
                arrayOf<Any>(next.received, if (next.acknowledged) 1 else 0, if (next.known) 1 else 0,
                    protocol.encodeToString(next.export), batch))
        }
    }

    fun viewed(batch: String, confirmedLocalOnly: Boolean = false) {
        writableDatabase.transaction {
            if (confirmedLocalOnly) {
                execSQL("UPDATE outbox SET terminal='local' WHERE batch=? AND terminal='unverified' AND ack=0", arrayOf(batch))
                return@transaction
            }
            execSQL("DELETE FROM outbox WHERE batch=? AND ack=1", arrayOf(batch))
            execSQL("DELETE FROM outbox_books WHERE batch=? AND NOT EXISTS(SELECT 1 FROM outbox WHERE batch=?)",
                arrayOf(batch, batch))
        }
    }

    fun staged(): Set<String> {
        val ids = mutableSetOf<String>()
        readableDatabase.rawQuery("SELECT gid FROM stage", null).use {
            while (it.moveToNext()) ids += it.getString(0)
        }
        return ids
    }

    private fun identity(file: File) = temporaryIdentity(root, file)

    fun allocate(gid: String): File {
        if (!OsConstants.S_ISDIR(Os.lstat(root.path).st_mode) || staged().size >= 2) throw PendingCleanup()
        val name = "eh-${UUID.randomUUID()}.zip"
        val file = File(root, name)
        // Reserve the private random name before creating anything. A crash
        // without a recorded inode will leave the unverified file untouched.
        writableDatabase.execSQL("INSERT INTO stage(gid,name) VALUES(?,?)", arrayOf(gid, name))
        if (!file.createNewFile()) throw PendingCleanup()
        writableDatabase.execSQL("UPDATE stage SET owner=? WHERE gid=?", arrayOf(identity(file), gid))
        return file
    }

    fun verify(gid: String, file: File) {
        val owner = readableDatabase.rawQuery("SELECT owner FROM stage WHERE gid=? AND name=?",
            arrayOf(gid, file.name)).use { if (it.moveToFirst()) it.getString(0) else null }
        if (owner == null || identity(file) != owner) throw PendingCleanup()
    }

    fun release(gid: String) {
        val file = readableDatabase.rawQuery("SELECT name FROM stage WHERE gid=?", arrayOf(gid)).use {
            if (!it.moveToFirst()) return
            val name = it.getString(0)
            if (!Regex("eh-[a-f0-9-]{36}\\.zip").matches(name)) throw PendingCleanup()
            File(root, name)
        }
        if (identity(file) != null) {
            verify(gid, file)
            if (!file.delete() && identity(file) != null) throw PendingCleanup()
        }
        writableDatabase.execSQL("DELETE FROM stage WHERE gid=?", arrayOf(gid))
    }

    fun clean() {
        for (gid in staged()) runCatching { release(gid) }
        if (staged().isNotEmpty()) throw PendingCleanup()
    }
}
