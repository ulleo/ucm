package com.ulleo.ucm.viewer.sync

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.Uri
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import androidx.core.content.edit
import androidx.core.net.toUri
import okio.Buffer
import okio.source
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.Closeable
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.io.PushbackInputStream
import java.nio.ByteBuffer
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.StandardOpenOption
import java.security.MessageDigest
import java.util.UUID

private val databaseLock = Any()
private val names = arrayOf(Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME, Document.COLUMN_MIME_TYPE)
private val details = names + arrayOf(Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED)
private val sqliteHeader = "SQLite format 3\u0000".encodeToByteArray()

// SAF aliases can have different authorities, names and IDs. Inspect the
// actual stream before any bytes enter a ZIP, including disguised images.
internal fun InputStream.originalStream(): InputStream {
    val stream = PushbackInputStream(this, sqliteHeader.size)
    val header = ByteArray(sqliteHeader.size)
    var count = 0
    while (count < header.size) {
        val n = stream.read(header, count, header.size - count)
        if (n < 0) break
        count += n
    }
    if (count == header.size && header.contentEquals(sqliteHeader))
        throw IOException("漫画目录包含 SQLite 数据库，请分开存放后重新检查")
    stream.unread(header, 0, count)
    return stream
}

private fun List<EhEntry>.cover() = asSequence()
    .filter { !it.directory && !it.name.startsWith('.') && it.image }
    .minWithOrNull(compareBy({ it.name.substringBeforeLast('.').toIntOrNull() ?: Int.MAX_VALUE }, { it.name }))

internal fun pageManifest(
    book: EhBook, entries: List<EhEntry>,
    uri: (String) -> String, open: ((String) -> InputStream)?,
    onBytes: (Long) -> Unit = {}, check: () -> Unit = {},
): EhPages {
    val files = checkedFiles(entries, book.pages, check)
    val fingerprint = MessageDigest.getInstance("SHA-256")
    fun field(value: String) {
        fingerprint.update(value.encodeToByteArray())
        fingerprint.update(0)
    }
    field(book.folder)
    val pages = files.map { entry ->
        check()
        field(entry.id)
        field(entry.name)
        field(entry.size.toString())
        field(entry.modified.toString())
        EhFile(uri(entry.id), entry.name, entry.size)
    }
    val stamp = fingerprint.digest().toHexString()
    // Preview and pre-ZIP checks are directory-only. Open originals once
    // for the final selection, and compare the ZIP input against this hash.
    if (open == null) return EhPages(pages, stamp)
    if (book.fingerprint.isNotEmpty() && book.fingerprint != stamp) throw SourceChanged()
    val contents = MessageDigest.getInstance("SHA-256")
    val cover = files.cover()
    var coverDigest = ""
    var remaining = (8L shl 30) - files.sumOf { it.size.coerceAtLeast(0) }
    val buffer = ByteArray(128 * 1024)
    for ((index, entry) in files.withIndex()) {
        check()
        open(pages[index].uri).use { source ->
            val input = source.originalStream()
            val hash = MessageDigest.getInstance("SHA-256")
            var count = 0L
            while (true) {
                check()
                val n = input.read(buffer)
                if (n < 0) break
                count += n
                if (entry.size >= 0 && count > entry.size) throw SourceChanged()
                if (entry.size < 0 && count > remaining) throw IOException("单本原件超过 8 GiB")
                hash.update(buffer, 0, n)
                onBytes(n.toLong())
            }
            if (entry.size >= 0 && count != entry.size) throw SourceChanged()
            if (entry.size < 0) remaining -= count
            if (entry.image && count == 0L) throw IOException("手机上有空白图片文件")
            val digest = hash.digest()
            contents.update(digest)
            if (entry === cover) coverDigest = digest.toHexString()
        }
    }
    return EhPages(pages, stamp, contents.digest().toHexString(), coverDigest)
}

// Decode exactly the bytes bound to this book. A provider can change the
// contents without changing its ID, size or modification time.
internal fun InputStream.verifiedCover(expected: String, check: () -> Unit): ByteArray? {
    val input = source()
    val bytes = Buffer()
    while (true) {
        check()
        if (input.read(bytes, 8192) < 0) break
        if (bytes.size > 16L shl 20) return null
    }
    if (bytes.sha256().hex() != expected) return null
    return bytes.readByteArray()
}

private fun thumbnailBitmap(source: ImageDecoder.Source, software: Boolean = false) =
    ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
        if (software) decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        val width = info.size.width
        val height = info.size.height
        val scale = minOf(1.0, 168.0 / width, 232.0 / height)
        decoder.setTargetSize(maxOf(1, (width * scale).toInt()), maxOf(1, (height * scale).toInt()))
    }

internal fun coverJpeg(bytes: ByteArray): ByteArray? {
    val bitmap = thumbnailBitmap(ImageDecoder.createSource(ByteBuffer.wrap(bytes)), software = true)
    return try {
        val output = ByteArrayOutputStream()
        if (bitmap.compress(Bitmap.CompressFormat.JPEG, 75, output)) output.toByteArray() else null
    } finally {
        bitmap.recycle()
    }
}

private val sidecars = listOf("-journal", "-wal", "-shm")

internal fun discardDatabaseFiles(root: File, name: String, owners: Map<String, *>, identity: (File) -> String?) {
    if (!Regex("eh-[a-f0-9-]{36}\\.db").matches(name) || Files.isSymbolicLink(root.toPath()))
        throw IOException("无法确认手机导出库临时副本归属")
    val pending = (sidecars + "").mapNotNull { suffix ->
        val file = File(root, name + suffix)
        val actual = identity(file) ?: return@mapNotNull null
        if (actual != owners["owner$suffix"]) throw IOException("无法确认手机导出库临时文件归属，已保留待核对")
        file to actual
    }
    for ((file, expected) in pending) {
        val actual = identity(file) ?: continue
        if (actual != expected || !file.delete() && identity(file) != null)
            throw IOException("手机导出库临时副本待清理，请检查后重试")
    }
}

internal const val maxExportBytes = 8L shl 30

// SAF metadata may omit or misstate length. Always hash the chosen stream,
// even when a verified receipt means we no longer need a seekable copy.
internal fun snapshotBytes(input: InputStream, output: OutputStream?, check: () -> Unit): Pair<String, Long> {
    val digest = MessageDigest.getInstance("SHA-256")
    var bytes = 0L
    val buffer = ByteArray(128 * 1024)
    while (true) {
        check()
        val n = input.read(buffer)
        if (n == -1) break
        bytes += n
        if (bytes > maxExportBytes) throw IOException("单份导出库最多支持 8 GiB")
        digest.update(buffer, 0, n)
        output?.write(buffer, 0, n)
    }
    if (bytes == 0L) throw IOException("导出库为空，请重新导出")
    return digest.digest().toHexString() to bytes
}

// Only after the desktop has verified and switched to this exact DB. Its
// rows are immutable under the digest, but SAF directory bindings are not.
internal fun recheckExport(
    plan: SyncPlan, selected: List<EhBook>, open: () -> InputStream, folders: () -> List<EhEntry>,
    fullRead: () -> EhExport, check: () -> Unit,
) {
    check()
    val reusable = selected.all { book ->
        book.selectable && book.hasRecord && book.problem.isEmpty() &&
            book.folderName != null && book.folderName.isEmpty() == book.folder.isEmpty() &&
            (!book.transfer || (book.folder.isNotEmpty() && book.incomplete.isEmpty() &&
                book.fingerprint.isNotEmpty() && book.contentFingerprint.isNotEmpty()))
    }
    if (!reusable) return verifyExport(plan, selected, fullRead())
    val (digest, bytes) = open().use { snapshotBytes(it, null, check) }
    check()
    if (digest != plan.digest || bytes != plan.databaseBytes) throw SourceChanged()
    val records = selected.map { it.copy(folder = "", folderName = null) }
    val current = matchDownloads(records, folders())
    verifyExport(plan, selected, EhExport(digest, current, bytes))
}

internal class ExportSnapshot(
    val export: EhExport,
    val file: File,
    private val discard: () -> Unit,
) : Closeable {
    override fun close() = discard()
}

internal class EhFiles(context: Context) {
    private val resolver = context.contentResolver
    private val root = context.noBackupFilesDir
    private val prefs = context.getSharedPreferences("eh-import", Context.MODE_PRIVATE)
    @Volatile private var backupId: String? = null

    private fun identity(file: File) = temporaryIdentity(root, file)

    // SQLite needs seekable input. Never open a path from the provider as a
    // database; SQLite sidecars must stay in the app's private directory.
    fun discardDatabase(): Unit = synchronized(databaseLock) {
        val name = prefs.getString("temporary", null) ?: return@synchronized
        discardDatabaseFiles(root, name, prefs.all, ::identity)
        prefs.edit { clear() }
    }

    fun read(tree: Uri, db: Uri, expectedDigest: String? = null, check: () -> Unit = {}): EhExport =
        snapshot(tree, db, expectedDigest, check).use { it.export }

    private fun openExport(tree: Uri, db: Uri): InputStream {
        backupId = if (db.authority == tree.authority) DocumentsContract.getDocumentId(db) else null
        return resolver.openInputStream(db) ?: throw IOException("无法打开所选导出库")
    }

    fun recheck(plan: SyncPlan, selected: List<EhBook>, check: () -> Unit) {
        val tree = plan.tree.toUri()
        val db = plan.db.toUri()
        recheckExport(plan, selected, open = { openExport(tree, db) },
            folders = { children(tree, DocumentsContract.getTreeDocumentId(tree), false, check) },
            fullRead = { read(tree, db, plan.digest, check) }, check = check)
    }

    fun snapshot(tree: Uri, db: Uri, expectedDigest: String?, check: () -> Unit): ExportSnapshot {
        return synchronized(databaseLock) {
            discardDatabase()
            check()
            val copy = File(root, "eh-${UUID.randomUUID()}.db")
            if (Files.isSymbolicLink(root.toPath()) || !prefs.edit().clear().putString("temporary", copy.name).commit())
                throw IOException("无法保存临时文件记录，请检查手机可用空间")
            var retained = false
            try {
                Files.createFile(copy.toPath())
                val owner = identity(copy) ?: throw IOException("无法创建导出库临时副本")
                if (!prefs.edit().putString("owner", owner).commit()) throw IOException("无法记录临时副本归属")
                val (stamp, bytes) = openExport(tree, db).use { input ->
                    Files.newOutputStream(copy.toPath(), LinkOption.NOFOLLOW_LINKS, StandardOpenOption.WRITE).use { output ->
                        snapshotBytes(input, output, check)
                    }
                }
                check()
                if (identity(copy) != owner) throw IOException("导出库临时副本已变化")
                if (expectedDigest != null && expectedDigest != stamp) throw SourceChanged()
                // A read-only SQLite open can still create WAL sidecars.
                // Only record those appearing during the first SQLite read,
                // before any caller callbacks. Never adopt files at cleanup.
                val siblings = sidecars.associateWith { File(root, copy.name + it) }
                if (siblings.values.any { identity(it) != null }) throw PendingCleanup()
                val records = readEhDatabase(copy, check) {
                    if (identity(copy) != owner) throw PendingCleanup()
                    val created = siblings.mapNotNull { (suffix, file) ->
                        identity(file)?.let { "owner$suffix" to it }
                    }
                    if (created.isNotEmpty()) {
                        val edit = prefs.edit()
                        for ((key, value) in created) edit.putString(key, value)
                        if (!edit.commit()) throw IOException("无法保存导出库侧文件归属")
                    }
                }
                check()
                val folders = children(tree, DocumentsContract.getTreeDocumentId(tree), false, check)
                val books = matchDownloads(records.books, folders, records.folders)
                if (identity(copy) != owner || copy.length() != bytes) throw IOException("导出库临时副本已变化")
                retained = true
                ExportSnapshot(EhExport(stamp, books, bytes), copy, ::discardDatabase)
            } finally {
                if (!retained) discardDatabase()
            }
        }
    }

    private fun children(tree: Uri, parent: String, sizes: Boolean, check: () -> Unit = {}): List<EhEntry> {
        check()
        val uri = DocumentsContract.buildChildDocumentsUriUsingTree(tree, parent)
        val cursor = resolver.query(uri, if (sizes) details else names, null, null, null)
            ?: throw IOException("无法读取手机目录，请重新选择")
        return cursor.use {
            if (it.extras.getBoolean(DocumentsContract.EXTRA_LOADING)) throw IOException("手机目录尚未读完，请稍后重试")
            val idColumn = cursor.getColumnIndexOrThrow(Document.COLUMN_DOCUMENT_ID)
            val nameColumn = cursor.getColumnIndexOrThrow(Document.COLUMN_DISPLAY_NAME)
            val mimeColumn = cursor.getColumnIndexOrThrow(Document.COLUMN_MIME_TYPE)
            val sizeColumn = if (sizes) cursor.getColumnIndex(Document.COLUMN_SIZE) else -1
            val modifiedColumn = if (sizes) cursor.getColumnIndex(Document.COLUMN_LAST_MODIFIED) else -1
            fun optional(column: Int) = if (column < 0 || cursor.isNull(column)) -1L else cursor.getLong(column)
            buildList {
                while (it.moveToNext()) {
                    check()
                    val id = it.getString(idColumn)
                    val name = it.getString(nameColumn)
                    if (id.isNullOrEmpty() || name.isNullOrEmpty() || id == parent) throw IOException("手机目录信息异常")
                    add(EhEntry(id, name, it.getString(mimeColumn) == Document.MIME_TYPE_DIR,
                        optional(sizeColumn), optional(modifiedColumn)))
                }
            }
        }
    }

    fun files(tree: Uri, book: EhBook, check: () -> Unit = {}) = inspect(tree, book, null, check)

    fun bind(tree: Uri, book: EhBook, onBytes: (Long) -> Unit, check: () -> Unit): EhBook {
        require(book.transfer)
        return book.withSizes(inspect(tree, book, onBytes, check))
    }

    private fun inspect(tree: Uri, book: EhBook, onBytes: ((Long) -> Unit)?, check: () -> Unit): EhPages {
        if (book.folder.isEmpty()) throw IOException("手机上没有对应的下载目录")
        val entries = children(tree, book.folder, true, check)
        if (entries.any { it.id == backupId }) throw IOException("导出库在漫画目录内，请分开存放后重新检查")
        return pageManifest(book, entries,
            uri = { DocumentsContract.buildDocumentUriUsingTree(tree, it).toString() },
            open = if (onBytes == null) null else ({ resolver.openInputStream(it.toUri()) ?: throw IOException("手机原件无法读取") }),
            onBytes = onBytes ?: {}, check = check)
    }

    fun thumbnail(tree: Uri, book: EhBook): Bitmap? {
        if (book.folder.isEmpty() || book.problem.isNotEmpty()) return null
        return try {
            val cover = children(tree, book.folder, false).cover() ?: return null
            thumbnailBitmap(ImageDecoder.createSource(resolver, DocumentsContract.buildDocumentUriUsingTree(tree, cover.id)))
        } catch (_: Exception) {
            null
        }
    }

    fun previewCover(tree: Uri, book: EhBook, check: () -> Unit): ByteArray? {
        if (!book.transfer || book.folder.isEmpty() || book.coverDigest.isEmpty()) return null
        val entries = children(tree, book.folder, true, check)
        book.verifyPages(pageManifest(book, entries, { it }, null, check = check))
        val cover = entries.cover() ?: return null
        val uri = DocumentsContract.buildDocumentUriUsingTree(tree, cover.id)
        val bytes = resolver.openInputStream(uri)?.use { it.verifiedCover(book.coverDigest, check) } ?: return null
        check()
        return coverJpeg(bytes)
    }
}
