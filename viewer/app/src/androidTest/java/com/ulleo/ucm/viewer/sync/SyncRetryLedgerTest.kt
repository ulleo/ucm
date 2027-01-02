package com.ulleo.ucm.viewer.sync

import android.content.Context
import android.content.ContextWrapper
import android.database.sqlite.SQLiteDatabase
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.protocol
import org.junit.Assert.*
import org.junit.Test
import java.io.File
import java.nio.file.Files

class SyncRetryLedgerTest {
    private val plan = SyncPlan("batch", "owner", "pc", "workspace", "source", "scope", "tree", "db", "digest")
    private val books = (1..4).map { EhBook(it.toString(), kind = "new") }
    private val initial = books.map { SyncResult(it.gid, it.gid == "1", if (it.gid == "1") "" else "冲突") }

    private fun isolated(test: (Context) -> Unit) {
        val app = InstrumentationRegistry.getInstrumentation().targetContext
        val root = Files.createTempDirectory(app.cacheDir.toPath(), "synthetic-retry-").toFile()
        try {
            test(object : ContextWrapper(app) {
                override fun getNoBackupFilesDir() = root
                override fun getDatabasePath(name: String) = File(root, name)
            })
        } finally {
            root.deleteRecursively()
        }
    }

    private fun SyncLedger.restored(): SyncState {
        val saved = load()!!
        return SyncState(phase = SyncPhase.Offline, recovered = true, books = saved.books, results = saved.results,
            retryRound = retryRound(saved.retry))
    }

    private fun SyncState.assertRecoveredShortcut(cumulative: Int, progress: String) {
        val summary = "上次同步未完成 · 累计成功 $cumulative 本 · 本次重试 $progress 本"
        assertEquals("$summary · 等待重新连接", shortcut())
        assertEquals(summary, copy(phase = SyncPhase.Paused).shortcut())
    }

    @Test fun retryAllPersistsIdenticalFailuresAndSuccessesWithoutLosingPriorReceipts() = isolated { context ->
        SyncLedger(context).use { ledger ->
            ledger.stageSelection(books) {}
            ledger.activate(plan)
            ledger.receipts(initial)
            ledger.mark("done", clean = true)
            ledger.requestRetry(null)
        }
        SyncLedger(context).use { ledger ->
            assertEquals(BookProgress(3, 0, 0, true), ledger.restored().bookProgress())
            ledger.accepted()
            ledger.mark("")
            ledger.receipts(emptyList(), failedAgain = "2")
            ledger.receipts(listOf(SyncResult("3", true)))
        }
        SyncLedger(context).use { ledger ->
            val restored = ledger.restored()
            assertEquals("本次重试 2 / 3 本 · 成功 1 本 · 失败 1 本", restored.bookProgress().detail)
            restored.assertRecoveredShortcut(2, "2/3")
            assertEquals(2, restored.success)
            assertEquals(2, restored.failed)
            assertEquals(initial[1], restored.results["2"])
            assertEquals(listOf("4"), remainingBooks(books, restored.results, null, restored.activeRetry).map { it.gid })
            ledger.receipts(listOf(SyncResult("4", true)))
            ledger.mark("done", clean = true)
            assertNull(ledger.restored().activeRetry)
            ledger.requestRetry("2")
        }
        SyncLedger(context).use { ledger ->
            val single = ledger.restored()
            assertEquals(RetryRound("2", setOf("2")), single.activeRetry)
            assertEquals(BookProgress(1, 0, 0, true), single.bookProgress())
            assertEquals(3, single.success)
            single.assertRecoveredShortcut(3, "0/1")
            ledger.accepted()
            ledger.receipts(listOf(SyncResult("2", false, "压缩失败", local = true)), failedAgain = "2")
        }
        SyncLedger(context).use { ledger ->
            val failed = ledger.restored()
            assertEquals(BookProgress(1, 0, 1, true), failed.bookProgress())
            failed.assertRecoveredShortcut(3, "1/1")
            ledger.mark("stopped")
            assertNull(ledger.restored().activeRetry)
            assertEquals(3, ledger.restored().success)
        }
    }

    @Test fun oldRetryUsesOnlyPersistedFailuresWhenUpgradingTheLocalLedger() = isolated { context ->
        val file = context.getDatabasePath("eh-sync.db")
        SQLiteDatabase.openOrCreateDatabase(file, null).use { db ->
            db.execSQL("CREATE TABLE plan(retry TEXT)")
            db.execSQL("CREATE TABLE books(gid TEXT UNIQUE, body TEXT, receipt TEXT)")
            db.execSQL("INSERT INTO plan(retry) VALUES(?)", arrayOf(protocol.encodeToString(RetrySelection(null, false))))
            initial.forEach { result ->
                db.execSQL("INSERT INTO books(gid,receipt) VALUES(?,?)", arrayOf(result.gid, protocol.encodeToString(result)))
            }
            db.version = 4
        }
        SyncLedger(context).use { ledger ->
            assertEquals(RetryRound(null, setOf("2", "3", "4")), ledger.retryRound(ledger.retry()))
        }
    }
}
