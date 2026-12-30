package com.ulleo.ucm.viewer.shelf

import kotlinx.serialization.Serializable

// Match the desktop parser for older labels in the device cache.
private fun String.tagPartEnd(start: Int, open: Char, close: Char): Int {
    var depth = 1
    var i = start
    while (i < length) {
        when (this[i]) {
            '\\' -> i++
            open -> depth++
            close -> if (--depth == 0) return i
        }
        i++
    }
    return length
}

internal fun cleanTagText(value: String): String {
    if ("![" !in value) return value.trim()
    return buildString {
        var next = 0
        var plain = 0
        while (next < value.length) {
            val start = value.indexOf("![", next)
            if (start == -1) break
            next = value.tagPartEnd(start + 2, '[', ']') + 1
            if (value.getOrNull(next) != '(') continue
            append(value, plain, start)
            next = (value.tagPartEnd(next + 1, '(', ')') + 1).coerceAtMost(value.length)
            plain = next
        }
        append(value, plain, value.length)
    }.trim()
}

@Serializable
internal data class ShelfTagKey(
    val namespace: String, val name: String, val nameHash: String = "",
) : java.io.Serializable

@Serializable
data class ShelfTagGroup(val namespace: String, val indexes: List<Int>)

@Serializable
data class ShelfTag(
    val namespace: String, val name: String, val displayName: String = "", val icon: String = "",
    val nameHash: String = "",
) {
    // Special case for an older cached tag with an image in the original
    // name. The server resolves its exact identity without receiving pixels.
    @kotlinx.serialization.Transient
    internal val key = if ("![" in name && cleanTagText(name) != name.trim()) {
        ShelfTagKey(namespace, cleanTagText(name), key(name))
    } else ShelfTagKey(namespace, name, nameHash)
    val kind get() = when (namespace) {
        "artist" -> "作者"
        "group" -> "社团"
        "cosplayer" -> "Coser"
        "language" -> "语言"
        "character" -> "角色"
        "parody" -> "原作"
        "female" -> "女性"
        "male" -> "男性"
        "other" -> "其他"
        "tag" -> "通用标签"
        else -> if (namespace.isBlank()) "通用标签" else "自定义「$namespace」"
    }
    val label get() = cleanTagText(displayName).ifEmpty { key.name.trim() }
        .ifEmpty { if (key.nameHash.isEmpty()) "" else "图标标签" }
    val qualifiedLabel get(): String {
        val text = label
        val original = key.name.trim()
        val details = buildList {
            if (text != original && original.isNotEmpty()) add(original)
            if (key.nameHash.isNotEmpty()) add("原名带图")
        }
        return if (details.isEmpty()) text else "$text（${details.joinToString("，")}）"
    }
}

// The type already distinguishes an artist and a group with the same label.
// Only disambiguate translations shared by distinct names within a type.
internal class TagLabels(tags: List<ShelfTag>) {
    private val counts = tags.distinctBy(ShelfTag::key).groupingBy { it.namespace to it.label }.eachCount()

    operator fun get(tag: ShelfTag): String =
        if ((counts[tag.namespace to tag.label] ?: 0) > 1) tag.qualifiedLabel else tag.label
}

internal data class DetailField(
    val label: String, val text: String = "", val tags: List<ShelfTag> = emptyList(),
) {
    val labels = TagLabels(tags)
}

internal class WorkInfo(val primary: List<DetailField>, val additional: List<DetailField>) {
    val fold = primary.any { field ->
        field.tags.size > 2 || field.text.length > 24 || '\n' in field.text ||
            field.tags.any { field.labels[it].length > 12 }
    }
}

private val creators = listOf("artist", "group", "cosplayer")
private val additionalKinds = listOf("character", "parody", "male", "female", "other", "tag")

// Indexes refer to one member's tagDetails, even when showing the whole series.
private fun Member.indexedTags(): Map<String, List<ShelfTag>>? {
    val tags = tagDetails ?: return null
    val groups = tagGroups ?: return null
    val seen = BooleanArray(tags.size)
    val result = linkedMapOf<String, List<ShelfTag>>()
    for (group in groups) {
        if (group.namespace in result) return null
        result[group.namespace] = group.indexes.map { index ->
            if (index !in tags.indices || seen[index] || tags[index].namespace != group.namespace) return null
            seen[index] = true
            tags[index]
        }
    }
    return result.takeIf { seen.all { it } }
}

internal fun detailFields(members: List<Member>, series: Boolean): WorkInfo {
    fun lines(values: List<String>, separator: String = " · ") =
        values.map(String::trim).filter(String::isNotEmpty).distinct().joinToString(separator)
    fun MutableList<DetailField>.field(
        title: String, text: String = "", tags: List<ShelfTag> = emptyList(),
    ) {
        if (text.isNotEmpty() || tags.isNotEmpty()) add(DetailField(title, text, tags))
    }

    val tags = linkedMapOf<String, MutableList<ShelfTag>>()
    val seen = mutableSetOf<ShelfTagKey>()
    var orderKinds = series
    for (member in members) {
        val groups = member.indexedTags() ?: run {
            orderKinds = true
            member.tagDetails.orEmpty().groupBy(ShelfTag::namespace)
        }
        for ((namespace, values) in groups) {
            for (tag in values) {
                if (tag.key.name.isBlank() && tag.key.nameHash.isEmpty()) continue
                if (tag.label.isBlank() || !seen.add(tag.key)) continue
                tags.getOrPut(namespace.ifBlank { "" }) { mutableListOf() }.add(tag)
            }
        }
    }
    val languages = tags.remove("language").orEmpty()
    val languageNames = languages.flatMap { listOf(it.key.name, cleanTagText(it.displayName), it.label) }
        .map { it.trim().lowercase() }.toSet()
    // Legacy responses only have translated strings. Do not infer namespaces
    // or offer an exact search when the original tag identity is unknown.
    val old = members.filter { it.tagDetails == null }
    val names = old.flatMap(Member::authors).map(::cleanTagText).toSet()
    val primary = buildList<DetailField> {
        for (kind in creators) {
            val values = tags.remove(kind) ?: continue
            field(values.first().kind, tags = values)
        }
        field("作者 / 社团 / Coser", lines(names.toList()))
        field("语言", lines(members.map(Member::language).filterNot { it.trim().lowercase() in languageNames }), languages)
        field("分类", lines(members.map(Member::category)))
    }
    val additional = buildList<DetailField> {
        if (!series) field("所属系列", lines(members.flatMap(Member::series)))
        val unclassified = tags.remove("").orEmpty()
        // A later chapter may introduce an earlier kind, and old servers send no order.
        if (orderKinds) {
            for (kind in additionalKinds) {
                val values = tags.remove(kind) ?: continue
                field(values.first().kind, tags = values)
            }
        }
        for (values in tags.values) field(values.first().kind, tags = values)
        field("其他标签", lines(old.flatMap(Member::tags).map(::cleanTagText).filterNot { it in names }), unclassified)
        field("额外备注", lines(members.map(Member::notes), "\n\n"))
        field("目标分组", lines(members.map { cleanTagText(it.group) }))
    }
    return WorkInfo(primary, additional)
}
