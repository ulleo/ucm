package com.ulleo.ucm.viewer.shelf

import androidx.compose.runtime.*

internal val Updates = Group("updates", "最近更新", "")
internal val Recent = Group("recent", "最近阅读", "")

// Freeze the displayed order while details and the reader use live progress.
internal class Browse(private val history: History) {
    var catalog by mutableStateOf<Catalog?>(null)
        private set
    var category by mutableStateOf(Updates)
        private set
    var cards by mutableStateOf(listOf<Card>())
        private set
    var focus by mutableStateOf("")
        private set
    var detail by mutableStateOf<Card?>(null)
        private set
    var refresh by mutableIntStateOf(0)
        private set

    fun resume() {
        if (detail != null) return
        refresh++
        order()
    }

    fun show(next: Catalog) {
        val frozen = detail != null && !catalog?.version.isNullOrEmpty()
        catalog = next.copy(groups = next.groups.filterNot { it.kind == "pending" })
        if (!frozen) order()
    }

    fun select(group: Group) {
        category = group
        focus = ""
        order()
    }

    fun categories(query: String, favorites: Set<String>): List<Group> {
        val text = query.trim()
        val matching = catalog?.groups.orEmpty().filter { it.name.contains(text, ignoreCase = true) }
        val (pinned, others) = matching.partition { it.groupId in favorites }
        return if (text.isEmpty()) listOf(Updates, Recent) + pinned + others else pinned + others
    }

    private fun order() {
        val page = catalog ?: return
        cards = when (category) {
            Updates -> page.cards
            Recent -> if (page.version.isEmpty()) emptyList() else history.recent(page.cards)
            else -> page.group(category.groupId)
        }
        if (cards.none { it.cardId == focus }) focus = cards.firstOrNull()?.cardId.orEmpty()
    }

    fun open(card: Card) {
        focus = card.cardId
        detail = card
    }

    fun back() {
        if (detail != null) detail = null else select(Updates)
    }
}
