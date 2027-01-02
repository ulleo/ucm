package com.ulleo.ucm.viewer.sync

import java.io.IOException
import java.text.Normalizer

private val gidNumber = Regex("[1-9][0-9]{0,18}")

internal fun String.validGid(): Boolean = gidNumber.matches(this)

// EhViewer exports use Unix milliseconds or seconds. Ignore placeholders and
// unrecognized units instead of showing a spurious date near the Unix epoch.
internal fun downloadTimeMillis(raw: String?): Long? {
    val time = raw?.trim()?.toLongOrNull() ?: return null
    return when (time) {
        in 1_000_000_000L..9_999_999_999L -> time * 1_000
        in 1_000_000_000_000L..9_999_999_999_999L -> time
        else -> null
    }
}

// The export can repeat the mapping in DOWNLOADS and DOWNLOAD_DIRNAME.
// Conflicting non-blank names only disqualify the phone originals.
internal class DownloadFolders {
    private val names = mutableMapOf<String, String>()
    private val conflicts = mutableSetOf<String>()

    fun record(gid: String, name: String) {
        if (name.isBlank() || gid in conflicts) return
        if (names.getOrPut(gid) { name } != name) {
            names.remove(gid)
            conflicts += gid
        }
    }

    fun verified(): Map<String, String> = names
    fun issue(gid: String) = if (gid in conflicts) "导出库对同一 GID 记录了不同的下载目录" else ""
}

internal data class EhEntry(
    val id: String,
    val name: String,
    val directory: Boolean,
    val size: Long = -1,
    val modified: Long = -1,
) {
    val image get() = name.substringAfterLast('.', "").lowercase() in images
}

// The directory pass does not walk the child folders. A missing phone copy
// doesn't prevent registering an existing computer copy.
internal fun matchDownloads(records: List<EhBook>, entries: List<EhEntry>, expected: Map<String, String> = emptyMap()): List<EhBook> {
    val books = linkedMapOf<String, EhBook>()
    for (book in records) {
        books[book.gid] = if (books.containsKey(book.gid)) book.copy(problem = "导出库有重复的下载记录") else book
    }
    for (folder in entries) {
        if (!folder.directory) continue
        val gid = folder.name.substringBefore('-').trimStart('0')
        if (!gid.validGid()) continue
        val book = books[gid] ?: EhBook(gid, hasRecord = false, incomplete = "手机目录缺少 DB 下载记录")
        val expectedName = expected[gid]
        books[gid] = if (book.folder.isNotEmpty()) book.copy(problem = "手机有多个同 GID 目录")
        else book.copy(
            folder = folder.id,
            folderName = folder.name,
            title = book.title.ifBlank { folder.name.substringAfter('-', gid) },
            incomplete = if (!expectedName.isNullOrBlank() && expectedName != folder.name)
                "手机目录名与下载记录不符" else book.incomplete,
        )
    }
    return books.values.map {
        if (it.folder.isEmpty()) it.copy(folderName = "", incomplete = "手机上没有对应的下载目录") else it
    }
}

internal val pageColumns = setOf("pages", "pagecount", "totalpages")
private val downloadedColumns = setOf("downloadedpages", "finishedpages")
private val stateColumns = setOf("state", "downloadstate", "status")
private val completedColumns = setOf("completed", "iscompleted", "finished", "isfinished")
private val missingColumns = setOf("legacy", "failedpages")
internal val progressColumns = downloadedColumns + stateColumns + completedColumns + missingColumns

internal data class DownloadEvidence(val pages: Int, val problem: String)

// Downloaded pages alone don't prove completion. Once completion is known,
// they do establish a floor for the on-disk count even without a total.
internal fun downloadEvidence(record: Map<String, String>, gallery: Map<String, String> = emptyMap()): DownloadEvidence {
    val states = stateColumns.mapNotNull(record::get)
    val flags = completedColumns.mapNotNull(record::get)
    val totals = (pageColumns.mapNotNull(record::get) + pageColumns.mapNotNull(gallery::get))
        .map { it.toIntOrNull() ?: -1 }.filter { it != 0 }
    val downloaded = downloadedColumns.mapNotNull(record::get).map { it.toIntOrNull() ?: -1 }
    val pages = totals.firstOrNull() ?: downloaded.firstOrNull() ?: 0
    val problem = when {
        missingColumns.any { it in record && record[it]?.toLongOrNull() != 0L } -> "下载记录中有缺页"
        states.any { it.lowercase() !in setOf("3", "finished", "finish", "complete", "completed", "success") } ->
            "下载状态未完成或无法确认"
        flags.any { it.lowercase() !in setOf("1", "true") } -> "下载记录未标记完成"
        (totals + downloaded).any { it <= 0 || it != pages } -> "下载记录的页数无效或互相矛盾"
        states.isEmpty() && flags.isEmpty() && (totals.isEmpty() || downloaded.isEmpty()) ->
            "导出库没有可确认下载完成的记录"
        else -> ""
    }
    val confirmed = when {
        totals.isNotEmpty() -> totals.distinct().singleOrNull() ?: 0
        problem.isEmpty() -> pages
        else -> 0
    }
    return DownloadEvidence(confirmed.coerceAtLeast(0), problem)
}

private val images = setOf("jpg", "jpeg", "png", "gif", "webp", "bmp", "avif", "jxl", "tif", "tiff", "heic", "heif", "apng")
private val reserved = Regex("(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³]|conin[$]|conout[$])", RegexOption.IGNORE_CASE)
private val partial = setOf("part", "partial", "tmp", "crdownload", "download")

internal fun checkedFiles(entries: List<EhEntry>, pages: Int, check: () -> Unit = {}): List<EhEntry> {
    val names = mutableSetOf<String>()
    val ids = mutableSetOf<String>()
    val files = entries.filter { !it.directory && !it.name.startsWith('.') }.sortedBy { it.name }
    if (files.size > 50_000) throw IOException("每本最多支持 50,000 个文件")
    var total = 0L
    for (file in files) {
        check()
        val name = file.name
        if (name.isEmpty() || name.last() in ". " || name.any { it.isISOControl() || it in "<>:\"/\\|?*" } ||
            name.encodeToByteArray(throwOnInvalidSequence = true).size > 255 ||
            reserved.matches(name.substringBefore('.').trimEnd(' '))) throw IOException("文件名无法安全接收")
        val folded = Normalizer.normalize(name.lowercase(), Normalizer.Form.NFC)
        if (!names.add(folded) || !ids.add(file.id)) throw IOException("原件有重复文件或文件名冲突")
        if (name.substringAfterLast('.', "").lowercase() in partial) throw IOException("手机目录仍有下载中的文件")
        if (file.image && file.size == 0L) throw IOException("手机上有空白图片文件")
        if (file.size > 8L * 1024 * 1024 * 1024 - total) throw IOException("单本原件超过 8 GiB")
        total += file.size.coerceAtLeast(0)
    }
    val pictures = files.filter { it.image }
    if (pictures.isEmpty()) throw IOException("手机上缺少图片")
    if (pages > 0 && pictures.size != pages) throw IOException("手机有 ${pictures.size} 张图片，导出库记录 $pages 页")
    val numbers = pictures.mapNotNull { it.name.substringBeforeLast('.').toIntOrNull() }
    if (numbers.size == pictures.size && (numbers.min() !in 0..1 ||
        numbers.toSet().size != pictures.size || numbers.max() - numbers.min() != numbers.size - 1))
        throw IOException("手机图片页码有缺失或重复")
    return files
}
