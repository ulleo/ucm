package com.ulleo.ucm.viewer.reader

import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ReadingStart
import java.util.UUID
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import org.json.JSONObject

@Serializable
internal data class PageSize(val width: Int, val height: Int, val parts: Int)

@Serializable
internal class Session(
    val session: String, val packageVersion: String, val scan: Long,
    val members: List<Member>, val total: Int, val strip: Boolean, val pages: List<PageSize?>,
)

internal class Book(val member: Member, val data: Session) {
    val sizes = data.pages.toMutableList()

    fun position(page: Int) = Position(this, when (page) {
        -1 -> data.total
        in 1..data.total -> page
        else -> 1
    })
}

internal data class Position(val book: Book, val page: Int) {
    val size get() = checkNotNull(book.sizes[page - 1])
}

internal class Reader(
    private val remote: ViewerRemote, private val entry: ReadingStart,
    private val clock: () -> Long = System::nanoTime,
) {
    private val json = Json { ignoreUnknownKeys = true }
    var order: List<Member> = emptyList()
        private set

    private val transfers = Semaphore(2)
    // Bytes come from a successful page operation, bound to a particular
    // book session, package version, page and part. No disk or cross-reader cache.
    private inner class Prepared(val data: ViewerBytes) {
        var received = clock()
        var width = -1
        var picture: Picture? = null
        val size get() = data.bytes.size + (picture?.first?.allocationByteCount ?: 0)
    }
    private val budget = minOf(24L shl 20, Runtime.getRuntime().maxMemory() / 12).toInt()
    private val prepared = LinkedHashMap<Pair<Position, Int>, Prepared>(8, .75f, true)
    var visibleBook: Book? = null

    fun clearPrepared() = prepared.clear()

    private fun Prepared.fresh(pos: Position) =
        pos.book === visibleBook && clock() - received < 30_000_000_000L

    fun ready(scene: Scene) = scene.tiles.all { (slice) ->
        prepared[slice.pos to slice.part]?.fresh(slice.pos) == true
    }

    suspend fun recheckVisible(scene: Scene, sample: Slice) {
        check(sample.pos, sample.part)
        // Timestamp this book immediately. A slow second chapter must not
        // extend the first chapter's permission to reuse its visible parts.
        val now = clock()
        for ((slice) in scene.tiles) {
            if (slice.pos.book === sample.pos.book) prepared[slice.pos to slice.part]?.received = now
        }
    }

    private fun store(key: Pair<Position, Int>, entry: Prepared) {
        if (entry.data.bytes.size > budget) return
        prepared[key] = entry
        // Retain compressed data in preference to speculative bitmaps.
        while (prepared.size > 5) prepared.remove(prepared.keys.first())
        var excess = prepared.values.sumOf { it.size } - budget
        for (item in prepared.values) {
            if (excess <= 0) return
            excess -= item.picture?.first?.allocationByteCount ?: 0
            item.picture = null
            item.width = -1
        }
        while (excess > 0) excess -= prepared.remove(prepared.keys.first())!!.size
    }

    private fun request(pos: Position, part: Int) = JSONObject()
        .put("session", pos.book.data.session).put("packageVersion", pos.book.data.packageVersion)
        .put("operation", UUID.randomUUID().toString()).put("page", pos.page).put("part", part)

    private fun valid(ok: Boolean) {
        if (!ok) throw ViewerFailure("invalid", "页面信息不一致，请重试")
    }

    private suspend fun fetch(pos: Position, part: Int, prefetch: Boolean) = transfers.withPermit {
        val request = request(pos, part).put("prefetch", prefetch)
        val bytes = remote.fetch("page", request.toString())
        currentCoroutineContext().ensureActive()
        valid(bytes.operation == request.getString("operation") && bytes.version == pos.book.data.packageVersion &&
            bytes.imageId.isNotBlank() && bytes.bytes.isNotEmpty())
        bytes
    }

    suspend fun check(pos: Position, part: Int, prefetch: Boolean = false) = transfers.withPermit {
        val request = request(pos, part).put("prefetch", prefetch)
        val response = JSONObject(remote.post("check", request.toString()))
        currentCoroutineContext().ensureActive()
        valid(response.optString("operation") == request.getString("operation") &&
            response.optString("packageVersion") == pos.book.data.packageVersion &&
            response.optInt("page") == pos.page && response.optInt("part", -1) == part)
        if (pos.book.sizes[pos.page - 1] == null) {
            val size = response.optJSONObject("size") ?: throw ViewerFailure("invalid", "页面尺寸缺失，请重试")
            valid(size.optInt("parts") in 1..65536)
            pos.book.sizes[pos.page - 1] = json.decodeFromString<PageSize>(size.toString())
        }
    }

    suspend fun prefetch(pos: Position, part: Int, width: Int = 0) {
        val key = pos to part
        val entry = prepared[key] ?: Prepared(fetch(pos, part, true))
        if (entry.data.bytes.size > budget) return
        // A foreground turn can cancel decoding. Publish the verified bytes
        // first so cancellation never forces a second download.
        store(key, entry)
        if (width > 0 && width != entry.width) {
            try {
                entry.picture = predecode(entry.data, width, budget - entry.data.bytes.size)
                entry.width = width
                store(key, entry)
            } catch (e: ViewerFailure) {
                prepared.remove(key)
                throw e
            }
        }
    }

    suspend fun page(pos: Position, part: Int): ViewerBytes {
        val hit = prepared[pos to part] ?: return fetch(pos, part, false)
        if (!hit.fresh(pos)) {
            check(pos, part)
            hit.received = clock()
        }
        return hit.data
    }

    suspend fun picture(slice: Slice): Picture {
        val key = slice.pos to slice.part
        val hit = prepared[key]
        val data = page(slice.pos, slice.part)
        if (hit != null && hit.width == slice.width) hit.picture?.let { return it }
        val entry = hit ?: Prepared(data)
        val picture = try {
            decode(data, slice)
        } catch (e: ViewerFailure) {
            // A corrupt speculative response must get one real foreground
            // fetch before the reader offers retry or skip.
            if (hit == null) throw e
            prepared.remove(key)
            return picture(slice)
        }
        if (picture.movie == null) {
            entry.picture = picture
            entry.width = slice.width
        }
        store(key, entry)
        return picture
    }

    private val sessions = LinkedHashMap<String, Book>(4, .75f, true)

    private suspend fun release(book: Book) {
        prepared.keys.removeAll { it.first.book == book }
        val request = JSONObject().put("session", book.data.session)
        try {
            remote.post("close", request.toString())
        } catch (_: ViewerFailure) {
            // The desktop also expires idle sessions when the network goes away.
        }
    }

    // A strip can span several chapters. Evict only after assembling
    // the window, keeping two adjacent books as well.
    suspend fun retain(visible: Set<Book>) {
        val retired = sessions.values.filterNot { it in visible }.dropLast(2)
        for (book in retired) {
            sessions.remove(book.member.pathId)
            release(book)
        }
    }

    suspend fun close() {
        prepared.clear()
        val old = sessions.values.toList()
        sessions.clear()
        for (book in old) release(book)
    }

    private suspend fun open(member: Member, page: Int = 1, prefetch: Boolean = false): Position {
        if (!member.readable) throw ViewerFailure("unavailable", member.reason)
        sessions[member.pathId]?.let {
            valid(it.member.bookId == member.bookId)
            // Check eligibility while automatic navigation can still skip a
            // withdrawn chapter. Page delivery retains its own operation check.
            val pos = it.position(page)
            if (!prefetch || it.sizes[pos.page - 1] == null) check(pos, 0, prefetch)
            return pos
        }
        val body = JSONObject().put("bookId", member.bookId)
            .put("seriesId", entry.seriesId).put("pathId", member.pathId)
            .put("prefetch", prefetch).put("operation", "partial").put("page", page)
        val response = remote.post("open", body.toString())
        val data = withContext(Dispatchers.Default) { json.decodeFromString<Session>(response) }
        valid(data.session.isNotBlank() && data.packageVersion.isNotBlank() &&
            data.total > 0 && data.pages.size == data.total && data.pages.all { it == null || it.parts in 1..65536 } &&
            data.members.any { it.bookId == member.bookId && it.pathId == member.pathId })
        if (order.isEmpty()) order = data.members
        val fixed = order.firstOrNull { it.bookId == member.bookId && it.pathId == member.pathId }
            ?: throw ViewerFailure("gone", "章节信息已变化，请重新进入详情")
        val book = Book(fixed, data)
        val pos = book.position(page)
        valid(book.sizes[pos.page - 1] != null)
        sessions[member.pathId] = book
        return pos
    }

    suspend fun reopen(resume: ReadingStart): Position {
        close()
        return open(resume.member, resume.page)
    }

    suspend fun start(): Position {
        try {
            return open(entry.member, entry.page.coerceAtLeast(1))
        } catch (e: ViewerFailure) {
            if (entry.manual || entry.seriesId.isEmpty() || e.code != "unavailable") throw e
            val body = JSONObject().put("cardId", "series:" + entry.seriesId)
            val members = JSONObject(remote.post("detail", body.toString()))
                .getJSONObject("card").getJSONArray("members")
            return adjacent(json.decodeFromString(members.toString()), entry.member, 1) ?: throw e
        }
    }

    suspend fun chapter(member: Member) = open(member)

    suspend fun jump(from: Position, page: Int, prefetch: Boolean = false): Position {
        valid(page in 1..from.book.data.total)
        val pos = from.copy(page = page)
        if (pos.book.sizes[page - 1] == null) check(pos, 0, prefetch)
        return pos
    }

    suspend fun turn(from: Position, direction: Int, prefetch: Boolean = false): Position? {
        val next = from.page + direction
        if (next in 1..from.book.data.total) return jump(from, next, prefetch)
        return adjacent(order, from.book.member, direction, prefetch)
    }

    private suspend fun adjacent(
        members: List<Member>, from: Member, direction: Int, prefetch: Boolean = false,
    ): Position? {
        var index = members.indexOfFirst { it.bookId == from.bookId }
        while (index >= 0) {
            index += direction
            val member = members.getOrNull(index) ?: break
            if (!member.readable) continue
            try {
                return open(member, if (direction > 0) 1 else -1, prefetch)
            } catch (e: ViewerFailure) {
                if (e.code != "unavailable") throw e
            }
        }
        return null
    }
}
