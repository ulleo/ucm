package com.ulleo.ucm.viewer.sync

import kotlinx.serialization.Serializable
import kotlinx.serialization.Transient
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import com.ulleo.ucm.viewer.ViewerFailure
import java.io.IOException

internal data class EhExport(val digest: String, val books: List<EhBook>, val bytes: Long = -1)
internal data class EhFile(val uri: String, val name: String, val bytes: Long)
internal data class EhPages(
    val files: List<EhFile>, val fingerprint: String, val contentFingerprint: String = "", val coverDigest: String = "",
)

@Serializable
internal data class EhTag(val namespace: String, val name: String)

@Serializable
internal data class EhBook(
    val gid: String,
    val title: String = "",
    val titleJpn: String = "",
    val language: String = "",
    val token: String = "",
    val category: Int = 0,
    val tags: List<EhTag> = emptyList(),
    val folder: String = "", // SAF document ID
    val hasRecord: Boolean = true,
    val pages: Int = 0, // expected images if known
    val problem: String = "", // known anomaly, including duplicate GIDs on the phone
    val incomplete: String = "", // only prevents sending originals
    val kind: String = "", // new / restore / register / existing / packed / skip
    val reason: String = "",
    val bytes: Long = -1,
    val files: Int = 0,
    val identity: String = "",
    val fingerprint: String = "",
    val contentFingerprint: String = "",
    val folderName: String? = null, // null on old plans, empty if no phone folder was present
    val coverDigest: String = "", // Local only. Never persist or send the image itself in the selection.
    @Transient val downloadTimeMillis: Long? = null, // Only used by the phone preview.
) {
    val selectable get() = kind == "new" || kind == "restore" || kind == "register"
    val transfer get() = kind == "new" || kind == "restore"
}

@Serializable
internal data class SyncResult(
    val gid: String,
    val ok: Boolean,
    val reason: String = "",
    val bytes: Long = 0,
    val local: Boolean = false,
)

internal enum class SyncPhase { Setup, Checking, Preview, Preparing, Waiting, Sending, Paused, Offline, Done, Stopped }

internal data class SyncState(
    val phase: SyncPhase = SyncPhase.Setup,
    val available: Boolean = false,
    val computer: String = "",
    val workspace: String = "",
    val download: String = "",
    val empty: Boolean = false,
    val directory: String = "",
    val database: String = "",
    val databaseBytes: Long = -1,
    val exportReady: Boolean = false,
    val effectiveScope: String = "",
    val exportBytes: Long = 0,
    val exportUploading: Long = 0,
    val directoryWarning: String = "",
    val stopPending: Boolean = false,
    val message: String = "",
    val books: List<EhBook> = emptyList(),
    val selected: Set<String> = emptySet(),
    val checked: Int = 0,
    val prepared: Int = 0,
    val preparedBytes: Long = 0,
    val current: String = "", // GID
    val next: String = "",
    val action: String = "",
    val results: Map<String, SyncResult> = emptyMap(),
    val staged: Int = 0,
    val desktopStaged: Int = 0,
    val cleared: Int = 0,
    val sent: Long = 0,
    val uploading: Long = 0,
    val retryRound: RetryRound? = null,
    val previous: List<DeferredSync> = emptyList(),
    val cleanup: String = "",
    val recovered: Boolean = false,
    val superseded: Boolean = false,
    val authorizationEnded: Boolean = false,
) {
    val success get() = results.count { it.value.ok }
    val warning get() = if (phase == SyncPhase.Done && !superseded) directoryWarning else ""
    val failed get() = results.size - success
    val ended get() = phase == SyncPhase.Done || phase == SyncPhase.Stopped
    val activeRetry get() = if (ended) null else retryRound
    val running get() = phase == SyncPhase.Preparing || phase == SyncPhase.Waiting || phase == SyncPhase.Sending
    val unfinished get() = running || phase == SyncPhase.Paused || phase == SyncPhase.Offline
}

internal fun SyncState.preview(rows: List<EhBook>, chosen: Set<String>? = null): SyncState {
    val ids = rows.filter {
        if (chosen == null) it.kind == "new" || it.kind == "register" else it.selectable && it.gid in chosen
    }.mapTo(mutableSetOf()) { it.gid }
    return copy(phase = SyncPhase.Preview, checked = 0, books = rows, selected = ids)
}

internal fun SyncState.choice(): List<EhBook> = books.filter { it.selectable && it.gid in selected }.map {
    if (it.kind == "restore") it.copy(titleJpn = "", language = "", token = "", category = 0,
        tags = emptyList()) else it
}

// Other taps and the background inventory may have changed this selection
// since the UI was drawn. Only the IDs touched by this gesture may change.
internal fun SyncState.select(gids: Set<String>, checked: Boolean): SyncState {
    if (phase != SyncPhase.Preview) return this
    val next = if (checked) {
        val picked = selected.toMutableSet()
        for (book in books) if (book.selectable && book.gid in gids) picked.add(book.gid)
        picked
    } else selected - gids
    return copy(selected = next, message = if (available) "" else message)
}

internal class InventoryIssue(val gid: String, val reason: String) :
    IOException("$reason。已移入「异常与跳过」，请核对勾选后重新请求")

internal fun SyncState.excluding(issue: InventoryIssue) = copy(
    books = books.map { if (it.gid == issue.gid) it.copy(kind = "skip", reason = issue.reason) else it },
    selected = selected - issue.gid,
)

internal fun EhBook.checkMetadata() {
    val issue = when {
        title.encodeToByteArray().size > 16_384 -> "标题超过 16,384 字节"
        kind == "restore" -> return
        titleJpn.encodeToByteArray().size > 16_384 -> "日文标题超过 16,384 字节"
        token.encodeToByteArray().size > 256 -> "令牌超过 256 字节"
        tags.size > 4_096 -> "标签超过 4,096 项"
        else -> return
    }
    throw InventoryIssue(gid, issue)
}

private suspend inline fun inspectOriginal(book: EhBook, read: () -> EhBook): EhBook {
    try {
        return read()
    } catch (error: Exception) {
        currentCoroutineContext().ensureActive()
        if (error is SecurityException || error is ViewerFailure || error is PendingCleanup ||
            error is NoSpace || error is TransferPaused) throw error
        throw InventoryIssue(book.gid, safeReason(error, "手机原件无法读取"))
    }
}

internal suspend fun bindSelection(
    books: List<EhBook>, inventory: (EhBook) -> EhPages,
    bind: suspend (EhBook) -> EhBook, register: suspend (EhBook) -> String,
): List<EhBook> = books.map { book ->
    // A request can interrupt the progressive statistics pass. Check the
    // remaining selected directories before hashing even the first book.
    currentCoroutineContext().ensureActive()
    if (!book.transfer || book.fingerprint.isNotEmpty()) book else inspectOriginal(book) {
        book.withSizes(inventory(book))
    }
}.map { book ->
    currentCoroutineContext().ensureActive()
    when {
        book.transfer -> inspectOriginal(book) { bind(book) }
        book.kind == "register" -> try {
            book.copy(identity = register(book))
        } catch (error: ViewerFailure) {
            currentCoroutineContext().ensureActive()
            // Only the desktop can distinguish a changed original from a
            // changed workspace or an unavailable drive.
            if (error.code != "originalChanged") throw error
            throw InventoryIssue(book.gid, error.message.ifBlank { "电脑原件已变化" })
        }
        else -> throw SourceChanged()
    }
}
