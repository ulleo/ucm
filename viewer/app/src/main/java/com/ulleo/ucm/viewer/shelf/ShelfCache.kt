package com.ulleo.ucm.viewer.shelf

import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.protocol
import java.io.File
import java.io.IOException
import java.security.MessageDigest

internal fun key(id: String) = MessageDigest.getInstance("SHA-256").digest(id.encodeToByteArray()).toHexString()

internal fun ViewerRemote.shelfId() =
    key(protocol.encodeToString(listOf(computerId, library.workspaceId, library.targetId)))

// The shelf and reader share one allowance across this login's libraries.
// Index both LRU lists once. An image must never evict a catalog or detail.
internal class ShelfCache(remote: ViewerRemote, private var budget: Long) {
    companion object {
        @Volatile private var generation = 0L

        // A write begun before logout must not recreate the old login's files.
        @Synchronized
        fun forget(directory: File) {
            generation++
            directory.deleteRecursively()
        }
    }

    private val login = generation
    private val root = remote.cacheDir
    val libraryId = remote.shelfId()
    private val folder = File(root, libraryId)
    private val pinned = File(folder, "catalog")
    private var used = 0L
    private val images = linkedMapOf<File, Long>()
    private val metadata = linkedMapOf<File, Long>()
    private var indexed = false

    private fun entries(file: File) =
        if (file.name.startsWith("page-") || file.name.startsWith("cover-") || file.name.startsWith("icon-")) images else metadata

    private fun record(file: File, size: Long) {
        val files = entries(file)
        used += size - (files.remove(file) ?: 0L)
        files[file] = size
    }

    private fun trim() {
        if (used <= budget) return
        for (files in listOf(images, metadata)) {
            val iterator = files.entries.iterator()
            while (used > budget && iterator.hasNext()) {
                val (file, size) = iterator.next()
                if (file != pinned && (file.delete() || !file.exists())) {
                    iterator.remove()
                    used -= size
                }
            }
        }
    }

    private fun index() {
        root.walkTopDown().maxDepth(2).filter(File::isFile)
            .map { it to it.lastModified() }.sortedBy { it.second }
            .forEach { (file, _) -> record(file, file.length()) }
        indexed = true
        trim()
    }

    fun resize(budget: Long) = synchronized(Companion) {
        if (login != generation || budget == this.budget) return@synchronized
        this.budget = budget
        if (indexed) trim() else index()
    }

    private fun <T> access(name: String, action: (File) -> T): T? = synchronized(Companion) {
        if (login != generation) return null
        try {
            if (!indexed) index()
            action(File(folder, name))
        } catch (_: IOException) {
            // A full or evicted cache must not interrupt online reading.
            null
        }
    }

    fun contains(name: String) = access(name) { it in entries(it) && it.isFile } == true

    fun read(name: String): ByteArray? = read(name) { it.readBytes() }

    fun <T : Any> read(name: String, readFile: (File) -> T?): T? = access(name) { file ->
        if (file !in entries(file)) return@access null
        val data = try { readFile(file) } catch (_: IOException) { null }
        if (data == null) remove(file) else {
            file.setLastModified(System.currentTimeMillis())
            record(file, file.length())
        }
        data
    }

    private fun remove(file: File) {
        if (file.delete() || !file.exists()) used -= entries(file).remove(file) ?: 0L
    }

    fun discard(name: String) {
        access(name, ::remove)
    }

    fun store(name: String, bytes: ByteArray) = store(name) { it.writeBytes(bytes) }

    fun store(name: String, writeFile: (File) -> Unit) {
        access(name) { file ->
            folder.mkdirs()
            val temp = File.createTempFile("new", ".tmp", folder)
            try {
                writeFile(temp)
                val size = temp.length()
                if ((size <= budget || file == pinned) && temp.renameTo(file)) {
                    record(file, size)
                    trim()
                }
            } finally {
                temp.delete()
            }
        }
    }
}
