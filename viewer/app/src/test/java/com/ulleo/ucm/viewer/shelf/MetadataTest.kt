package com.ulleo.ucm.viewer.shelf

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
            DetailField("其他标签", tags = listOf(season, character), includeKind = true),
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
        assertEquals(listOf(DetailField("其他标签", "乙", includeKind = true)), fields.additional)
        assertEquals("甲乙", cleanTagText("甲![图](https://example.invalid/x(1(2)).jpg)乙"))
        assertEquals("甲乙", cleanTagText("甲![](https://example.invalid/a\\)b)乙"))
        val picture = "晴![小[图]字\\]样](https://example.invalid/private-marker.png)天"
        assertEquals("晴天", cleanTagText(picture))
        assertEquals(ShelfTagKey("tag", "晴天", key(picture)), ShelfTag("tag", picture).key)
        assertEquals("甲", cleanTagText("甲" + icon.dropLast(1)))
        assertEquals("alpha", tag.copy(displayName = "![](https://example.invalid/(nested)").label)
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
