package com.ulleo.ucm.viewer.shelf

import org.junit.Assert.*
import org.junit.Test

class HistoryTest {
    private val one = Member("1", "one", "四季", "1", readable = true)
    private val combined = Member("2", "two", "四季", "2-3", readable = true)
    private val seasons = Card("series:1", "四季", listOf(one, combined), seriesId = "1")
    private val history = History()

    @Test fun resumeUsesLastDisplayedPageEvenAfterTurningBack() {
        assertEquals(ReadingStart("1", one), history.plan(seasons).start)
        assertNull(history.plan(seasons).lastRead)
        history.displayed(ReadingProgress("one", "1", 3, 4, 0, false))
        history.displayed(ReadingProgress("two", "2", 16, 18, 0, false))
        history.displayed(ReadingProgress("two", "2", 15, 18, 0, false))
        val plan = history.plan(seasons)
        assertEquals(ReadingStart("1", one), plan.start)
        assertEquals(ReadingStart("1", combined, 15), plan.resume)
        assertEquals("two", plan.lastRead?.pathId)
        assertTrue(history.isRead(one))
        assertTrue(history.isRead(combined))
    }

    @Test fun automaticDestinationsSkipOnlyUnavailableChaptersAndWaitAtTheLastPage() {
        val pending = one.copy(pathId = "", readable = false, status = "organized")
        val extra = Member("4", "extra", special = true, readable = true)
        val end = listOf(pending, combined, Member("3", chapter = "4"))
        val waiting = seasons.copy(members = end)
        val updated = seasons.copy(members = end + extra)
        assertEquals(ReadingStart("1", combined), history.plan(waiting).start)
        history.displayed(ReadingProgress("two", "2", 18, 18, 0, false, "strip", .52f))
        assertEquals(ReadingStart("1", combined, 18, "strip", .52f), history.plan(waiting).resume)
        history.displayed(ReadingProgress("two", "2", 18, 18, 0, true))
        assertNull(history.plan(waiting).resume)
        assertEquals(18, history.plan(waiting).lastRead?.page)
        assertEquals(ReadingStart("1", extra), history.plan(updated).resume)
        history.displayed(ReadingProgress("extra", "4", 1, 1, 0, true))
        assertEquals(ReadingStart("1", combined), history.plan(updated).resume)
        val single = Card("book:4", "雨", listOf(extra))
        assertEquals(ReadingStart("", extra), history.plan(single).resume)
        history.displayed(ReadingProgress("two", "2", 5, 18, 0, false))
        val stale = combined.copy(readable = false, reason = "缺包")
        assertEquals(ReadingStart("1", extra), history.plan(seasons.copy(members = listOf(stale, extra))).resume)
        val blocked = history.plan(seasons.copy(members = listOf(stale)))
        assertNull(blocked.start)
        assertNull(blocked.resume)
        assertEquals(5, blocked.lastRead?.page)
    }

    @Test fun recentProjectsIntoAllCurrentSeriesOnceWithStableTiesAndSurvivesReopening() {
        val disk = mutableMapOf<String, String?>()
        val first = History(disk, disk::putAll)
        val rain = Card("book:5", "雨", listOf(Member("5", "rain", readable = true)))
        val second = Card("series:2", "四季", listOf(combined), seriesId = "2")
        val cards = listOf(seasons, second, rain)
        first.displayed(ReadingProgress("one", "1", 1, 4, 0, false))
        first.displayed(ReadingProgress("two", "2", 2, 18, 0, false))
        first.displayed(ReadingProgress("rain", "5", 4, 4, 0, true))
        val reopened = History(disk, disk::putAll)
        val recent = reopened.recent(cards)
        assertEquals(listOf(rain, seasons, second), recent)
        assertEquals(ReadingStart("2", combined, 2), reopened.plan(second).resume)
        reopened.displayed(ReadingProgress("one", "1", 1, 4, 0, false))
        assertEquals(listOf(seasons, rain, second), reopened.recent(cards))
        assertEquals(rain, recent.first())
        assertFalse(reopened.isRead(combined.copy(pathId = "elsewhere")))
        assertFalse(reopened.isRead(combined.copy(pathId = "")))
    }
}
