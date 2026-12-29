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

internal class Reader(private val remote: ViewerRemote, private val entry: ReadingStart) {
    private val json = Json { ignoreUnknownKeys = true }
    var order: List<Member> = emptyList()
        private set

    private val transfers = Semaphore(2)
    private val prepared = mutableMapOf<Pair<Position, Int>, ViewerBytes>()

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

    suspend fun prefetch(pos: Position, part: Int) {
        if (pos to part in prepared) return
        val bytes = fetch(pos, part, true)
        if (bytes.bytes.size > 8 shl 20) return
        prepared[pos to part] = bytes
        while (prepared.size > 2 || prepared.values.sumOf { it.bytes.size } > 8 shl 20) {
            prepared.remove(prepared.keys.first())
        }
    }

    suspend fun page(pos: Position, part: Int): ViewerBytes {
        val hit = prepared[pos to part] ?: return fetch(pos, part, false)
        check(pos, part)
        prepared.remove(pos to part)
        return hit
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
