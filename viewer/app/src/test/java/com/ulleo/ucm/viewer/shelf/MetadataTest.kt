package com.ulleo.ucm.viewer.shelf

import com.ulleo.ucm.viewer.protocol
import org.junit.Assert.*
import org.junit.Test

class MetadataTest {
    @Test fun seriesKeepsDistinctNamespacesAndFirstOccurrenceOfEachValue() {
        val same = "同名"
        val author = ShelfTag("artist", "alpha", same)
        val group = ShelfTag("group", "alpha", same)
        val cosplay = ShelfTag("cosplayer", "beta", "小雪")
        val chinese = ShelfTag("language", "Chinese", "中文")
        val season = ShelfTag("tag", "spring", "春")
        val character = ShelfTag("character", "spring", "春")
        val first = Member("a", language = "中文", category = " 画集 ", notes = "第一行\n第二行",
            tagDetails = listOf(author, group, cosplay, chinese, season, author))
        val other = Member("b", language = "英文", category = "画集", notes = "补记",
            tagDetails = listOf(group, character, season))
        val fields = detailFields(listOf(first, other, first.copy(language = "chinese")), series = true)
        assertEquals(listOf(
            DetailField("作者", tags = listOf(author)), DetailField("社团", tags = listOf(group)),
            DetailField("Coser", tags = listOf(cosplay)), DetailField("语言", "英文", listOf(chinese)),
            DetailField("分类", "画集"),
        ), fields.primary)
        assertEquals(listOf(
            DetailField("角色", tags = listOf(character)), DetailField("通用标签", tags = listOf(season)),
            DetailField("额外备注", "第一行\n第二行\n\n补记"),
        ), fields.additional)
        assertEquals(same, author.label)
        assertEquals("alpha", author.copy(displayName = "").label)
        assertEquals("—", pageLabel(listOf(first)))
        assertEquals("≥ 7", pageLabel(listOf(first, other.copy(pageCount = 7))))
    }

    @Test fun legacyImagesNeverBecomeSearchKeysOrUrlsOnScreen() {
        val icon = "![图](data:image/png;base64," + "A".repeat(10000) + ")"
        val tag = ShelfTag("artist", "alpha", icon + "甲![](https://example.invalid/x(1).jpg)")
        assertEquals("甲", tag.label)
        assertEquals("alpha", tag.copy(displayName = icon).label)
        val old = Member("old", authors = listOf(tag.displayName), tags = listOf(tag.displayName, icon + "乙"))
        val fields = detailFields(listOf(old, old), series = true)
        assertEquals(listOf(DetailField("作者 / 社团 / Coser", "甲")), fields.primary)
        assertEquals(listOf(DetailField("其他标签", "乙")), fields.additional)
        assertEquals("甲乙", cleanTagText("甲![图](https://example.invalid/x(1(2)).jpg)乙"))
        assertEquals("甲乙", cleanTagText("甲![](https://example.invalid/a\\)b)乙"))
        val picture = "晴![小[图]字\\]样](https://example.invalid/private-marker.png)天"
        assertEquals("晴天", cleanTagText(picture))
        assertEquals(ShelfTagKey("tag", "晴天", key(picture)), ShelfTag("tag", picture).key)
        assertEquals("甲", cleanTagText("甲" + icon.dropLast(1)))
        assertEquals("alpha", tag.copy(displayName = "![](https://example.invalid/(nested)").label)
    }

    @Test fun eachChapterResolvesItsOwnGroupsAndSeriesMergeByOriginalKey() {
        val sunrise = ShelfTag("mood", "sunrise", "清晨")
        val dawn = ShelfTag("mood", "dawn", "清晨")
        val spring = ShelfTag("tag", "spring", "春")
        val character = spring.copy(namespace = "character")
        val first = Member("a", tagDetails = listOf(sunrise, spring, dawn), tagGroups = listOf(
            ShelfTagGroup("tag", listOf(1)), ShelfTagGroup("mood", listOf(0, 2)),
        ))
        val second = Member("b", tagDetails = listOf(character, sunrise, spring), tagGroups = listOf(
            ShelfTagGroup("character", listOf(0)), ShelfTagGroup("tag", listOf(2)), ShelfTagGroup("mood", listOf(1)),
        ))
        val chapter = detailFields(listOf(first), series = false).additional
        assertEquals(listOf(
            DetailField("通用标签", tags = listOf(spring)),
            DetailField("自定义「mood」", tags = listOf(sunrise, dawn)),
        ), chapter)
        assertEquals("清晨（sunrise）", chapter.last().labels[sunrise])
        assertEquals("清晨（dawn）", chapter.last().labels[dawn])
        val series = detailFields(listOf(first, second), series = true).additional
        assertEquals(listOf(DetailField("角色", tags = listOf(character))) + chapter, series)
        assertEquals(chapter, detailFields(listOf(first.copy(tagGroups = null)), series = false).additional)
    }

    @Test fun groupedDetailsFollowServerOrderAndRecoverFromIncompleteIndexes() {
        val rain = ShelfTag("weather", "rain")
        val spring = ShelfTag("season", "spring")
        val blank = ShelfTag("", "unknown")
        val book = protocol.decodeFromString<Member>("""{
            "bookId":"a",
            "tagDetails":[{"namespace":"weather","name":"rain"},{"namespace":"season","name":"spring"},
                          {"namespace":"","name":"unknown"}],
            "tagGroups":[{"namespace":"season","indexes":[1]},{"namespace":"weather","indexes":[0]},
                         {"namespace":"","indexes":[2]}]
        }""")
        val fields = detailFields(listOf(book), series = false).additional
        assertEquals(listOf("自定义「season」", "自定义「weather」", "其他标签"), fields.map { it.label })
        assertEquals(listOf(spring, rain, blank), fields.flatMap { it.tags })
        for (indexes in listOf(listOf(0), listOf(0, 2), listOf(0, 0), listOf(3))) {
            val invalid = book.copy(tagGroups = listOf(ShelfTagGroup("weather", indexes)))
            assertEquals(book.tagDetails, detailFields(listOf(invalid), series = false).additional.flatMap { it.tags })
        }
    }

    @Test fun translationsOnlyNeedOriginalNamesWhenDifferentTagsOfTheSameKindWouldLookIdentical() {
        val artist = ShelfTag("artist", "summer", "夏日")
        val other = ShelfTag("artist", "sunny", "夏日")
        val group = artist.copy(namespace = "group")
        val member = Member("one", series = listOf("季节"), tagDetails = listOf(artist, other, group))
        val info = detailFields(listOf(member), series = false)
        val labels = info.primary.first().labels
        assertEquals("夏日（summer）", labels[artist])
        assertEquals("夏日（sunny）", labels[other])
        assertEquals("夏日", TagLabels(listOf(artist, artist, group))[artist])
        assertEquals("夏日", TagLabels(listOf(artist, other, group))[group])
        assertEquals("summer", artist.copy(displayName = "").qualifiedLabel)
        assertEquals(listOf(DetailField("所属系列", "季节")), info.additional)
        assertTrue(detailFields(listOf(member), series = true).additional.isEmpty())
    }

    @Test fun focusRetainsBothPartsOfTheOriginalTagKey() {
        val builtin = ShelfTag("artist", "summer", "夏日")
        val custom = builtin.copy(namespace = "作者")
        assertEquals("作者", builtin.kind)
        assertEquals("自定义「作者」", custom.kind)
        assertNotEquals(builtin.key, custom.key)
        val first = ShelfTag("a", "b:c")
        val second = ShelfTag("a:b", "c")
        assertNotEquals(DetailTarget.Tag(first.key), DetailTarget.Tag(second.key))
        assertEquals(DetailTarget.Tag(first.key), DetailTarget.Tag(first.copy(displayName = "译名").key))
    }
}
