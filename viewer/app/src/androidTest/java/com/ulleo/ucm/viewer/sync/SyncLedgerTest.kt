package com.ulleo.ucm.viewer.sync

import android.content.Context
import android.content.ContextWrapper
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Test
import java.io.File
import java.nio.file.Files

class SyncLedgerTest {
    private fun SyncLedger.begin(plan: SyncPlan, books: List<EhBook>) {
        stageSelection(books) {}
        activate(plan)
    }

    private val plan = SyncPlan("batch", "owner", "pc", "workspace", "source", "scope", "tree", "db", "digest")

    @Test fun onlyTheRetiredLoginLosesReconciliationAndFoldingDoesNotAcknowledgeIt() = isolated { context, _ ->
        val other = plan.copy(batch = "other", owner = "other grant")
        val pending = plan.copy(batch = "prior")
        val book = EhBook("7", kind = "new")
        val receipt = SyncResult("7", true, bytes = 123L)
        SyncLedger(context).use { ledger ->
            for (old in listOf(other, pending)) {
                ledger.begin(old, listOf(book))
                ledger.mark("stopped")
                ledger.dismiss(old)
            }
            ledger.begin(plan, listOf(book, book.copy(gid = "8")))
            ledger.receipts(listOf(receipt))
            ledger.allocate("8").writeText("temporary")
            ledger.authorizationEnded("unrelated")
            assertEquals("", ledger.load()!!.terminal)
            ledger.authorizationEnded(plan.owner)
            ledger.mark("done", clean = true)
            val state = ledger.load()!!
            assertEquals("unverified", state.terminal)
            assertFalse(state.acknowledged)
            assertThrows(IllegalStateException::class.java) { ledger.dismiss(plan) }
            ledger.clean()
            ledger.dismiss(plan)
            ledger.viewed(plan.batch)
            assertTrue(ledger.pending().first().localOnly)
            ledger.viewed(other.batch, confirmedLocalOnly = true)
            ledger.viewed(plan.batch, confirmedLocalOnly = true)
        }
        SyncLedger(context).use { ledger ->
            ledger.authorizationEnded(plan.owner)
            val rows = ledger.pending().associateBy { it.plan.batch }
            val folded = rows.getValue(plan.batch)
            assertTrue(folded.folded)
            assertFalse(folded.acknowledged)
            assertEquals(receipt, folded.results["7"])
            assertTrue(rows.getValue(other.batch).waiting)
            assertTrue(rows.getValue(pending.batch).localOnly)
        }
    }

    @Test fun selectionSaveCancellationRetainsOnlyTheDraftAndZeroBooksPreserveExportReceipt() = isolated { context, _ ->
        val draft = SyncDraft(plan, mapOf("1" to "register"))
        SyncLedger(context).use { ledger ->
            ledger.saveDraft(draft)
            assertThrows(kotlinx.coroutines.CancellationException::class.java) {
                var ticks = 0
                ledger.stageSelection(listOf(EhBook("1"), EhBook("2"))) {
                    if (++ticks == 2) throw kotlinx.coroutines.CancellationException()
                }
            }
            assertNull(ledger.load())
            assertEquals(draft, ledger.draft())
            ledger.begin(plan, emptyList())
            val report = SyncReport(plan.batch, "done", exportReady = true, exportBytes = 4096,
                effectiveScope = "after", warning = "记录多于原件")
            ledger.receipts(emptyList(), 0L, report)
            ledger.mark("done")
        }
        SyncLedger(context).use { ledger ->
            val saved = ledger.load()!!
            assertEquals("after", saved.export.scope)
            assertTrue(saved.books.isEmpty())
            ledger.dismiss(plan)
            val old = ledger.pending().single()
            assertTrue(old.exportReady)
            assertEquals(4096L, old.exportBytes)
            assertEquals("记录多于原件", old.warning)
        }
    }

    private fun isolated(test: (Context, File) -> Unit) {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        val root = Files.createTempDirectory(context.cacheDir.toPath(), "synthetic-sync-").toFile()
        try {
            val isolated = object : ContextWrapper(context) {
                override fun getNoBackupFilesDir() = root
                override fun getDatabasePath(name: String) = File(root, name)
            }
            test(isolated, root)
        } finally {
            root.deleteRecursively()
        }
    }

    @Test fun restartClearsInterruptedArchivesAndRetainsReceiptsAndStop() = isolated { context, root ->
        val books = (1..1_001).map { EhBook(it.toString(), kind = "new") }
        val first = SyncResult("1", true, bytes = 40)
        SyncLedger(context).use { ledger ->
            ledger.begin(plan, books)
            ledger.allocate("1").writeText("first")
            ledger.allocate("2").writeText("ahead")
            assertThrows(PendingCleanup::class.java) { ledger.allocate("3") }
            ledger.inFlight("1")
            ledger.receipts(listOf(first))
            ledger.mark("stopped", "停止")
            ledger.mark("")
        }
        SyncLedger(context).use { ledger ->
            val saved = checkNotNull(ledger.load())
            assertEquals(books, saved.books)
            assertEquals("stopped", saved.terminal)
            assertEquals(first, saved.results["1"])
            assertEquals("1", saved.inFlight)
            ledger.clean()
            ledger.clean()
            assertTrue(ledger.staged().isEmpty())
            assertFalse(root.listFiles().orEmpty().any { it.extension == "zip" })
            ledger.dismiss(plan)
            val deferred = ledger.pending().single()
            assertEquals(plan.batch, deferred.plan.batch)
            assertEquals("stopped", deferred.terminal)
            assertEquals(first, deferred.results["1"])
            ledger.viewed(plan.batch)
            assertFalse(ledger.pending().isEmpty())
            val confirmed = deferred.reconcile(SyncReport(plan.batch, "stopped", phoneClean = true, results = listOf(first)))
            ledger.reconcile(deferred, confirmed)
            ledger.viewed(plan.batch)
            assertTrue(ledger.pending().isEmpty())
        }
    }

    @Test fun offlineStopAfterLostReceiptSurvivesReselectionAndRestart() = isolated { context, _ ->
        val batch2 = plan.copy(batch = "new")
        val selected = listOf(EhBook("1"), EhBook("2"), EhBook("3"))
        val compressionFailure = SyncResult("1", false, "压缩失败", local = true)
        SyncLedger(context).use { ledger ->
            ledger.begin(plan, selected)
            ledger.receipts(listOf(compressionFailure))
            ledger.inFlight("2")
            ledger.mark("stopped")
            ledger.dismiss(plan)
            ledger.begin(batch2, listOf(EhBook("2")))
        }
        SyncLedger(context).use { ledger ->
            val waiting = ledger.pending().single()
            assertTrue(waiting.known)
            assertEquals(setOf("1", "2", "3"), waiting.gids)
            assertEquals(listOf(compressionFailure), waiting.results.unsentFailures())
            val accepted = SyncResult("2", true, bytes = 20)
            val reply = SyncReport(plan.batch, "stopped", received = 20, phoneClean = false,
                results = listOf(compressionFailure.copy(local = false), accepted))
            val partial = waiting.reconcile(reply)
            ledger.reconcile(waiting, partial)
            assertFalse(partial.acknowledged)
            ledger.reconcile(partial, partial.reconcile(reply.copy(phoneClean = true)))
        }
        SyncLedger(context).use { ledger ->
            val finished = ledger.pending().single()
            assertTrue(finished.acknowledged)
            assertEquals(20L, finished.received)
            assertTrue(finished.results.getValue("2").ok)
            assertFalse(finished.results.getValue("1").ok)
            assertFalse(finished.results.containsKey("3"))
            assertEquals(batch2, ledger.load()?.plan)
            assertTrue(ledger.load()!!.results.isEmpty())
        }
    }

    @Test fun retryScopeAndBytesPersistAcrossBothSidesOfResume() = isolated { context, _ ->
        val books = listOf(EhBook("1"), EhBook("2"))
        SyncLedger(context).use { ledger ->
            ledger.begin(plan, books)
            ledger.receipts(books.map { SyncResult(it.gid, false, "冲突") }, 120L)
            ledger.mark("done", clean = true)
            ledger.requestRetry("1")
        }
        SyncLedger(context).use { ledger ->
            assertEquals(RetrySelection("1"), ledger.load()!!.retry)
            ledger.accepted()
            ledger.mark("")
            ledger.receipts(emptyList(), 90L)
        }
        SyncLedger(context).use { ledger ->
            val saved = ledger.load()!!
            assertEquals(120L, saved.received)
            assertEquals(RetrySelection("1", false), saved.retry)
            assertEquals(listOf(books.first()), remainingBooks(books, saved.results, saved.retry?.gid))
            ledger.receipts(listOf(SyncResult("1", true)), 330L)
            ledger.mark("done", clean = true)
            assertNull(ledger.retry())
            assertEquals(330L, ledger.load()!!.received)
        }
    }

    @Test fun reselectRetainsReceiptThatArrivedWhileClosingTheBatch() = isolated { context, _ ->
        SyncLedger(context).use { ledger ->
            ledger.begin(plan, listOf(EhBook("1")))
            ledger.receipts(listOf(SyncResult("1", true, bytes = 80)), 80)
            ledger.mark("stopped", clean = true)
            ledger.dismiss(plan, keepResults = true)
            val saved = ledger.pending().single()
            assertTrue(saved.acknowledged)
            assertTrue(saved.results.getValue("1").ok)
            ledger.viewed(plan.batch)
            assertTrue(ledger.pending().isEmpty())
        }
    }

    @Test fun interruptedPreparationRestoresSelectionOnlyAndCreatesNoBatchOrZip() = isolated { context, root ->
        val rows = (1..20_000).map { EhBook(it.toString(), kind = if (it == 1) "restore" else "new") }
        val draft = SyncDraft(plan, rows.associate { it.gid to it.kind })
        SyncLedger(context).use { it.saveDraft(draft) }
        SyncLedger(context).use { ledger ->
            assertNull(ledger.load())
            assertTrue(ledger.staged().isEmpty())
            assertFalse(root.listFiles().orEmpty().any { it.extension == "zip" })
            assertEquals(draft.selected.keys, ledger.draft()?.matching(plan, rows))
            ledger.saveDraft(null)
            assertNull(ledger.draft())
            ledger.saveDraft(draft)
            ledger.begin(plan.copy(batch = "fresh"), rows.take(2))
        }
        SyncLedger(context).use { ledger ->
            assertNull(ledger.draft())
            assertEquals("fresh", ledger.load()?.plan?.batch)
            assertEquals(rows.take(2), ledger.load()?.books)
        }
    }

    @Test fun supersededBatchPersistsReceiptsAndForgetsTheRequestedRetry() = isolated { context, _ ->
        val results = listOf(SyncResult("1", true), SyncResult("2", false, "合成失败"))
        SyncLedger(context).use { ledger ->
            ledger.begin(plan, listOf(EhBook("1"), EhBook("2")))
            ledger.receipts(results, 123)
            ledger.mark("done", clean = true)
            ledger.requestRetry("2")
            ledger.mark("superseded", "电脑已开始新批次", true)
        }
        SyncLedger(context).use { ledger ->
            ledger.requestRetry("2")
            val saved = ledger.load()!!
            assertEquals("superseded", saved.terminal)
            assertNull(saved.retry)
            assertEquals(123L, saved.received)
            assertEquals(results.associateBy { it.gid }, saved.results)
        }
    }

    @Test fun positiveRefusalBeforeTheFirstReceiptReturnsToDraftOnly() = isolated { context, _ ->
        val draft = SyncDraft(plan, mapOf("1" to "register"))
        val rows = listOf(EhBook("1", kind = "register"))
        SyncLedger(context).use { ledger ->
            ledger.begin(plan, rows)
            ledger.rejected(draft)
        }
        SyncLedger(context).use { ledger ->
            assertEquals(draft, ledger.draft())
            assertNull(ledger.load())
            ledger.begin(plan, rows)
            ledger.receipts(emptyList(), 0L)
            assertThrows(IllegalStateException::class.java) { ledger.rejected(draft) }
            assertEquals(plan, ledger.load()?.plan)
        }
    }

    @Test fun refusesToCleanAReplacedPathOrAnUnrelatedFile() = isolated { context, root ->
        val original = File(root, "synthetic-source.jpg").apply { writeText("synthetic") }
        SyncLedger(context).use { ledger ->
            ledger.begin(plan, listOf(EhBook("1")))
            val zip = ledger.allocate("1")
            val different = File(root, "replacement").apply { writeText("replacement") }
            Files.move(different.toPath(), zip.toPath(), java.nio.file.StandardCopyOption.REPLACE_EXISTING)
            assertThrows(PendingCleanup::class.java) { ledger.clean() }
            assertEquals("replacement", zip.readText())
            Files.delete(zip.toPath())
            Files.createSymbolicLink(zip.toPath(), original.toPath())
            assertThrows(PendingCleanup::class.java) { ledger.clean() }
            assertEquals("synthetic", original.readText())
            Files.delete(zip.toPath())
            ledger.clean()
            assertTrue(ledger.staged().isEmpty())
            assertEquals("synthetic", original.readText())
        }
    }
}
