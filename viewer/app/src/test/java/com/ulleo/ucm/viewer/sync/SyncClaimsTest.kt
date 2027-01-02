package com.ulleo.ucm.viewer.sync

import com.ulleo.ucm.viewer.ViewerFailure
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.yield
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okio.Buffer
import org.junit.Assert.*
import org.junit.Test

class SyncClaimsTest {
    private val slot = SyncClaim("first", "library")
    private val second = slot.copy(batch = "second")

    private class Desktop : ClaimLink {
        var held: SyncClaim? = null
        val claimed = mutableListOf<SyncClaim>()
        val released = mutableListOf<SyncClaim>()
        val renewed = CompletableDeferred<Unit>()
        var pauseRelease: CompletableDeferred<Unit>? = null

        override suspend fun claim(slot: SyncClaim) {
            if (held != null && held != slot) throw ViewerFailure("occupied", "另一部手机正在同步")
            if (held == slot) renewed.complete(Unit)
            held = slot
            claimed += slot
        }

        override suspend fun release(slot: SyncClaim) {
            pauseRelease?.await()
            released += slot
            if (held == slot) held = null
        }
    }

    @Test fun onlyCheckingPreparingAndActivePreviewsRenewTheSlot() {
        assertTrue(SyncPhase.Checking.holdClaim(false, 200_000))
        assertTrue(SyncPhase.Preparing.holdClaim(false, 200_000))
        assertTrue(SyncPhase.Preview.holdClaim(true, 119_999))
        assertFalse(SyncPhase.Preview.holdClaim(true, 120_000))
        assertFalse(SyncPhase.Preview.holdClaim(false, 0))
        for (phase in SyncPhase.entries - setOf(SyncPhase.Checking, SyncPhase.Preparing, SyncPhase.Preview)) {
            assertFalse(phase.holdClaim(true, 0))
        }
    }

    @Test fun oneBatchIdentifiesTheReservationComparisonPreparationAndRequest() {
        val book = EhBook("1", kind = "register", identity = "original", token = "private")
        val plan = SyncPlan(slot.batch, "owner", "pc", "work", "dest", slot.scope, "tree", "db",
            "a".repeat(64), "sample.db", 4096)
        val request = Buffer().apply { invite(plan, listOf(book)).writeTo(this) }.readUtf8()
        val texts = listOf(Json.encodeToString(slot), slot.previewBody(listOf(book)), slot.prepareBody(book), request)
        for ((index, text) in texts.withIndex()) {
            val fields = Json.parseToJsonElement(text).jsonObject
            assertEquals(slot.batch, fields.getValue("batch").jsonPrimitive.content)
            assertEquals(slot.scope, fields.getValue("scope").jsonPrimitive.content)
            if (index < 3) assertFalse(text.contains("private"))
        }
    }

    @Test fun delayedReleaseFinishesBeforeNewSelectionAndSubmissionStopsRenewals() = runBlocking {
        val pc = Desktop()
        val claims = SyncClaims(this, { true }, { _, _ -> error("unexpected expiry") }, 5)
        try {
            claims.reserve(slot, pc)
            withTimeout(2_000) { pc.renewed.await() }
            val gate = CompletableDeferred<Unit>()
            pc.pauseRelease = gate
            claims.release()
            assertNull(claims.current)
            val next = launch(start = CoroutineStart.UNDISPATCHED) { claims.reserve(second, pc) }
            assertFalse(next.isCompleted)
            gate.complete(Unit)
            next.join()
            assertEquals(second, pc.held)
            claims.submit(second, pc) {
                val count = pc.claimed.size
                delay(25)
                assertEquals(count, pc.claimed.size)
                pc.held = null
            }
            assertNull(claims.current)
            assertEquals(listOf(slot), pc.released)
        } finally {
            claims.release()
        }
    }

    @Test fun occupiedDoesNotSendOrReleaseTheOtherPhoneAndUnknownBatchReclaimsBeforeRequest() = runBlocking {
        val pc = Desktop().apply { held = second }
        val claims = SyncClaims(this, { true }, { _, _ -> error("unexpected expiry") })
        val denied = runCatching { claims.submit(slot, pc) { error("request while occupied") } }.exceptionOrNull()
        assertEquals("occupied", (denied as ViewerFailure).code)
        claims.release()
        assertEquals(second, pc.held)
        pc.release(second)
        claims.submit(slot, pc) { assertEquals(slot, pc.held) }
        assertEquals(listOf(slot), pc.claimed)
        assertNull(claims.current)
    }

    @Test fun losingTheLeaseRaisesAnExplicitConflictAndNeverTakesOver() = runBlocking {
        val pc = Desktop()
        val failure = CompletableDeferred<Exception?>()
        val claims = SyncClaims(this, { true }, { _, e -> failure.complete(e) }, 5)
        try {
            claims.reserve(slot, pc)
            pc.held = second
            val error = withTimeout(2_000) { failure.await() }
            assertEquals("occupied", (error as ViewerFailure).code)
        } finally {
            claims.release()
        }
        assertEquals(second, pc.held)
    }

    @Test fun occupiedRecoveryDoesNotReadDatabaseOrEnumerateFolders() = runBlocking {
        val pc = Desktop().apply { held = second }
        val claims = SyncClaims(this, { true }, { _, _ -> error("unexpected expiry") })
        var opened = 0
        val failure = runCatching {
            claims.submit(slot, pc, recover = { opened++ }) { error("occupied request") }
        }.exceptionOrNull()
        assertEquals("occupied", (failure as ViewerFailure).code)
        assertEquals(0, opened)
        claims.release()
        pc.release(second)
        claims.submit(slot, pc, recover = {
            assertEquals(slot, pc.held)
            opened++
        }) { assertEquals(1, opened) }
        assertNull(claims.current)
    }

    @Test fun cancellationReleasesBeforeAnUninterruptibleReadOrSelectionSaveAndCannotSubmitLate() = runBlocking {
        for (step in listOf("手机目录", "保存清单")) {
            val pc = Desktop()
            val claims = SyncClaims(this, { true }, { _, _ -> error("unexpected expiry") }, 5)
            val gate = CompletableDeferred<Unit>()
            var sent = false
            claims.reserve(slot, pc)
            val worker = launch(start = CoroutineStart.UNDISPATCHED) {
                withContext(NonCancellable) { gate.await() }
                ensureActive()
                sent = true
            }
            val cancellation = launch { claims.cancelWorker(worker) }
            try {
                withTimeout(2_000) { while (pc.held != null) yield() }
                assertFalse(step, cancellation.isCompleted)
                pc.claim(second)
            } finally {
                gate.complete(Unit)
            }
            cancellation.join()
            assertEquals(second, pc.held)
            assertFalse(sent)
        }
    }
}
