package com.ulleo.ucm.viewer.sync

import org.junit.Assert.*
import org.junit.Test

class PhoneSyncTest {
    private val ready = SyncState(available = true, directory = "folder", database = "backup.db", databaseBytes = 4096)
    private val busy = "另一部手机正在同步，等它完成后再试。"

    @Test fun anotherPhoneCheckingDoesNotExposeBatchControlsOrPreventRetryAndReading() {
        assertFalse(ready.copy(directory = "").canCheck)
        assertFalse(ready.copy(database = "").canCheck)
        assertFalse(ready.copy(available = false).canCheck)
        assertFalse(ready.showShelfAction)
        val denied = ready.copy(message = busy)
        assertTrue(denied.canCheck)
        assertTrue(denied.showShelfAction)
        assertFalse(denied.canRequestSync)
        assertFalse(denied.canRetryFailures)
        assertFalse(denied.unfinished)
        assertFalse(denied.copy(phase = SyncPhase.Checking).canCheck)
    }

    @Test fun returningToAnOccupiedPreviewKeepsTheLocalSelectionActionable() {
        val denied = ready.preview(listOf(EhBook("1", kind = "restore"), EhBook("2", kind = "new")))
            .copy(message = busy)
        assertTrue(denied.canRequestSync)
        assertEquals(setOf("2"), denied.selected)
        assertTrue(denied.showShelfAction)
        assertFalse(denied.canCheck)
        assertTrue(denied.copy(selected = emptySet()).canRequestSync)
        assertFalse(denied.copy(available = false).canRequestSync)
        for (phase in listOf(SyncPhase.Preparing, SyncPhase.Waiting, SyncPhase.Sending, SyncPhase.Paused)) {
            val active = denied.copy(phase = phase)
            assertTrue(active.showShelfAction)
            assertFalse(active.canRequestSync)
            assertFalse(active.canCheck)
        }
    }

    @Test fun wholeExportIsDisclosedEvenForAnEmptyOrClearedSelection() {
        val empty = ready.preview(emptyList())
        assertTrue(empty.canRequestSync)
        assertEquals("仅更新导出库", empty.requestLabel)
        assertTrue(exportDisclosure.contains("未勾选作品"))
        assertTrue(exportDisclosure.contains("保留上一份"))
        assertFalse(empty.copy(databaseBytes = 0).canRequestSync)
        assertFalse(empty.copy(database = "").canRequestSync)
        val selected = ready.preview(listOf(EhBook("1", kind = "new")))
        assertEquals("请求同步", selected.requestLabel)
        val excluded = selected.excluding(InventoryIssue("1", "缺页"))
        assertEquals("仅更新导出库", excluded.requestLabel)
        assertTrue(excluded.selected.isEmpty())
        assertEquals("skip", excluded.books.single().kind)
    }

    @Test fun exportProgressDoesNotCountAsABookOrAssumeAnUnconfirmedSwitch() {
        val sending = ready.copy(phase = SyncPhase.Sending, exportUploading = 2048, action = "正在传输导出库")
        assertEquals(.5f, sending.exportFraction, 0f)
        assertEquals("正在传输导出库", sending.exportStatus())
        assertFalse(sending.shortcut().contains("0/0"))
        assertEquals("本批仅更新导出库。", sending.stopSummary())
        val stopped = sending.copy(phase = SyncPhase.Stopped, cleanup = "等待核对")
        assertTrue(stopped.exportStatus().contains("待核对"))
        assertEquals("本批未更新导出库", stopped.copy(cleanup = "").exportStatus())
        assertEquals("导出库已更新", stopped.copy(exportReady = true).exportStatus())
        val pending = sending.copy(phase = SyncPhase.Paused, stopPending = true)
        assertTrue(pending.shortcut().contains("重试终止"))
        assertFalse(pending.canRetryFailures)
        assertEquals("终止待保存", pending.heading())
        assertFalse(pending.canRequestSync)
    }
}
