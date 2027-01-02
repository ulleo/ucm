package com.ulleo.ucm.viewer.sync

import org.junit.Assert.*
import org.junit.Test

class SyncInteractionTest {
    private val books = (1..3).map { EhBook(it.toString(), kind = "new") }

    @Test fun concurrentUnchecks() {
        val initial = SyncState().preview(books)
        // Both events are from the same rendered selection.
        val intents = books.take(2).map { setOf(it.gid) to (it.gid !in initial.selected) }
        val result = intents.fold(initial) { view, (ids, checked) -> view.select(ids, checked) }
        assertEquals(setOf("3"), result.selected)
        assertEquals(listOf("3"), result.choice().map { it.gid })
        assertNotEquals(initial.selected, result.selected)
    }

    @Test fun filteredGesturesKeepOtherSelectionsAndNeverReinstateInvalidatedBooks() {
        val rows = books + EhBook("4", kind = "restore") + EhBook("5", kind = "packed")
        val initial = SyncState().preview(rows)
        val scope = rows.filter { it.gid != "3" }.selectableIds()
        assertEquals(setOf("1", "2", "4"), scope)
        val selected = initial.select(scope, true).select(setOf("1"), false)
        assertEquals(setOf("2", "3", "4"), selected.selected)
        val cleared = selected.select(scope, false)
        assertEquals(setOf("3"), cleared.selected)
        val updated = cleared.preview(rows.map { if (it.gid == "2") it.copy(kind = "skip") else it }, cleared.selected)
        val merged = updated.select(scope, true).select(setOf("5", "6"), true)
        assertEquals(setOf("1", "3", "4"), merged.selected)
        val preparing = merged.copy(phase = SyncPhase.Preparing)
        assertSame(preparing, preparing.select(scope, false))
    }

    private fun retryState(round: RetryRound, books: List<EhBook> = this.books) = SyncState(
        phase = SyncPhase.Sending, books = books, exportReady = true, retryRound = round,
        results = books.associate { it.gid to SyncResult(it.gid, it.gid !in round.gids) },
    )

    @Test fun currentAttemptDoesNotIncludePriorReceipts() {
        val retry = retryState(RetryRound("3", setOf("3")))
        for (phase in listOf(SyncPhase.Waiting, SyncPhase.Sending, SyncPhase.Paused, SyncPhase.Offline)) {
            val view = retry.copy(phase = phase, recovered = phase == SyncPhase.Offline)
            assertTrue(view.shortcut(), view.shortcut().contains("本次重试 0/1"))
            assertEquals("本次重试 0 / 1 本 · 成功 0 本 · 失败 0 本", view.bookProgress().detail)
            assertEquals(0f, view.bookProgress().fraction, 0f)
            assertEquals("${view.bookProgress().detail}\n本批累计回执 · 成功 2 本，失败 1 本，未处理 0 本。", view.stopSummary())
        }
        val accepted = retry.copy(results = retry.results + ("3" to SyncResult("3", true)))
        assertEquals(BookProgress(1, 1, 0, true), accepted.bookProgress())
        assertEquals(BookProgress(3, 3, 0, false), accepted.copy(phase = SyncPhase.Done).bookProgress())
    }

    @Test fun reopenedRetriesShowBatchSuccessAndRoundProgressUntilManuallyResumed() {
        val single = retryState(RetryRound("3", setOf("3")))
        val failed = retryState(RetryRound(null, setOf("2", "3", "4"), failed = setOf("2")),
            books + EhBook("4", kind = "new"))
        val multiple = failed.copy(results = failed.results + ("3" to SyncResult("3", true)))
        for ((state, progress) in listOf(multiple to "2/3", single to "0/1")) {
            val summary = "上次同步未完成 · 累计成功 2 本 · 本次重试 $progress 本"
            val offline = state.copy(phase = SyncPhase.Offline, recovered = true)
            assertEquals(listOf("$summary · 等待重新连接", summary),
                listOf(offline.shortcut(), offline.copy(phase = SyncPhase.Paused).shortcut()))
            assertEquals("重试进度 · 本次重试 $progress 本", state.shortcut())
            assertEquals("本批已终止 · 已成功 2 本", offline.copy(phase = SyncPhase.Stopped).shortcut())
        }
    }

    @Test fun ordinaryRecoveryAndExportOnlyShortcutsKeepTheirOwnSummary() {
        val ordinary = SyncState(phase = SyncPhase.Paused, recovered = true, books = books,
            results = mapOf("1" to SyncResult("1", true)))
        assertEquals("上次同步未完成 · 已成功 1 本", ordinary.shortcut())
        val export = SyncState(phase = SyncPhase.Offline, recovered = true, databaseBytes = 1024)
        assertEquals("等待重新连接 · 仅更新导出库", export.shortcut())
        assertEquals("上次同步未完成 · 导出库已更新", export.copy(phase = SyncPhase.Paused, exportReady = true).shortcut())
    }

    @Test fun onlyDirectSecondFailureCountsEvenIfItsReceiptDidNotChange() {
        val round = RetryRound("2", setOf("2"))
        val state = retryState(round)
        val same = SyncReport("batch", "ready", results = listOf(state.results.getValue("2")))
        assertNull(round.failure(same, null))
        assertNull(round.failure(same, "3"))
        assertNull(round.failure(same.copy(state = "paused"), "2"))
        val attempted = round.recorded(round.failure(same, "2"))
        assertNull(attempted.failure(same, "2"))
        val again = state.copy(retryRound = attempted)
        assertEquals("本次重试 1 / 1 本 · 成功 0 本 · 失败 1 本", again.bookProgress().detail)
        assertEquals(BookProgress(3, 2, 1, false), again.copy(phase = SyncPhase.Done).bookProgress())
        assertEquals(BookProgress(3, 2, 1, false), again.copy(phase = SyncPhase.Stopped).bookProgress())
    }

    @Test fun resumeRetainsOnlyOutstandingRetryItemsAndReconcilesLostSuccess() {
        val round = RetryRound(null, setOf("2", "3"))
        val state = retryState(round)
        val local = SyncResult("2", false, "压缩失败", local = true)
        val resumed = state.copy(phase = SyncPhase.Paused, recovered = true,
            retryRound = round.recorded(round.failure(local)), results = state.results + ("2" to local))
        assertEquals(.5f, resumed.bookProgress().fraction, 0f)
        assertEquals("本次重试 1 / 2 本 · 成功 0 本 · 失败 1 本", resumed.bookProgress().detail)
        assertTrue(resumed.shortcut().contains("1/2"))
        assertEquals(listOf("3"), remainingBooks(books, resumed.results, null, resumed.activeRetry).map { it.gid })
        val success = SyncResult("3", true)
        val reconciled = resumed.copy(results = mergedResults(resumed.results, resumed.results.keys, listOf(success)))
        assertEquals(BookProgress(2, 1, 1, true), reconciled.bookProgress())
        assertTrue(remainingBooks(books, reconciled.results, null, reconciled.activeRetry).isEmpty())
        assertEquals(2, reconciled.success)
    }
}
