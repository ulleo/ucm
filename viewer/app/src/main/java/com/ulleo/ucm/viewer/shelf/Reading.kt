package com.ulleo.ucm.viewer.shelf

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

@Serializable
data class Member(
    val bookId: String, val pathId: String = "", val title: String = "",
    val chapter: String = "", val special: Boolean = false, val status: String = "",
    val readable: Boolean = false, val reason: String = "",
    val subtitle: String = "", val group: String = "", val tags: List<String> = emptyList(),
    val authors: List<String> = emptyList(), val series: List<String> = emptyList(), val cover: String = "",
)

data class ReadingStart(
    val seriesId: String, val member: Member, val page: Int = 1,
    val imageId: String = "", val offset: Float = 0f,
    val manual: Boolean = false,
)

@Serializable
data class ReadingProgress(
    val pathId: String, val page: Int, val total: Int, val scan: Long,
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
)

@Serializable
internal data class Removal(val pathId: String, val scan: Long)

@Serializable
private data class Visit(val order: Long, val position: ReadingProgress)

// Per-path preference entries keep the UI update and persistence tied to the
// same display event. Order comes from this device, never the wall clock.
internal class History(
    stored: Map<String, *> = emptyMap<String, String>(),
    private val save: (Map<String, String?>) -> Unit = {},
) {
    var scan = (stored["scan"] as? String)?.toLongOrNull() ?: 0L
        private set
    private val records = stored.filterKeys { it != "scan" }.values.mapNotNull { raw ->
        (raw as? String)?.let { runCatching { Json.decodeFromString<Visit>(it) }.getOrNull() }
    }.associateByTo(mutableMapOf()) { it.position.pathId }
    private var sequence = records.values.maxOfOrNull(Visit::order) ?: 0

    fun displayed(progress: ReadingProgress) {
        if (progress.pathId.isBlank()) return
        val entry = Visit(++sequence, progress)
        records[progress.pathId] = entry
        save(mapOf(progress.pathId to Json.encodeToString(entry)))
    }

    fun scanned(through: Long, removed: List<Removal>) {
        if (through <= scan) return
        val changes = mutableMapOf<String, String?>("scan" to through.toString())
        for (event in removed) {
            val read = records[event.pathId]?.position ?: continue
            if (event.scan in (read.scan + 1)..through) {
                records.remove(event.pathId)
                changes[event.pathId] = null
            }
        }
        scan = through
        save(changes)
    }

    fun isRead(member: Member) = member.pathId in records

    private fun latest(card: Card) =
        card.members.mapNotNull { records[it.pathId] }.maxByOrNull(Visit::order)

    fun recent(cards: List<Card>): List<Card> =
        cards.mapNotNull { card -> latest(card)?.let { card to it.order } }
            .sortedByDescending { it.second }.map { it.first }

    fun plan(card: Card): ReadingPlan {
        val members = card.members
        val start = members.firstOrNull(Member::readable)?.let { ReadingStart(card.seriesId, it) }
        val last = latest(card)?.position
            ?: return ReadingPlan(start, null, null)
        val index = members.indexOfFirst { it.pathId == last.pathId }
        val current = members[index]
        val resume = when {
            current.readable && !last.finished ->
                ReadingStart(card.seriesId, current, last.page, last.imageId, last.offset)
            current.readable && index == members.lastIndex -> start
            else -> members.drop(index + 1).firstOrNull(Member::readable)?.let { ReadingStart(card.seriesId, it) }
        }
        return ReadingPlan(start, last, resume)
    }
}
