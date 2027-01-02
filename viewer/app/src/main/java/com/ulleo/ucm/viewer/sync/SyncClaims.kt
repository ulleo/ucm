package com.ulleo.ucm.viewer.sync

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable

@Serializable
internal data class SyncClaim(val batch: String, val scope: String)

internal interface ClaimLink {
    suspend fun claim(slot: SyncClaim)
    suspend fun release(slot: SyncClaim)
}

internal fun SyncPhase.holdClaim(visible: Boolean, idleMillis: Long) = when (this) {
    SyncPhase.Checking, SyncPhase.Preparing -> true
    SyncPhase.Preview -> visible && idleMillis < 120_000
    else -> false
}

// Only the controller and its one worker change ownership. A pulse can
// signal a lost lease, but cannot cancel a later selection or its upload.
internal class SyncClaims(
    private val scope: CoroutineScope,
    private val active: () -> Boolean,
    private val lost: (SyncClaim, Exception?) -> Unit,
    private val interval: Long = 12_000,
) {
    private class Lease(val slot: SyncClaim, val link: ClaimLink) {
        var pulse: Job? = null
    }

    @Volatile private var lease: Lease? = null
    private var releasing: Job? = null
    val current get() = lease?.slot

    suspend fun reserve(slot: SyncClaim, link: ClaimLink) {
        releasing?.join()
        val holder = lease ?: Lease(slot, link).also { lease = it }
        check(holder.slot == slot)
        link.claim(slot)
        currentCoroutineContext().ensureActive()
        if (holder.pulse != null) return
        holder.pulse = scope.launch {
            while (isActive && lease === holder) {
                delay(interval)
                if (lease !== holder) return@launch
                if (!active()) {
                    lost(holder.slot, null)
                    continue
                }
                try {
                    link.claim(slot)
                } catch (error: Exception) {
                    currentCoroutineContext().ensureActive()
                    lost(holder.slot, error)
                    return@launch
                }
            }
        }
    }

    // No late renewal after request has turned the lease into a batch.
    // A process restarting before its first request has no in-memory lease.
    suspend fun <T> submit(
        slot: SyncClaim, link: ClaimLink, recover: (suspend () -> Unit)? = null, send: suspend () -> T,
    ): T {
        releasing?.join()
        val holder = lease ?: Lease(slot, link).also { lease = it }
        check(holder.slot == slot)
        holder.pulse?.cancelAndJoin()
        if (recover != null) {
            // An unknown batch has no desktop approval or reservation.
            // Reserve before opening the DB, and renew while verifying it.
            link.claim(slot)
            coroutineScope {
                val renewal = launch {
                    while (isActive) {
                        delay(interval)
                        link.claim(slot)
                    }
                }
                try { recover() } finally { renewal.cancelAndJoin() }
            }
        }
        link.claim(slot)
        val reply = send()
        lease = null
        return reply
    }

    // A provider read or SQLite call may not react to cancellation right
    // away. The desktop slot must not wait for that local I/O to finish.
    suspend fun cancelWorker(worker: Job?) {
        worker?.cancel()
        release()
        worker?.join()
        release()
    }

    @Synchronized fun release() {
        val holder = lease ?: return
        lease = null
        holder.pulse?.cancel()
        // Do not hold up Back or reading on an unreachable peer. Serializing
        // subsequent claims also prevents a delayed release after recovery.
        releasing = scope.launch {
            holder.pulse?.join()
            runCatching { holder.link.release(holder.slot) }
        }
    }
}
