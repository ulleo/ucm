package com.ulleo.ucm.viewer.shelf

import com.ulleo.ucm.viewer.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.serialization.Serializable
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.DataInputStream
import java.io.DataOutputStream
import java.nio.ByteBuffer

@Serializable
internal data class Group(val groupId: String, val name: String, val kind: String, val tag: ShelfTag? = null) {
    val label get(): String {
        val title = if (tag == null || name.contains(tag.label)) name else "${tag.label} · $name"
        return if (tag?.key?.nameHash.isNullOrEmpty()) title else "$title（原名带图）"
    }
}

@Serializable
internal data class Catalog(
    val version: String, val cards: List<Card>, val groups: List<Group>,
    // Older clients discarded group tags even when the server had sent them.
    val storesGroupTags: Boolean = false,
) {
    fun group(id: String) = cards.filter { id in it.groupIds }
}

@Serializable
private data class Batch(
    val version: String, val library: ViewerLibrary, val cards: List<Card>, val groups: List<Group>,
    val scan: Long, val removed: List<Removal>,
    val snapshotId: String, val cursor: String, val unchanged: Boolean,
)

private fun ShelfTag.identity() = JSONObject(protocol.encodeToString(key))

internal class ShelfSearch(text: String = "", selected: List<ShelfTag> = emptyList()) {
    constructor(tag: ShelfTag) : this(selected = listOf(tag))

    val query = text.trim()
    val tags = selected.distinctBy(ShelfTag::key)
    val singleTag = tags.singleOrNull()?.takeIf { query.isEmpty() }

    init { require(query.isNotEmpty() || tags.isNotEmpty()) }

    // Display order and language do not affect the intersection. Keep old
    // single-tag cache entries but distinguish full-text from title-only results.
    val cacheName = if (singleTag != null) "tag-" + key(protocol.encodeToString(singleTag.key))
        else "search-" + key(protocol.encodeToString(listOf(query) + tags.map { protocol.encodeToString(it.key) }.sorted()))

    fun applyTo(request: JSONObject) {
        if (query.isNotEmpty()) request.put("query", query)
        if (singleTag != null) request.put("tag", singleTag.identity())
        else if (tags.isNotEmpty()) request.put("tags", JSONArray(tags.map { it.identity() }))
    }
}

@Serializable
private data class Suggestions(val tags: List<ShelfTag>)

internal class Shelf(
    private val remote: ViewerRemote, val history: History, budget: Long = 256L shl 20,
) {
    val cache = ShelfCache(remote, budget)
    private val covers = Semaphore(3)
    private val icons = Semaphore(2)
    private val pending = mutableMapOf<String, CompletableDeferred<Unit>>()

    // One atomic cache entry contains both the preview and its complete
    // index. A preview has no version and cannot validate a refresh or scan.
    private fun encodeCatalog(catalog: Catalog): ByteArray {
        val all = protocol.encodeToString(catalog).encodeToByteArray()
        if (catalog.cards.size <= 24) return all
        val first = Catalog("", catalog.cards.take(24), catalog.groups)
        val preview = protocol.encodeToString(first).encodeToByteArray()
        if (preview.size > 128 * 1024) return all
        return ByteBuffer.allocate(8 + preview.size + all.size)
            .putInt(preview.size).putInt(all.size).put(preview).put(all).array()
    }

    private fun catalogName(search: ShelfSearch?) = search?.cacheName ?: "catalog"

    suspend fun suggestions(text: String): List<ShelfTag> = withContext(Dispatchers.IO) {
        val body = remote.post("tags", JSONObject().put("query", text).toString())
        protocol.decodeFromString<Suggestions>(body).tags
    }

    suspend fun <T : Any> tagIcon(tag: ShelfTag, decode: (ByteArray) -> T?): T? = withContext(Dispatchers.IO) {
        if (tag.icon.isBlank()) return@withContext null
        val name = "icon-" + key(tag.icon)
        cache.read(name) { file -> decode(file.readBytes()) }?.let { return@withContext it }
        val request = JSONObject().put("tag", tag.identity()).put("version", tag.icon)
        val result = icons.withPermit { remote.fetch("tag-icon", request.toString()) }
        if (result.version != tag.icon || result.contentType != "image/png") return@withContext null
        val decoded = decode(result.bytes) ?: return@withContext null
        ensureActive()
        cache.store(name, result.bytes)
        decoded
    }

    suspend fun cachedCatalog(search: ShelfSearch? = null, preview: (Catalog) -> Unit = {}): Catalog? {
        val bytes = withContext(Dispatchers.IO) { cache.read(catalogName(search)) } ?: return null
        var start = 0
        if (bytes.size > 8 && bytes[0] == 0.toByte()) {
            val header = ByteBuffer.wrap(bytes)
            val size = header.int
            if (size !in 1..minOf(128 * 1024, bytes.size - 9) || header.int != bytes.size - 8 - size) return null
            start = 8 + size
            val first = withContext(Dispatchers.Default) {
                runCatching { protocol.decodeFromString<Catalog>(bytes.decodeToString(8, start)) }.getOrNull()
            }
            if (first != null && first.version.isEmpty()) preview(first)
        }
        return withContext(Dispatchers.Default) {
            runCatching { protocol.decodeFromString<Catalog>(bytes.decodeToString(start)) }.getOrNull()
                ?.takeIf { it.version.isNotEmpty() }
        }
    }

    private suspend fun batch(request: JSONObject): Batch = withContext(Dispatchers.IO) {
        val page = protocol.decodeFromString<Batch>(remote.post("catalog", request.toString()))
        if (page.library != remote.library || page.version.isEmpty()) invalid()
        page
    }

    suspend fun refresh(previous: Catalog?, search: ShelfSearch? = null, preview: (Catalog) -> Unit = {}): Catalog {
        val valid = previous?.takeIf { it.storesGroupTags || search != null }
        val query = JSONObject().put("version", valid?.version.orEmpty()).put("scan", history.scan)
        search?.applyTo(query)
        val first = try {
            batch(query)
        } catch (e: ViewerFailure) {
            if (search != null && e.code == "invalid") throw ViewerFailure("unsupported", "请更新电脑端 UCM 后再搜索")
            throw e
        }
        if (first.unchanged) {
            if (valid == null || valid.version != first.version || first.cursor.isNotEmpty()) invalid()
            if (search == null) history.scanned(first.scan, first.removed)
            return valid
        }
        if (first.snapshotId.isEmpty()) invalid()
        val seen = hashSetOf<String>()
        val cards = first.cards.toMutableList()
        var cursor = first.cursor
        if (previous == null && cursor.isNotEmpty()) preview(Catalog("", first.cards, first.groups))
        while (cursor.isNotEmpty()) {
            if (!seen.add(cursor)) invalid()
            val page = batch(JSONObject().put("cursor", cursor))
            if (page.snapshotId != first.snapshotId || page.version != first.version ||
                page.scan != first.scan || page.unchanged || page.cards.isEmpty()) invalid()
            cards.addAll(page.cards)
            cursor = page.cursor
        }
        if (cards.distinctBy(Card::cardId).size != cards.size) invalid()
        val catalog = Catalog(first.version, cards, first.groups, storesGroupTags = true)
        withContext(Dispatchers.IO) {
            val bytes = encodeCatalog(catalog)
            ensureActive()
            cache.store(catalogName(search), bytes)
        }
        if (search == null) history.scanned(first.scan, first.removed)
        return catalog
    }

    suspend fun detail(id: String, offline: Boolean = false, metadata: Boolean = true): Detail = withContext(Dispatchers.IO) {
        // List rows only need page counts. They must neither fetch notes nor
        // overwrite the full record previously opened by the reader.
        val basic = "detail-" + key(id)
        val full = "metadata-" + key(id)
        val name = if (metadata) full else basic
        fun cached(file: String) = cache.read(file)?.let {
            runCatching { protocol.decodeFromString<DetailReply>(it.decodeToString()) }.getOrNull()
        }?.takeIf { it.card?.cardId == id }
        val stored = cached(name)
        try {
            if (offline) throw ViewerFailure("offline", "电脑离线，重试以查看最新详情")
            val request = JSONObject().put("cardId", id).put("version", stored?.version.orEmpty())
            request.put("operation", if (metadata) "metadata" else "counts")
            val body = remote.post("detail", request.toString())
            val reply = protocol.decodeFromString<DetailReply>(body)
            if (reply.unchanged) {
                if (stored?.version != reply.version) invalid()
                return@withContext Detail(stored.card ?: invalid())
            }
            val card = reply.card ?: invalid()
            if (card.cardId != id || card.members.isEmpty()) invalid()
            ensureActive()
            cache.store(name, body.encodeToByteArray())
            Detail(card)
        } catch (e: ViewerFailure) {
            if (e.code == "gone") {
                cache.discard(basic)
                cache.discard(full)
            }
            if (e.code !in setOf("offline", "busy", "retry")) throw e
            val old = stored?.card ?: cached(if (metadata) basic else full)?.card ?: throw e
            val members = old.members.map {
                // Counts omit cover IDs. A cached chapter cover is keyed by its book ID.
                it.copy(cover = it.cover.ifEmpty { it.bookId }, readable = false, reason = it.reason.ifEmpty { e.message })
            }
            Detail(old.copy(members = members), e.message)
        }
    }

    private fun cachedCover(name: String) = cache.read(name)?.let { bytes ->
        runCatching {
            DataInputStream(bytes.inputStream()).use { it.readUTF() to it.readBytes() }
        }.getOrNull()
    }

    // A series and its first chapter can show the same image simultaneously.
    // Let a newer request win for both views, even if an old response arrives last.
    suspend fun cover(id: String, offline: Boolean = false, preview: (ByteArray) -> Unit = {}): ByteArray? =
        withContext(Dispatchers.IO) {
            val name = "cover-" + key(id)
            val old = cachedCover(name)
            if (offline) return@withContext old?.second
            ensureActive()
            old?.second?.let(preview)
            val ticket = CompletableDeferred<Unit>()
            synchronized(pending) { pending[name] = ticket }
            try {
                val request = JSONObject().put("cover", id).put("version", old?.first.orEmpty())
                val result = try {
                    covers.withPermit { remote.fetch("cover", request.toString()) }
                } catch (e: ViewerFailure) {
                    when (e.code) {
                        "gone" -> null
                        "offline", "busy", "retry" -> return@withContext old?.second
                        else -> return@withContext null
                    }
                }
                ensureActive()
                val newer = synchronized(pending) {
                    if (pending[name] === ticket) {
                        if (result == null) {
                            cache.discard(name)
                            return@withContext null
                        }
                        if (result.unchanged) return@withContext old?.second
                        val buffer = ByteArrayOutputStream()
                        DataOutputStream(buffer).use {
                            it.writeUTF(result.version)
                            it.write(result.bytes)
                        }
                        cache.store(name, buffer.toByteArray())
                        return@withContext result.bytes
                    }
                    pending[name]
                }
                newer?.await()
                cachedCover(name)?.second
            } finally {
                synchronized(pending) { pending.remove(name, ticket) }
                ticket.complete(Unit)
            }
        }
}

@Serializable
private data class DetailReply(val version: String, val unchanged: Boolean, val card: Card? = null)

internal data class Detail(val card: Card, val message: String = "")

// A list row can be disposed while scrolling or opening a book. Keep only its
// count until the next refresh. The existing detail cache handles offline use.
internal class PageCounts(private val shelf: Shelf, private val offline: Boolean) {
    private val requests = Semaphore(2)
    private val labels = mutableMapOf<String, String>()

    suspend fun label(book: Card): String = labels.getOrPut(book.cardId) { load(book) }

    private suspend fun load(book: Card): String {
        if (book.members.none { it.readable && it.status == "packed" }) return "—"
        val members = try {
            requests.withPermit { shelf.detail(book.cardId, offline, metadata = false).card.members }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            return "—"
        }
        if (members.size != book.members.size || members.indices.any {
            members[it].registration != book.members[it].registration || members[it].status != book.members[it].status
        }) return "—"
        return pageLabel(members)
    }
}

internal fun pageLabel(members: List<Member>): String {
    val pages = members.sumOf { it.pageCount.coerceAtLeast(0) }
    return when {
        pages == 0L -> "—"
        members.any { it.pageCount <= 0 } -> "≥ $pages"
        else -> pages.toString()
    }
}
