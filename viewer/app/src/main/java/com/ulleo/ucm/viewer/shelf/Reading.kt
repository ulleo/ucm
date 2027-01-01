package com.ulleo.ucm.viewer.shelf

import androidx.compose.runtime.toMutableStateMap
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

@Serializable
data class Member(
    val bookId: String, val pathId: String = "", val title: String = "",
    val chapter: String = "", val special: Boolean = false, val status: String = "",
    val readable: Boolean = false, val reason: String = "",
    val subtitle: String = "", val group: String = "", val tags: List<String> = emptyList(),
    val authors: List<String> = emptyList(), val series: List<String> = emptyList(), val cover: String = "",
    val pageCount: Long = 0,
    val language: String = "", val category: String = "", val notes: String = "",
    val tagDetails: List<ShelfTag>? = null,
    val tagGroups: List<ShelfTagGroup>? = null,
)

data class ReadingStart(
    val seriesId: String, val member: Member, val page: Int = 1,
    val imageId: String = "", val offset: Float = 0f,
    val manual: Boolean = false,
)

@Serializable
data class ReadingProgress(
    val pathId: String, val bookId: String = "", val page: Int, val total: Int, val scan: Long,
    val finished: Boolean, val imageId: String = "", val offset: Float = 0f,
)

@Serializable
internal data class Card(
    val cardId: String, val title: String, val members: List<Member>,
    val seriesId: String = "", val cover: String = "", val groupIds: List<String> = emptyList(),
)

internal data class ReadingPlan(
    val start: ReadingStart?,
    val lastRead: ReadingProgress?,
    val resume: ReadingStart?,
    val progress: Float,
)

@Serializable
internal data class Removal(val pathId: String, val scan: Long)

@Serializable
private data class Visit(val order: Long, val position: ReadingProgress)

// Path IDs use URL-safe base64. A legacy entry without a GID stays on disk
// under its old key, ineligible for matching until an explicit removal.
private fun registration(pathId: String, bookId: String) =
    if (bookId.isEmpty()) pathId else "$pathId/$bookId"

internal val Member.registration get() = registration(pathId, bookId)
internal val ReadingProgress.registration get() = registration(pathId, bookId)

private val ReadingProgress.valid get() =
    page in 1..total && offset in 0f..1f && (!finished || page == total)

// Per-registration preference entries keep the UI update and persistence tied to the
// same display event. Order comes from this device, never the wall clock.
internal class History(
    stored: Map<String, *> = emptyMap<String, String>(),
    private val save: (Map<String, String?>) -> Unit = {},
) {
    var scan = (stored["scan"] as? String)?.toLongOrNull() ?: 0L
        private set
    // A scan may remove progress even when the visible catalog is unchanged.
    private val records = stored.filterKeys { it != "scan" }.values.mapNotNull { raw ->
        (raw as? String)?.let { runCatching { Json.decodeFromString<Visit>(it) }.getOrNull() }
            ?.takeIf { it.position.valid }?.let { it.position.registration to it }
    }.toMutableStateMap()
    private var sequence = records.values.maxOfOrNull(Visit::order) ?: 0

    fun displayed(progress: ReadingProgress) {
        if (progress.pathId.isBlank() || progress.bookId.isBlank() || !progress.valid) return
        val entry = Visit(++sequence, progress)
        records[progress.registration] = entry
        save(mapOf(progress.registration to Json.encodeToString(entry)))
    }

    fun scanned(through: Long, removed: List<Removal>) {
        if (through <= scan) return
        val changes = mutableMapOf<String, String?>("scan" to through.toString())
        val events = removed.associateBy(Removal::pathId)
        records.entries.removeAll { (key, visit) ->
            val event = events[visit.position.pathId] ?: return@removeAll false
            if (event.scan !in (visit.position.scan + 1)..through) return@removeAll false
            changes[key] = null
            true
        }
        scan = through
        save(changes)
    }

    fun isRead(member: Member) = member.registration in records

    fun finished(member: Member) = records[member.registration]?.position?.finished == true

    // Weight chapters equally, including unread ones. A strip can still be
    // scrolling on the last page. Reserve exactly 1 for fully finished books.
    fun progress(card: Card): Float {
        if (card.members.isEmpty()) return 0f
        var completed = 0
        var partial = 0.0
        for (member in card.members) {
            val visit = records[member.registration]?.position ?: continue
            when {
                visit.finished -> completed++
                visit.page < visit.total -> partial += visit.page.toDouble() / visit.total
                else -> partial += (visit.total - 1 + minOf(.999, visit.offset.toDouble())) / visit.total
            }
        }
        if (completed == card.members.size) return 1f
        return ((completed + partial) / card.members.size).toFloat().coerceAtMost(Math.nextDown(1f))
    }

    fun positionLabel(card: Card): String {
        val last = latest(card)?.position ?: return ""
        val page = "第 ${last.page} 页"
        if (card.seriesId.isEmpty()) return page
        val member = card.members.first { it.registration == last.registration }
        val chapter = member.number().ifBlank { member.title }
        return if (chapter.isBlank()) page else "$chapter · $page"
    }

    private fun latest(card: Card) =
        card.members.mapNotNull { records[it.registration] }.maxByOrNull(Visit::order)

    fun recent(cards: List<Card>): List<Card> =
        cards.mapNotNull { card -> latest(card)?.let { card to it.order } }
            .sortedByDescending { it.second }.map { it.first }

    fun plan(card: Card): ReadingPlan {
        val members = card.members
        val start = members.firstOrNull(Member::readable)?.let { ReadingStart(card.seriesId, it) }
        val last = latest(card)?.position
            ?: return ReadingPlan(start, null, null, 0f)
        val index = members.indexOfFirst { it.registration == last.registration }
        val current = members[index]
        val resume = when {
            current.readable && !last.finished ->
                ReadingStart(card.seriesId, current, last.page, last.imageId, last.offset)
            current.readable && index == members.lastIndex -> start
            else -> members.drop(index + 1).firstOrNull(Member::readable)?.let { ReadingStart(card.seriesId, it) }
        }
        return ReadingPlan(start, last, resume, progress(card))
    }
}
