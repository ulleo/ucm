package com.ulleo.ucm.viewer.shelf

import com.ulleo.ucm.viewer.protocol
import org.junit.Assert.*
import org.junit.Test

class TagFavoritesTest {
    private val author = ShelfTag("artist", "spring", "春")
    private val circle = ShelfTag("group", "spring", "春")
    private val coser = ShelfTag("cosplayer", "Spring", "春")
    private var stored: String? = null
    private var pins: String? = null
    private fun load() = TagFavorites(stored, pins, { pins = it }) { stored = it }

    @Test fun pinsFollowFavoriteOrderAndIdentityAcrossRenamesAndReopening() {
        val favorites = load()
        favorites.add(author)
        favorites.add(circle)
        favorites.add(coser)
        assertTrue(load().shortcuts.isEmpty())
        favorites.togglePin(author)
        favorites.togglePin(coser)
        favorites.move(author, 2)
        val renamed = author.copy(displayName = "春天")
        favorites.refresh(listOf(renamed))
        assertEquals(listOf(coser, renamed), load().shortcuts)
        favorites.togglePin(coser)
        assertTrue(coser in load())
        assertEquals(listOf(renamed), load().shortcuts)
        favorites.requestRemoval(author)
        favorites.confirm(true)
        favorites.add(author)
        assertTrue(load().shortcuts.isEmpty())
    }

    @Test fun legacyGroupsBecomeUniqueTagsWithoutRestoringADeletedFavorite() {
        val groups = listOf(
            Group("a", "春 (spring)", "folder", author),
            Group("b", "spring", "folder", author),
            Group("c", "社团", "folder", circle),
            Group("folder", "个人目录", "folder"),
            Group("multiple", "多作者", "multiple"),
        )
        val legacy = groups.map { it.groupId }.toSet() + "offline"
        val favorites = load()
        favorites.add(coser)
        favorites.add(circle)
        val rest = favorites.importGroups(groups, legacy)
        assertEquals(setOf("folder", "multiple", "offline"), rest)
        assertEquals(listOf(coser, circle, author), load().tags)
        assertEquals(listOf(circle, author), load().shortcuts)
        favorites.toggle(author)
        favorites.confirm(true)
        assertEquals(rest, load().importGroups(groups, rest))
        assertEquals(listOf(coser, circle), load().tags)
    }

    @Test fun orderAndUpdatedTranslationsSurviveReopeningWithoutMergingSameNames() {
        val favorites = load()
        val updated = author.copy(displayName = "春天")
        favorites.add(author)
        favorites.add(circle)
        favorites.add(coser)
        favorites.add(updated)
        assertEquals(listOf(author, circle, coser), load().tags)
        assertTrue(updated in favorites)
        assertFalse(author.copy(name = "Spring") in favorites)
        favorites.move(updated, -1)
        favorites.move(coser, 1)
        assertEquals(listOf(author, circle, coser), favorites.tags)
        favorites.move(coser, -1)
        favorites.move(updated, 1)
        favorites.refresh(listOf(updated, ShelfTag("artist", "missing")))
        assertEquals(listOf(coser, updated, circle), load().tags)
    }

    @Test fun removalRequiresConfirmationAndNeverChangesOtherNamespaces() {
        val favorites = load()
        favorites.requestRemoval(author)
        assertTrue(load().tags.isEmpty())
        assertNull(favorites.removing)
        favorites.add(author)
        favorites.add(circle)
        val current = author.copy(displayName = "春天")
        favorites.requestRemoval(current)
        assertEquals(current, favorites.removing)
        assertEquals(listOf(author, circle), load().tags)
        favorites.confirm(false)
        assertNull(favorites.removing)
        assertEquals(listOf(author, circle), load().tags)
        favorites.requestRemoval(current)
        favorites.confirm(true)
        assertNull(favorites.removing)
        assertEquals(listOf(circle), load().tags)
    }

    @Test fun damagedOrDuplicateEntriesCannotBreakTheDrawer() {
        stored = "invalid"
        assertTrue(load().tags.isEmpty())
        stored = protocol.encodeToString(listOf(author, circle, author.copy(displayName = "")))
        assertEquals(listOf(author, circle), load().tags)
    }
}
