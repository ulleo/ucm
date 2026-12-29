package com.ulleo.ucm.viewer.reader

import android.graphics.Bitmap
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.*
import java.io.ByteArrayOutputStream
import java.io.File
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class WindowTest {
    private val chapters = listOf("spring", "summer", "fall").map { Member(it, "id-$it", readable = true) }
    private val entry = ReadingStart("seasons", chapters.first())
    private val reader = Reader(Desktop(), entry)
    private val window = ReadingWindow(reader) {
        Viewport(100, 400, if (it.book.data.strip) Layout.Strip else Layout.Whole)
    }

    @Test fun continuousStripsMeetWithoutAGapAndOfferTheNormalChapterAtTheEnd() = runBlocking {
        val first = window.load(reader.start())
        val across = window.scroll(first, 900, tv = false)
        assertEquals(listOf(0, 100), across.tiles.map { maxOf(0, it.slice.top) })
        assertEquals(listOf("spring", "summer"), across.tiles.map { it.slice.pos.book.member.bookId })
        val next = window.scroll(across, 320, tv = false)
        assertEquals(chapters[1], next.pos.book.member)
        assertEquals(.22f, next.progress.offset, .001f)
        assertFalse(next.progress.finished)
        val bottom = window.scroll(next, 430, tv = false)
        assertTrue(bottom.progress.finished)
        assertEquals(chapters[2], bottom.boundary?.book?.member)
        val regular = window.scroll(bottom, 320, tv = true)
        assertFalse(regular.strip)
        assertEquals(chapters[2], regular.pos.book.member)
    }

    @Test fun stripCanResumeReverseAndRejectAnOffsetFromADifferentImage() = runBlocking {
        val page = reader.start()
        val same = entry.copy(imageId = "spring", offset = .4f)
        assertEquals(400, window.load(page, resume = same).offset)
        assertEquals(0, window.load(page, resume = same.copy(imageId = "old")).offset)
        val bottom = window.load(page, offset = 600)
        val next = window.scroll(bottom, 320, tv = false)
        assertEquals(920, next.offset)
        assertTrue(next.progress.finished)
        assertEquals(600, window.scroll(next, -320, tv = true).offset)
    }

    private inner class Desktop : ViewerRemote {
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "current", false)
        override val cacheDir: File get() = error("正文不可写入磁盘")
        override suspend fun post(path: String, body: String): String {
            if (path != "open") return body
            val id = JSONObject(body).getString("bookId")
            val strip = id != "fall"
            val size = if (strip) PageSize(100, 1000, 2) else PageSize(100, 100, 1)
            return Json.encodeToString(Session(id, "v", 1, chapters, 1, strip, listOf(size)))
        }

        override suspend fun fetch(path: String, body: String): ViewerBytes {
            val request = JSONObject(body)
            val id = request.getString("session")
            val bitmap = Bitmap.createBitmap(100, if (id == "fall") 100 else 500, Bitmap.Config.ARGB_8888)
            val buffer = ByteArrayOutputStream()
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, buffer)
            return ViewerBytes(buffer.toByteArray(), "v", id, request.getString("operation"), "image/png")
        }
    }
}
