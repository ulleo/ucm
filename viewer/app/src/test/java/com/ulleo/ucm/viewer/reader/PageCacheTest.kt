package com.ulleo.ucm.viewer.reader

import com.ulleo.ucm.viewer.ViewerBytes
import com.ulleo.ucm.viewer.ViewerLibrary
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.shelf.Member
import com.ulleo.ucm.viewer.shelf.ShelfCache
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class PageCacheTest {
    @get:Rule val disk = TemporaryFolder()
    private val remote = object : ViewerRemote {
        override var computerId = "computer"
        override var library = ViewerLibrary("workspace", "target", "epoch", false)
        override val cacheDir get() = File(disk.root, "shelf/login")
        override suspend fun post(path: String, body: String): String = error(path)
        override suspend fun fetch(path: String, body: String): ViewerBytes = error(path)
    }
    private val member = Member("book", "path")
    private val image = ViewerBytes(ByteArray(100) { 42 }, "v1", "image-1", "operation", "image/png")
    private fun position(
        book: Member = member, session: String = "s1", version: String = "v1",
    ) = Book(book, Session(session, version, 1, listOf(book), 2, true, List(2) { PageSize(100, 500, 2) })).position(1)

    @Test fun apngNeverReusesTheOldStaticSliceAndKeepsTheFallbackMarker() = runBlocking {
        val cache = PageCache(ShelfCache(remote, 1000))
        val old = position()
        val current = position().also { it.book.sizes[0] = PageSize(100, 500, 1, apng = true) }
        cache.store(old, 0, image)
        assertNull(cache.read(current, 0))
        val fallback = image.copy(contentType = "image/jpeg; ucm-first-frame=1")
        cache.store(current, 0, fallback)
        assertEquals(fallback.contentType, cache.read(current, 0)?.contentType)
        assertEquals(image.contentType, cache.read(old, 0)?.contentType)
    }

    @Test fun payloadSurvivesReopenButNeverChangesLibraryRegistrationVersionPageOrPart() = runBlocking {
        fun open() = PageCache(ShelfCache(remote, 1000))
        val pos = position()
        open().store(pos, 0, image)
        remote.library = remote.library.copy(epoch = "new")
        val hit = checkNotNull(open().read(position(session = "s2"), 0))
        assertArrayEquals(image.bytes, hit.bytes)
        assertEquals(image.contentType, hit.contentType)
        assertEquals(image.imageId, hit.imageId)
        assertEquals(image.version, hit.version)
        assertTrue(hit.operation.isEmpty())
        assertNull(open().read(position(member.copy(bookId = "other")), 0))
        assertNull(open().read(position(member.copy(pathId = "other")), 0))
        assertNull(open().read(position(version = "v2"), 0))
        assertNull(open().read(pos.copy(page = 2), 0))
        assertNull(open().read(pos, 1))
        val original = remote.library
        for (library in listOf(original.copy(workspaceId = "2"), original.copy(targetId = "2"))) {
            remote.library = library
            assertNull(open().read(pos, 0))
        }
        remote.library = original
        remote.computerId = "other"
        assertNull(open().read(pos, 0))
    }

    @Test fun damagedTruncatedOrMisplacedDataIsAMiss() = runBlocking {
        val cache = PageCache(ShelfCache(remote, 1000))
        val page = position()
        cache.store(page, 0, image)
        val file = remote.cacheDir.walk().single { it.isFile }
        val original = file.readBytes()
        file.writeBytes(original.copyOf(5))
        assertNull(cache.read(page, 0))
        assertFalse(file.exists())
        cache.store(page, 0, image)
        file.writeBytes(original.clone().apply { this[lastIndex] = 1 })
        assertNull(cache.read(page, 0))
        assertFalse(file.exists())
        cache.store(page, 0, image)
        cache.store(page, 1, image)
        val other = remote.cacheDir.walk().single { it.isFile && it != file }
        file.writeBytes(other.readBytes())
        assertNull(cache.read(page, 0))
        assertFalse(file.exists())
        cache.discard(page, 1)
        assertNull(cache.read(page, 1))
    }

    @Test fun sharedAllowanceEvictsLeastRecentArtworkBeforeDetailsAndKeepsTheCurrentCatalog() = runBlocking {
        val shelf = ShelfCache(remote, 1000)
        val cache = PageCache(shelf)
        val pos = position()
        val metadata = ByteArray(100)
        shelf.store("catalog", metadata)
        shelf.store("detail-a", metadata)
        cache.store(pos, 0, image)
        shelf.store("cover-a", image.bytes)
        assertNotNull(cache.read(pos, 0))
        shelf.resize(390)
        assertNull(shelf.read("cover-a"))
        assertNotNull(cache.read(pos, 0))
        shelf.store("cover-b", image.bytes)
        assertNull(cache.read(pos, 0))
        assertNotNull(shelf.read("cover-b"))
        assertNotNull(shelf.read("detail-a"))
        shelf.resize(200)
        assertNull(shelf.read("cover-b"))
        assertNotNull(shelf.read("detail-a"))
        shelf.resize(50)
        assertNull(shelf.read("detail-a"))
        assertArrayEquals(metadata, shelf.read("catalog"))
    }

    @Test fun canceledWritesDoNotReplaceFilesAndLogoutRejectsLateWrites() = runBlocking {
        val shelf = ShelfCache(remote, 1000)
        val cache = PageCache(shelf)
        val page = position()
        cache.store(page, 0, image)
        val name = remote.cacheDir.walk().single { it.isFile }.name
        val result = runCatching {
            shelf.store(name) {
                it.writeBytes(byteArrayOf(1))
                throw CancellationException()
            }
        }
        assertTrue(result.exceptionOrNull() is CancellationException)
        assertNotNull(cache.read(page, 0))
        assertEquals(1, remote.cacheDir.walk().count { it.isFile })
        ShelfCache.forget(remote.cacheDir.parentFile!!)
        cache.store(page, 0, image)
        shelf.store("catalog", byteArrayOf(1))
        assertFalse(remote.cacheDir.exists())
        assertNull(cache.read(page, 0))
    }
}
