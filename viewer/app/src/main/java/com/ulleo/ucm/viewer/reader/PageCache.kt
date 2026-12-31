package com.ulleo.ucm.viewer.reader

import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.protocol
import com.ulleo.ucm.viewer.shelf.ShelfCache
import com.ulleo.ucm.viewer.shelf.key
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import java.io.DataInputStream
import java.io.DataOutputStream
import java.security.MessageDigest

// Store only the compressed payload. The reader must check the current
// session before using a disk hit, even when the version is unchanged.
internal class PageCache(private val cache: ShelfCache) {
    private val maxBytes = 64 shl 20

    private fun name(pos: Position, part: Int) = with(pos.book) {
        // The same CBZ may have been served as static PNG slices by an older desktop.
        val prefix = if (pos.size.apng) "page-apng-" else "page-"
        prefix + key(protocol.encodeToString(listOf(cache.libraryId, member.pathId, member.bookId,
            data.packageVersion, pos.page.toString(), part.toString())))
    }

    // Bind the header and bytes to this particular page, including its part.
    private fun digest(name: String, data: ViewerBytes): ByteArray {
        val hash = MessageDigest.getInstance("SHA-256")
        hash.update(protocol.encodeToString(listOf(name, data.imageId, data.contentType)).encodeToByteArray())
        return hash.digest(data.bytes)
    }

    suspend fun contains(pos: Position, part: Int) = withContext(Dispatchers.IO) {
        cache.contains(name(pos, part))
    }

    suspend fun read(pos: Position, part: Int): ViewerBytes? = withContext(Dispatchers.IO) {
        val name = name(pos, part)
        cache.read(name) { file ->
            ensureActive()
            DataInputStream(file.inputStream().buffered()).use { input ->
                val imageId = input.readUTF()
                val type = input.readUTF()
                val length = input.readInt()
                val expected = ByteArray(32).also(input::readFully)
                if (imageId.isBlank() || length !in 1..maxBytes || length > file.length()) return@use null
                val bytes = ByteArray(length).also(input::readFully)
                val data = ViewerBytes(bytes, pos.book.data.packageVersion, imageId, contentType = type)
                data.takeIf { input.read() == -1 && expected.contentEquals(digest(name, it)) }
            }
        }
    }

    suspend fun store(pos: Position, part: Int, data: ViewerBytes) = withContext(Dispatchers.IO) {
        if (data.version != pos.book.data.packageVersion || data.imageId.isBlank() ||
            data.bytes.size !in 1..maxBytes) return@withContext
        val name = name(pos, part)
        val checksum = digest(name, data)
        cache.store(name) { file ->
            ensureActive()
            DataOutputStream(file.outputStream().buffered()).use { out ->
                out.writeUTF(data.imageId)
                out.writeUTF(data.contentType)
                out.writeInt(data.bytes.size)
                out.write(checksum)
                out.write(data.bytes)
            }
            ensureActive()
        }
    }

    suspend fun discard(pos: Position, part: Int) = withContext(Dispatchers.IO) {
        cache.discard(name(pos, part))
    }
}
