package com.ulleo.ucm.viewer.shelf

import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.protocol
import java.io.File
import java.io.IOException
import java.security.MessageDigest

internal fun key(id: String) = MessageDigest.getInstance("SHA-256").digest(id.encodeToByteArray()).toHexString()

internal fun ViewerRemote.shelfId() =
    key(protocol.encodeToString(listOf(computerId, library.workspaceId, library.targetId)))

// One active login owns all its libraries' allowance. Only the current complete
// catalog is protected. Record sizes once rather than walking the disk per cover.
internal class ShelfCache(remote: ViewerRemote, private val budget: Long) {
    private val root = remote.cacheDir
    private val folder = File(root, remote.shelfId())
    private val pinned = File(folder, "catalog")
    private var used = 0L
    private val entries by lazy {
        val files = root.walkTopDown().maxDepth(2).filter(File::isFile)
            .map { it to it.lastModified() }.sortedBy { it.second }
            .associateTo(linkedMapOf()) { (file, _) -> file to file.length() }
        used = files.values.sum()
        trim(files)
        files
    }

    private fun trim(files: MutableMap<File, Long>) {
        val iterator = files.entries.iterator()
        while (used > budget && iterator.hasNext()) {
            val (file, size) = iterator.next()
            if (file != pinned && (file.delete() || !file.exists())) {
                iterator.remove()
                used -= size
            }
        }
    }

    @Synchronized
    fun read(name: String): ByteArray? = try {
        val file = File(folder, name)
        entries.remove(file)?.let {
            entries[file] = it
            file.setLastModified(System.currentTimeMillis())
        }
        file.readBytes()
    } catch (_: IOException) {
        null
    }

    @Synchronized
    fun discard(name: String) {
        val file = File(folder, name)
        if (file.delete()) used -= entries.remove(file) ?: 0L
    }

    @Synchronized
    fun store(name: String, bytes: ByteArray) {
        try {
            val file = File(folder, name)
            if (bytes.size > budget && file != pinned) return
            val files = entries
            folder.mkdirs()
            val temp = File.createTempFile("new", ".tmp", folder)
            try {
                temp.writeBytes(bytes)
                if (temp.renameTo(file)) {
                    used += bytes.size - (files.remove(file) ?: 0L)
                    files[file] = bytes.size.toLong()
                    trim(files)
                }
            } finally {
                temp.delete()
            }
        } catch (_: IOException) {
            // A full or evicted cache must not interrupt online browsing.
        }
    }
}
