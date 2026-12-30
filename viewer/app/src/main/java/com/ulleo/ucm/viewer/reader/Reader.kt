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
internal data class PageSize(val width: Int, val height: Int, val parts: Int) {
    // Every part covers at least one source row. An unreadable page keeps one placeholder.
    fun validParts() = (width > 0 && parts in 1..height) || (width == 0 && height == 0 && parts == 1)
}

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
    private val tv: Boolean = false,
    private val pageCache: PageCache? = null,
    private val clock: () -> Long = System::nanoTime,
) {
    private val json = Json { ignoreUnknownKeys = true }
    var order: List<Member> = emptyList()
        private set

    private val transfers = Semaphore(2)
    // Only a page transfer or check in this session starts the reuse interval.
    private inner class Prepared(val data: ViewerBytes) {
        var received = clock()
        var lastRead = 0L
        var width = -1
        var picture: Picture? = null
        val bitmapBytes get() = picture?.first?.allocationByteCount ?: 0
        val recent get() = lastRead > 0 && readOrder - lastRead < 3
        fun dropPicture() {
            picture = null
            width = -1
        }
    }
    private val heap = Runtime.getRuntime().maxMemory()
    private val budget = if (tv) minOf(24L shl 20, heap / 12).toInt() else minOf(32L shl 20, heap / 8).toInt()
    private val bitmapBudget = minOf(48L shl 20, heap / 6).toInt()
    private var readOrder = 0L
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

    // Keep this order local to one pass. A cancelled prefetch must not
    // leave stale priorities on the next page or keep an old book alive.
    class PrefetchOrder(scene: Scene) {
        val visible = scene.tiles.map { it.slice.pos to it.slice.part }
        val neighbours = mutableListOf<Pair<Position, Int>>()
        val further = mutableListOf<Pair<Position, Int>>()
    }

    private fun store(key: Pair<Position, Int>, entry: Prepared, order: PrefetchOrder? = null) {
        if (entry.data.bytes.size > budget) return
        prepared[key] = entry
        if (!tv) return trimPhone()
        if (prepared.size <= 5 && prepared.values.sumOf { it.data.bytes.size + it.bitmapBytes } <= budget) return
        val neighbours = order?.neighbours.orEmpty()
        val priority = buildSet {
            addAll(order?.visible ?: listOf(key))
            addAll(neighbours)
            prepared.entries.filter { it.value.recent }.sortedByDescending { it.value.lastRead }.forEach { add(it.key) }
            addAll(order?.further.orEmpty())
            addAll(prepared.keys.reversed())
        }
        // The visible pictures are already held by Scene. Keep their checked
        // bytes, then spend the shared bitmap allowance on next and previous.
        var remaining = budget
        var slots = 5
        fun keepPicture(item: Prepared) {
            if (item.bitmapBytes > remaining) item.dropPicture() else remaining -= item.bitmapBytes
        }
        val others = mutableListOf<Prepared>()
        val snapshot = prepared.toMap()
        for (id in priority) {
            val item = snapshot[id] ?: continue
            if (slots == 0 || item.data.bytes.size > remaining) {
                prepared.remove(id)
                continue
            }
            slots--
            remaining -= item.data.bytes.size
            if (id in neighbours) keepPicture(item) else others += item
        }
        others.forEach(::keepPicture)
    }

    private fun trimPhone() {
        var bytes = prepared.values.sumOf { it.data.bytes.size }
        var bitmapBytes = prepared.values.sumOf { it.bitmapBytes }
        var pictures = prepared.values.count { it.picture != null }
        if (bytes <= budget && prepared.size <= 64 && bitmapBytes <= bitmapBudget && pictures <= 5) return
        // Prefetch touches four neighbours on each turn. Protect the current
        // part and two recent foreground reads before applying normal LRU.
        val oldestFirst = prepared.entries.sortedBy { (_, item) -> if (item.recent) item.lastRead else 0L }
        for ((key, item) in oldestFirst) {
            if (bytes > budget || prepared.size > 64) {
                prepared.remove(key)
                bytes -= item.data.bytes.size
            } else if (bitmapBytes <= bitmapBudget && pictures <= 5) break
            if (item.picture != null) {
                bitmapBytes -= item.bitmapBytes
                pictures--
                item.dropPicture()
            }
        }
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
            val page = json.decodeFromString<PageSize>(size.toString())
            valid(page.validParts())
            pos.book.sizes[pos.page - 1] = page
        }
    }

    private suspend fun cached(pos: Position, part: Int, prefetch: Boolean): Prepared? {
        val hit = prepared[pos to part]
        if (hit != null) {
            if (!prefetch && !hit.fresh(pos)) {
                check(pos, part)
                hit.received = clock()
            }
            return hit
        }
        val bytes = pageCache?.read(pos, part) ?: return null
        // A disk hit has no prior authorization in this session. Check the
        // exact package and part before decoding or publishing it in memory.
        check(pos, part, prefetch)
        return Prepared(bytes)
    }

    private suspend fun download(pos: Position, part: Int): Prepared {
        val entry = Prepared(fetch(pos, part, false))
        pageCache?.store(pos, part, entry.data)
        return entry
    }

    suspend fun prefetch(pos: Position, part: Int, width: Int = 0, distant: Boolean = false,
        order: PrefetchOrder? = null) {
        val key = pos to part
        if (width > 0) order?.neighbours?.add(key) else if (!distant) order?.further?.add(key)
        if (distant && key !in prepared && pageCache != null) {
            // An extended preload must not displace the immediate neighbours.
            // Leave existing files on disk until a checked read is needed.
            if (pageCache.contains(pos, part)) return
            val entry = Prepared(fetch(pos, part, true))
            if (!tv && prepared.size < 64 &&
                prepared.values.sumOf { it.data.bytes.size } + entry.data.bytes.size <= budget) store(key, entry)
            pageCache.store(pos, part, entry.data)
            return
        }
        val hit = cached(pos, part, true)
        val entry = hit ?: Prepared(fetch(pos, part, true))
        // A turn can cancel disk I/O or decoding. Publish the verified bytes
        // first so cancellation never forces a second download.
        store(key, entry, order)
        if (hit == null) pageCache?.store(pos, part, entry.data)
        if (width > 0 && width != entry.width && key in prepared) {
            try {
                val available = if (tv) budget - prepared.entries.sumOf { (id, item) ->
                    when {
                        id == key || id in order?.visible.orEmpty() -> item.data.bytes.size
                        id in order?.neighbours.orEmpty() -> item.data.bytes.size + item.bitmapBytes
                        else -> 0
                    }
                } else bitmapBudget - prepared.entries.sumOf { (id, item) ->
                    // The previous page must not evict the next page we just prepared.
                    if (id != key && (item.recent || id in order?.neighbours.orEmpty())) item.bitmapBytes else 0
                }
                entry.picture = predecode(entry.data, width, available, pos.size)
                entry.width = if (entry.picture == null) -1 else width
                store(key, entry, order)
            } catch (e: ViewerFailure) {
                discard(pos, part)
                throw e
            }
        }
    }

    suspend fun discard(pos: Position, part: Int) {
        prepared.remove(pos to part)
        pageCache?.discard(pos, part)
    }

    suspend fun page(pos: Position, part: Int): ViewerBytes =
        (cached(pos, part, false) ?: download(pos, part)).data

    suspend fun picture(slice: Slice): Picture = picture(slice, cached(slice.pos, slice.part, false))

    private suspend fun picture(slice: Slice, hit: Prepared?): Picture {
        val key = slice.pos to slice.part
        if (hit != null && hit.width == slice.width) hit.picture?.let {
            hit.lastRead = ++readOrder
            return it
        }
        val entry = hit ?: download(slice.pos, slice.part)
        val picture = try {
            decode(entry.data, slice)
        } catch (e: ViewerFailure) {
            discard(slice.pos, slice.part)
            // Retry corrupt cached bytes once, even if disk eviction failed.
            if (hit == null) throw e
            return picture(slice, null)
        }
        entry.picture = picture.forCache(entry.data)
        entry.width = slice.width
        entry.lastRead = ++readOrder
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
            data.total > 0 && data.pages.size == data.total && data.pages.all { it == null || it.validParts() } &&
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
