package com.ulleo.ucm.viewer.sync

import android.content.ContentProvider
import android.content.ContentResolver
import android.content.ContentValues
import android.content.Context
import android.content.ContextWrapper
import android.content.pm.ProviderInfo
import android.database.MatrixCursor
import android.database.sqlite.SQLiteDatabase
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.system.Os
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import java.io.IOException
import java.nio.file.Files
import org.junit.Assert.*
import org.junit.Test

class EhDatabaseTest {
    private fun fixture(vararg statements: String, block: (File) -> Unit) {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        val directory = Files.createTempDirectory(context.cacheDir.toPath(), "eh-db-").toFile()
        try {
            val file = File(directory, "synthetic.db")
            SQLiteDatabase.openOrCreateDatabase(file, null).use { db ->
                for (statement in statements) db.execSQL(statement)
            }
            val original = file.readBytes()
            block(file)
            assertArrayEquals(original, file.readBytes())
        } finally {
            directory.deleteRecursively()
        }
    }

    @Test fun extractsMetadataAndTagOrderWithoutChangingTheExport() = fixture(
        "CREATE TABLE DOWNLOADS (GID, TITLE, TITLE_JPN, TOKEN, SIMPLE_LANGUAGE, CATEGORY, STATE, LEGACY, PAGES)",
        "INSERT INTO DOWNLOADS VALUES (45,'书名','別名','token','JA',2,3,0,2),(46,'第二本','','','',1,3,1,5)",
        "CREATE TABLE Gallery_Tags (GID, ARTIST, [GROUP], MALE, OTHER)",
        "INSERT INTO Gallery_Tags VALUES (45,'画师','社团','A,B','C'),(999,'无关数据','','','')",
        "CREATE TABLE DOWNLOAD_DIRNAME (GID, DIRNAME)",
        "INSERT INTO DOWNLOAD_DIRNAME VALUES(45,'45-书名')",
    ) { file ->
        val records = readEhDatabase(file)
        assertEquals(2, records.books.size)
        val book = records.books.single { it.gid == "45" }
        assertEquals("书名", book.title)
        assertEquals("別名", book.titleJpn)
        assertEquals("JA", book.language)
        assertEquals(2, book.pages)
        assertEquals("45-书名", records.folders[book.gid])
        assertEquals(listOf(EhTag("artist", "画师"), EhTag("group", "社团"),
            EhTag("tag", "A"), EhTag("tag", "B"), EhTag("tag", "C")), book.tags)
        assertEquals("", book.incomplete)
        assertTrue(records.books.single { it.gid == "46" }.incomplete.isNotEmpty())
    }

    @Test fun separateGalleriesDoNotImplicitlyMakeOtherBooksDownloads() = fixture(
        "CREATE TABLE Downloads (gid, state)",
        "INSERT INTO Downloads VALUES (5,3),(7,NULL)",
        "CREATE TABLE Galleries (gid, title, titleJpn, pageCount)",
        "INSERT INTO Galleries VALUES (5,'书名','別名',6),(6,'无关数据','',10)",
    ) { file ->
        val books = readEhDatabase(file).books.associateBy { it.gid }
        assertEquals(setOf("5", "7"), books.keys)
        assertEquals("別名", books.getValue("5").titleJpn)
        assertEquals(6, books.getValue("5").pages)
        assertTrue(books.getValue("7").incomplete.isNotEmpty())
    }

    @Test fun downloadDateComesOnlyFromTheDownloadRecord() = fixture(
        "CREATE TABLE DOWNLOADS (GID, TIME, POSTED)",
        "INSERT INTO DOWNLOADS VALUES(1,1704067200123,1800000000),(2,1704067200,NULL),(3,NULL,1800000000),(4,'bad',NULL)",
        "CREATE TABLE GALLERIES (GID, TIME)",
        "INSERT INTO GALLERIES VALUES(3,1800000000000)",
    ) { file ->
        val books = readEhDatabase(file).books.associateBy { it.gid }
        assertEquals(1_704_067_200_123L, books.getValue("1").downloadTimeMillis)
        assertEquals(1_704_067_200_000L, books.getValue("2").downloadTimeMillis)
        assertNull(books.getValue("3").downloadTimeMillis)
        assertNull(books.getValue("4").downloadTimeMillis)
    }

    @Test fun rejectsUnrelatedDatabase() = fixture("CREATE TABLE unrelated (gid)") { file ->
        assertThrows(IOException::class.java) { readEhDatabase(file) }
    }

    @Test fun contradictoryDownloadDirectoriesOnlyBlockSendingThePhoneOriginal() = fixture(
        "CREATE TABLE Downloads (gid, state, dirname, dir_name)",
        "INSERT INTO Downloads VALUES (1,3,'1-a',NULL),(2,3,NULL,NULL),(3,3,'3-a',''),(4,3,'4-a','4-b')",
        "CREATE TABLE Download_Dirname (gid, dirname)",
        "INSERT INTO Download_Dirname VALUES (1,'1-b'),(2,'2-a'),(2,'2-b'),(2,'2-b'),(3,'3-a'),(3,'3-a')",
    ) { file ->
        val result = readEhDatabase(file)
        assertEquals(mapOf("3" to "3-a"), result.folders)
        val folders = listOf("1-b", "2-b", "3-a", "4-b").map { EhEntry(it, it, true) }
        val books = matchDownloads(result.books, folders, result.folders).sortedBy { it.gid }
        for (kind in listOf("new", "restore", "register")) {
            val classified = compareBooks(books, books.map { SyncMatch(it.gid, kind) })
            assertEquals(kind, classified.single { it.gid == "3" }.kind)
            for (other in classified.filter { it.gid != "3" }) {
                if (kind == "register") assertEquals(kind, other.kind)
                else {
                    assertEquals("skip", other.kind)
                    assertTrue(other.reason.contains("不同的下载目录"))
                }
            }
        }
    }

    @Test fun pageEvidenceFromDownloadedCountAndContradictoryColumns() = fixture(
        "CREATE TABLE Downloads (gid, state, status, downloaded_pages, is_finished, isFinished)",
        "INSERT INTO Downloads VALUES (1,3,NULL,2,NULL,NULL),(2,3,'downloading',1,NULL,NULL),(3,3,NULL,1,0,1)",
    ) { file ->
        val books = readEhDatabase(file).books.associateBy { it.gid }
        assertEquals(2, books.getValue("1").pages)
        assertEquals("", books.getValue("1").incomplete)
        assertTrue(books.getValue("2").incomplete.isNotEmpty())
        assertTrue(books.getValue("3").incomplete.isNotEmpty())
    }

    @Test fun separateSafAuthoritiesCannotSendTheSelectedExportThroughAnAlias() = fixture(
        "CREATE TABLE Downloads (gid, state, downloaded_pages)",
        "INSERT INTO Downloads VALUES (1,3,1)",
    ) { db ->
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        val root = db.parentFile!!
        val image = File(root, "page").apply { writeBytes(byteArrayOf(1)) }
        val prefs = context.getSharedPreferences(root.name, Context.MODE_PRIVATE)
        val opened = mutableListOf<String>()
        val privateCopies = mutableListOf<Boolean>()
        val provider = object : ContentProvider() {
            override fun onCreate() = true
            override fun getType(uri: Uri) = "application/octet-stream"
            override fun insert(uri: Uri, values: ContentValues?): Uri = error("read only")
            override fun delete(uri: Uri, selection: String?, args: Array<out String>?) = error("read only")
            override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<out String>?) = error("read only")
            override fun query(uri: Uri, projection: Array<out String>?, selection: String?,
                args: Array<out String>?, sortOrder: String?): MatrixCursor {
                assertEquals("test.tree", uri.authority)
                return MatrixCursor(requireNotNull(projection)).apply {
                    if (DocumentsContract.getDocumentId(uri) == "root")
                        addRow(arrayOf<Any>("folder", "1-title", Document.MIME_TYPE_DIR))
                    else {
                        addRow(arrayOf<Any>("image", "001.jpg", "image/jpeg", 1L, 10L))
                        addRow(arrayOf<Any>("alias", "other.txt", "text/plain", db.length(), 10L))
                    }
                }
            }
            override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
                assertEquals("r", mode)
                opened += DocumentsContract.getDocumentId(uri)
                if (uri.authority == "test.db") privateCopies += prefs.contains("temporary")
                if (uri.authority == "test.tree" && DocumentsContract.getDocumentId(uri) == "image")
                    return ParcelFileDescriptor.open(image, ParcelFileDescriptor.MODE_READ_ONLY)
                assertTrue(uri.authority == "test.db" && DocumentsContract.getDocumentId(uri) == "export" ||
                    uri.authority == "test.tree" && DocumentsContract.getDocumentId(uri) == "alias")
                return ParcelFileDescriptor.open(db, ParcelFileDescriptor.MODE_READ_ONLY)
            }
        }
        provider.attachInfo(context, ProviderInfo().apply { authority = "test.tree;test.db" })
        val resolver = ContentResolver.wrap(provider)
        val isolated = object : ContextWrapper(context) {
            override fun getNoBackupFilesDir() = root
            override fun getSharedPreferences(name: String, mode: Int) = prefs
            override fun getContentResolver() = resolver
        }
        try {
            val files = EhFiles(isolated)
            val tree = DocumentsContract.buildTreeDocumentUri("test.tree", "root")
            val uri = DocumentsContract.buildDocumentUri("test.db", "export")
            val initial = files.read(tree, uri)
            val record = initial.books.single()
            val candidate = record.copy(kind = "new")
            val inventory = files.files(tree, candidate)
            assertTrue(inventory.contentFingerprint.isEmpty())
            assertEquals(listOf("export"), opened)
            val exception = assertThrows(IOException::class.java) {
                files.bind(tree, candidate.withSizes(inventory), onBytes = {}) {}
            }
            assertTrue(exception.message.orEmpty().contains("SQLite"))
            assertEquals(listOf("export", "image", "alias"), opened)

            val plan = SyncPlan("batch", "owner", "pc", "work", "dest", "scope", tree.toString(),
                uri.toString(), initial.digest, db.name, initial.bytes)
            val register = record.copy(kind = "register")
            EhFiles(isolated).recheck(plan, listOf(register)) {}
            EhFiles(isolated).recheck(plan, listOf(register.copy(folderName = null))) {}
            assertEquals(listOf(true, false, true), privateCopies)
            assertEquals(listOf("export", "image", "alias", "export", "export"), opened)
            assertFalse(prefs.contains("temporary"))
        } finally {
            context.deleteSharedPreferences(root.name)
        }
    }

    @Test fun cleanupRequiresTheOriginalPrivateCopyAndNeverFollowsLinks() {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        val root = Files.createTempDirectory(context.cacheDir.toPath(), "eh-copy-").toFile()
        val prefs = context.getSharedPreferences(root.name, Context.MODE_PRIVATE)
        val isolated = object : ContextWrapper(context) {
            override fun getNoBackupFilesDir() = root
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        try {
            val files = EhFiles(isolated)
            val original = File(root, "example.db").apply { writeText("synthetic") }
            val copy = File(root, "eh-00000000-0000-0000-0000-000000000001.db")
            copy.writeText("temporary")
            val stat = Os.lstat(copy.path)
            prefs.edit().putString("temporary", copy.name).putString("owner", "${stat.st_dev}:${stat.st_ino}").apply()
            val held = File(root, "held")
            assertTrue(copy.renameTo(held))
            copy.writeText("replacement")
            assertThrows(IOException::class.java) { files.discardDatabase() }
            assertEquals("replacement", copy.readText())
            Files.delete(copy.toPath())
            Files.createSymbolicLink(copy.toPath(), original.toPath())
            assertThrows(IOException::class.java) { files.discardDatabase() }
            assertEquals("synthetic", original.readText())
            Files.delete(copy.toPath())
            assertTrue(held.renameTo(copy))
            val wal = File(root, copy.name + "-wal").apply { writeText("foreign") }
            assertThrows(IOException::class.java) { files.discardDatabase() }
            assertEquals("foreign", wal.readText())
            assertEquals("temporary", copy.readText())
            Files.delete(wal.toPath())
            files.discardDatabase()
            files.discardDatabase()
            assertFalse(copy.exists())
            assertEquals("synthetic", original.readText())
        } finally {
            context.deleteSharedPreferences(root.name)
            root.deleteRecursively()
        }
    }
}
