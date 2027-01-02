package com.ulleo.ucm.viewer.sync

import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.*
import org.junit.Test
import java.io.IOException
import java.util.Base64
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

class SyncCoversTest {
    private val book = EhBook("1", kind = "new", folder = "private")
    private val waiting = SyncReport("batch", "waiting", coverGids = listOf("1"))
    private val view = SyncState(phase = SyncPhase.Waiting, books = listOf(book), selected = setOf("1"))

    @Test fun bindsOnlyTheNumericFirstImageAndRejectsReplacementWithoutAStatChange() {
        val entries = listOf("10.jpg", "2.png", "title.webp", "1.txt", ".0.gif").map {
            EhEntry(it, it, false, size = 3, modified = 1)
        }
        val original = byteArrayOf(1, 2, 3)
        val inventory = pageManifest(book, entries, { it }, null)
        assertTrue(inventory.coverDigest.isEmpty())
        val bound = book.withSizes(pageManifest(book, entries, { it }, { name ->
            (if (name == "2.png") original else byteArrayOf(4, 5, 6)).inputStream()
        }))
        assertEquals(bound.fingerprint, inventory.fingerprint)
        assertArrayEquals(original, original.inputStream().verifiedCover(bound.coverDigest) {})
        assertNull(byteArrayOf(1, 2, 4).inputStream().verifiedCover(bound.coverDigest) {})
        assertNull(original.inputStream().verifiedCover("") {})
    }

    @Test fun onlyAnswersForRequestedSelectedTransfersAndBoundsEachReply() = runBlocking {
        val batch = view.copy(
            books = (1..10).map { book.copy(gid = it.toString(), kind = when (it) {
                2 -> "restore"
                3 -> "register"
                else -> "new"
            }) },
            selected = setOf("1", "2", "3", "5", "6", "7", "8", "9"),
        )
        val requested = syncReply<SyncReport>(
            """{"batch":"batch","state":"waiting","coverGids":["1","2","3","4","5","6","7","8","9"]}""")
        val jpeg = ByteArray(32 * 1024) { it.toByte() }
        val opened = mutableListOf<String>()
        val final = waitForApproval(requested, batch, this, read = { row, _ ->
            opened += row.gid
            when (row.gid) {
                "5" -> null
                "6" -> throw IOException()
                "7" -> jpeg + 1.toByte()
                "8" -> throw SecurityException()
                else -> jpeg
            }
        }) { covers ->
            val body = Json.parseToJsonElement(actionBody("batch", false, false, emptyList(), covers)).jsonObject
            assertEquals(setOf("batch", "covers"), body.keys)
            val images = body.getValue("covers").jsonObject
            assertEquals(setOf("1", "2", "5", "6", "7", "8"), images.keys)
            for (gid in listOf("1", "2"))
                assertArrayEquals(jpeg, Base64.getDecoder().decode(images.getValue(gid).jsonPrimitive.content))
            for (gid in listOf("5", "6", "7", "8")) assertEquals("", images.getValue(gid).jsonPrimitive.content)
            requested.copy(state = "ready", coverGids = listOf("9"))
        }
        assertEquals("ready", final.state)
        assertEquals(listOf("1", "2", "5", "6", "7", "8"), opened)
        assertFalse(actionBody("batch", false, false, emptyList()).contains("covers"))
    }

    @Test fun returnsFinishedCoversWhileAVisibleBookIsStillLoading() = runBlocking {
        val batch = view.copy(books = listOf(book, book.copy(gid = "2")), selected = setOf("1", "2"))
        val release = CountDownLatch(1)
        val reads = mutableListOf<String>()
        var polls = 0
        try {
            withTimeout(5000) {
                waitForApproval(waiting.copy(coverGids = listOf("1", "2")), batch, this@runBlocking, read = { row, _ ->
                    reads += row.gid
                    if (row.gid == "2") release.await(6, TimeUnit.SECONDS)
                    row.gid.encodeToByteArray()
                }) { covers ->
                    if (++polls == 1) {
                        assertEquals(setOf("1"), covers.keys)
                        release.countDown()
                        waiting.copy(coverGids = listOf("2"))
                    } else {
                        assertEquals(setOf("2"), covers.keys)
                        waiting.copy(state = "ready")
                    }
                }
            }
            assertEquals(listOf("1", "2"), reads)
        } finally {
            release.countDown()
        }
    }

    @Test fun aBlockedReadCannotHoldUpApprovalOrTriggerAnotherPost() = runBlocking {
        val release = CountDownLatch(1)
        val started = CountDownLatch(1)
        try {
            val final = withTimeout(4000) {
                waitForApproval(waiting, view, this@runBlocking, read = { _, check ->
                    started.countDown()
                    release.await(8, TimeUnit.SECONDS)
                    check()
                    byteArrayOf(1)
                }) { covers ->
                    assertTrue(covers.isEmpty())
                    assertEquals(0L, started.count)
                    waiting.copy(state = "ready")
                }
            }
            assertEquals("ready", final.state)
        } finally {
            release.countDown()
        }
    }

    @Test fun changingPagesDiscardsTheLateReplyFromThePreviousPage() = runBlocking {
        val batch = view.copy(books = listOf(book, book.copy(gid = "2")), selected = setOf("1", "2"))
        val nextPage = CountDownLatch(1)
        var polls = 0
        withTimeout(5000) {
            waitForApproval(waiting, batch, this@runBlocking, read = { row, _ ->
                if (row.gid == "1") nextPage.await(5, TimeUnit.SECONDS)
                row.gid.encodeToByteArray()
            }) { covers ->
                if (++polls == 1) {
                    assertTrue(covers.isEmpty())
                    nextPage.countDown()
                    waiting.copy(coverGids = listOf("2"))
                } else {
                    assertEquals(setOf("2"), covers.keys)
                    waiting.copy(state = "stopped")
                }
            }
        }
        assertEquals(2, polls)
    }
}
