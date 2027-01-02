package com.ulleo.ucm.viewer.sync

import org.junit.Assert.*
import org.junit.Test

class SyncAuthorizationTest {
    private val plan = SyncPlan("batch", "original", "pc", "library", "", "", "", "", "")
    private val success = SyncResult("7", true, bytes = 10)
    private val waiting = DeferredSync(plan, "stopped", setOf("7", "8"), mapOf("7" to success), 10L, true, false)
    private val local = waiting.copy(terminal = "unverified")

    @Test fun explicitlyLostGrantCannotReconcileOrClaimCleanup() {
        val view = SyncState(previous = listOf(local))
        assertFalse(view.shortcut().contains("等待"))
        assertFalse(local.acknowledged)
        assertEquals(success, local.results["7"])
        assertThrows(IllegalStateException::class.java) {
            local.reconcile(SyncReport("batch", "stopped", phoneClean = true))
        }
    }

    @Test fun ordinaryDisconnectionStillWaitsAndReconciles() {
        assertTrue(SyncState(previous = listOf(local, waiting)).shortcut().contains("等待"))
        assertFalse(waiting.canReconcile("new grant"))
        assertFalse(waiting.canReconcile("other computer"))
        assertTrue(waiting.canReconcile(plan.owner))
        assertTrue(waiting.reconcile(SyncReport("batch", "stopped", phoneClean = true)).acknowledged)
    }

    @Test fun replacedLoginDoesNotImplyTheOriginalComputerStopped() {
        val old = SyncState(phase = SyncPhase.Stopped, authorizationEnded = true, message = lostGrantMessage)
        assertTrue(old.message.contains("原电脑上终止"))
        assertTrue(old.heading().contains("本机"))
        assertFalse(old.shortcut().contains("重新连接"))
        assertTrue(SyncState(previous = listOf(local)).shortcut().contains("本机记录"))
        assertFalse(local.canReconcile("other computer"))
        assertFalse(local.acknowledged)
    }

    @Test fun foldingKeepsLocalResultsWithoutFurtherChecksOrFalseSuccess() {
        val folded = local.copy(terminal = "local")
        for (old in listOf(local, folded)) {
            assertFalse(old.canReconcile(plan.owner))
            assertFalse(old.canReconcile("new grant"))
            assertFalse(old.waiting)
            assertFalse(old.acknowledged)
            assertEquals(success, old.results["7"])
        }
        assertEquals("", SyncState(previous = listOf(folded)).shortcut())
        val stale = SyncState(phase = SyncPhase.Stopped, authorizationEnded = true)
        assertTrue(stale.exportStatus().contains("未知"))
        assertFalse(stale.canRetryFailures)
        assertTrue(stale.shortcut().contains("失效"))
        assertTrue(stale.copy(cleanup = "local files").shortcut().contains("待清理"))
    }
}
