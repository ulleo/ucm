package com.ulleo.ucm.viewer.sync

import android.content.Context
import android.net.Uri
import android.os.StatFs
import android.system.ErrnoException
import android.system.OsConstants
import androidx.core.net.toUri
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.StandardOpenOption
import java.security.MessageDigest
import java.util.zip.Deflater
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream

internal class SourceChanged(message: String = "手机目录或导出库已变化，请重新检查增量") : IOException(message)
internal class NoSpace : IOException("手机可用空间不足，请释放空间后继续同步")
private const val maxBook = 8L shl 30
private const val reserve = 8L shl 20

internal fun compareBooks(books: List<EhBook>, matches: List<SyncMatch>): List<EhBook> {
    val byId = matches.associateBy { it.gid }
    if (byId.size != books.size || matches.size != books.size) throw IOException("电脑返回的清单不完整")
    return books.map { book ->
        val result = byId[book.gid] ?: throw IOException("电脑返回的编号与手机不一致")
        val problem = when {
            book.problem.isNotBlank() -> book.problem
            result.kind == "skip" -> result.reason.ifBlank { "无法确认电脑原件" }
            result.pages > 0 && result.pages < book.pages ->
                "电脑原件只有 ${result.pages} 张图片，导出库记录 ${book.pages} 页，请核对原件"
            result.kind == "existing" || result.kind == "packed" -> ""
            !book.hasRecord -> "手机导出库缺少下载记录"
            result.kind == "register" -> ""
            result.kind != "new" && result.kind != "restore" -> "无法确认同步分类"
            book.folder.isEmpty() -> "手机上没有对应的下载目录"
            else -> book.incomplete
        }
        if (problem.isNotBlank()) book.copy(kind = "skip", reason = problem)
        else book.copy(kind = result.kind, reason = result.reason, identity = result.identity,
            bytes = if (result.kind == "register") 0 else -1)
    }
}

internal fun EhBook.withSizes(pages: EhPages): EhBook {
    val size = if (pages.files.any { it.bytes < 0 }) -1 else pages.files.sumOf { it.bytes }
    return copy(files = pages.files.size, bytes = size, fingerprint = pages.fingerprint,
        contentFingerprint = pages.contentFingerprint, coverDigest = pages.coverDigest)
}

internal fun EhBook.verifyPages(pages: EhPages): EhPages {
    if (pages.fingerprint != fingerprint) throw SourceChanged("GID $gid 的原件已变化，请重新检查增量")
    if (pages.contentFingerprint.isNotEmpty()) verifyContent(pages.contentFingerprint)
    return pages
}

internal fun EhBook.verifyContent(actual: String) {
    if (contentFingerprint.isEmpty() || actual != contentFingerprint)
        throw SourceChanged("GID $gid 的原件内容已变化，请重新检查增量")
}

internal fun verifyExport(plan: SyncPlan, selected: List<EhBook>, actual: EhExport) {
    if (plan.digest != actual.digest || plan.databaseBytes != actual.bytes) throw SourceChanged()
    val now = actual.books.associateBy { it.gid }
    for (book in selected) {
        val entry = now[book.gid] ?: throw SourceChanged()
        if (!entry.hasRecord || entry.problem.isNotBlank() || entry.folder != book.folder ||
            (book.folderName != null && entry.folderName != book.folderName) ||
            (book.transfer && (entry.incomplete.isNotBlank() || entry.pages != book.pages))) throw SourceChanged()
    }
}

internal fun packFiles(
    gid: String,
    files: List<EhFile>,
    output: OutputStream,
    open: (EhFile) -> InputStream,
    check: () -> Unit,
): String {
    // Each file contributes one fixed-size digest in manifest order. The
    // ledger retains a single digest per book, independent of page count.
    val contents = MessageDigest.getInstance("SHA-256")
    ZipOutputStream(output.buffered(128 * 1024)).use { zip ->
        zip.setLevel(Deflater.BEST_SPEED)
        val buffer = ByteArray(128 * 1024)
        var total = 0L
        for (file in files) {
            check()
            open(file).use { source ->
                val input = source.originalStream()
                val hash = MessageDigest.getInstance("SHA-256")
                zip.putNextEntry(ZipEntry("$gid/${file.name}"))
                var bytes = 0L
                while (true) {
                    check()
                    val n = input.read(buffer)
                    if (n < 0) break
                    total += n
                    bytes += n
                    if (total > maxBook) throw IOException("单本原件超过 8 GiB")
                    hash.update(buffer, 0, n)
                    zip.write(buffer, 0, n)
                }
                if (file.bytes >= 0 && bytes != file.bytes) throw SourceChanged()
                contents.update(hash.digest())
            }
            zip.closeEntry()
        }
    }
    return contents.digest().toHexString()
}

internal class SyncArchive(
    private val context: Context,
    private val files: EhFiles,
    private val ledger: SyncLedger,
) {
    // Do not evict cached reading data to make room for an optional advance ZIP.
    private val space get() = StatFs(context.noBackupFilesDir.path).availableBytes

    fun room(book: EhBook) = space > reserve + book.bytes.coerceAtLeast(0) +
        book.files.toLong() * 256 + book.bytes.coerceAtLeast(0) / 100

    suspend fun verify(tree: Uri, book: EhBook): EhPages {
        val job = currentCoroutineContext()
        return book.verifyPages(files.files(tree, book) { job.ensureActive() })
    }

    suspend fun prepare(tree: Uri, book: EhBook, allocated: () -> Unit): File {
        if (!room(book)) throw NoSpace()
        val pages = verify(tree, book)
        val job = currentCoroutineContext()
        job.ensureActive()
        try {
            val file = ledger.allocate(book.gid)
            allocated()
            ledger.verify(book.gid, file)
            Files.newOutputStream(file.toPath(), StandardOpenOption.WRITE, LinkOption.NOFOLLOW_LINKS).use { stream ->
                var checkAfter = 0L
                val packed = packFiles(book.gid, pages.files, stream, { entry ->
                    context.contentResolver.openInputStream(entry.uri.toUri()) ?: throw IOException("手机原件无法读取")
                }) {
                    job.ensureActive()
                    if (System.nanoTime() >= checkAfter) {
                        if (space < reserve) throw NoSpace()
                        checkAfter = System.nanoTime() + 250_000_000L
                    }
                }
                book.verifyContent(packed)
            }
            job.ensureActive()
            if (file.length() > maxBook) throw IOException("单本 ZIP 超过 8 GiB")
            return file
        } catch (e: Exception) {
            job.ensureActive()
            if (space < reserve || generateSequence<Throwable>(e) { it.cause }.any {
                it is ErrnoException && it.errno == OsConstants.ENOSPC
            }) throw NoSpace()
            throw e
        }
    }
}
