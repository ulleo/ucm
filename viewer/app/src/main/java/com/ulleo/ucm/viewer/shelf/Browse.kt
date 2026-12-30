package com.ulleo.ucm.viewer.shelf

import androidx.compose.runtime.*
import com.ulleo.ucm.viewer.protocol

internal val Updates = Group("updates", "最近更新", "")
internal val Recent = Group("recent", "最近阅读", "")

// Freeze the displayed order while details and the reader use live progress.
internal class Browse(private val history: History, val search: ShelfSearch? = null) {
    val tag get() = search?.singleTag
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
        // A group derived from an author on an older desktop can include
        // the image itself. Clean its label without changing the saved ID.
        catalog = next.copy(groups = next.groups.mapNotNull { group ->
            when {
                group.kind == "pending" -> null
                "![" in group.name -> group.copy(name = cleanTagText(group.name).ifBlank { "未命名分组" })
                else -> group
            }
        })
        catalog?.groups?.firstOrNull { it.groupId == category.groupId }?.let { category = it }
        if (!frozen) order()
    }

    fun select(group: Group) {
        category = group
        focus = ""
        order()
    }

    // Shortcuts search the full library. A folder with the same tag stays
    // separately selectable because it only includes its own group members.
    fun categories(query: String, shortcuts: List<ShelfTag> = emptyList()): List<Group> {
        val text = query.trim()
        return buildList {
            if (text.isEmpty()) addAll(listOf(Updates, Recent))
            for (tag in shortcuts) {
                if (tag.label.contains(text, true) || tag.key.name.contains(text, true)) {
                    add(Group("pinned:" + protocol.encodeToString(tag.key), tag.label, "pinned", tag))
                }
            }
            catalog?.groups.orEmpty().filterTo(this) {
                it.name.contains(text, true) || it.label.contains(text, true) ||
                    it.tag?.key?.name?.contains(text, true) == true
            }
        }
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

    fun focus(card: Card) {
        focus = card.cardId
    }

    fun open(card: Card) {
        focus(card)
        detail = card
    }

    // Only the complete root catalog gives each work (including a series) one chance.
    fun randomChoices(): List<Card> {
        val library = catalog ?: return emptyList()
        if (search != null || library.version.isEmpty()) return emptyList()
        return library.cards.filter { it.members.any(Member::readable) }
    }

    // A random pick may be outside the current folder or search. Leave its focus intact.
    fun openRandom(choices: List<Card>) {
        if (detail == null) detail = choices.randomOrNull()
    }

    // A nested search only needs the selected book until the user backs out
    // of its detail. Keep the root catalog for the category drawer.
    fun leaveForSearch() {
        if (search == null || detail == null) return
        cards = emptyList()
        catalog = null
    }

    fun back() {
        if (detail == null) return select(Updates)
        detail = null
        if (catalog == null) resume()
    }
}
