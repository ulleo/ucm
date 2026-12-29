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
        catalog = next
        if (!frozen) order()
    }

    fun select(group: Group) {
        category = group
        focus = ""
        order()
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
