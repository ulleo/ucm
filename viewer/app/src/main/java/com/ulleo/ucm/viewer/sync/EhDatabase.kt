package com.ulleo.ucm.viewer.sync

import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteException
import java.io.File
import java.io.IOException

private val metadata = setOf("title", "titlejpn", "simplelanguage", "token", "category") + pageColumns
private val namespaces = listOf("artist", "cosplayer", "character", "group", "language", "parody", "female", "male", "misc", "mixed", "other")

private fun String.field() = lowercase().replace("_", "")

internal fun downloadRecordTime(record: Map<String, String>) =
    downloadTimeMillis(record["time"]) ?: downloadTimeMillis(record["downloadtime"])

// Only fixed table names and recognized columns enter the projection. A large
// exported file can contain unrelated history and cached blobs.
private fun SQLiteDatabase.rows(
    table: String, wanted: Collection<String>, folders: DownloadFolders? = null,
    action: (String, Map<String, String>) -> Unit,
) {
    val columns = rawQuery("SELECT * FROM $table LIMIT 0", null).use { cursor ->
        cursor.columnNames.filter { it.field() == "gid" || it.field() in wanted }
    }
    if (columns.none { it.field() == "gid" }) throw IOException("EhViewer 导出库缺少 GID 列")
    val projection = columns.joinToString { "[$it]" }
    val where = if (table == "downloads") "" else " WHERE GID IN (SELECT GID FROM downloads)"
    rawQuery("SELECT $projection FROM $table$where", null).use { cursor ->
        val keys = columns.map { it.field() }
        val key = keys.indexOf("gid")
        while (cursor.moveToNext()) {
            val gid = cursor.getString(key) ?: continue
            if (!gid.validGid()) continue
            val values = buildMap {
                for (index in keys.indices) {
                    if (index == key || cursor.isNull(index)) continue
                    val field = keys[index]
                    val value = cursor.getString(index)
                    if (field == "dirname") {
                        folders?.record(gid, value)
                        continue
                    }
                    // e.g. is_finished and isFinished can coexist in an export.
                    if ((field in progressColumns || field in pageColumns) && field in this && get(field) != value)
                        put(field, "")
                    else put(field, value)
                }
            }
            action(gid, values)
        }
    }
}

internal data class EhRecords(val books: List<EhBook>, val folders: Map<String, String>)

// The directory mapping and metadata may be in separate tables. Only
// DOWNLOADS supplies membership and completion status, never GALLERIES.
internal fun readEhDatabase(file: File, check: () -> Unit = {}, afterOpen: () -> Unit = {}): EhRecords {
    val flags = SQLiteDatabase.OPEN_READONLY or SQLiteDatabase.NO_LOCALIZED_COLLATORS
    try {
        SQLiteDatabase.openDatabase(file.path, null, flags) { /* discard the private copy in the caller */ }.use { db ->
            val tables = db.rawQuery("SELECT name FROM sqlite_master WHERE type='table'", null).use { cursor ->
                buildSet { while (cursor.moveToNext()) add(cursor.getString(0).lowercase()) }
            }
            afterOpen()
            if ("downloads" !in tables) throw IOException("请选择含 DOWNLOADS 的 EhViewer 导出库")
            db.rawQuery("PRAGMA quick_check(1)", null).use {
                if (!it.moveToFirst() || it.getString(0) != "ok") throw IOException("导出库不完整，请重新导出")
            }
            val rows = mutableListOf<Pair<String, Map<String, String>>>()
            val folders = DownloadFolders()
            db.rows("downloads", metadata + progressColumns + setOf("dirname", "time", "downloadtime"), folders) { gid, fields ->
                check()
                rows.add(gid to fields)
            }
            val gids = rows.mapTo(mutableSetOf()) { it.first }
            val galleries = mutableMapOf<String, Map<String, String>>()
            if ("galleries" in tables) db.rows("galleries", metadata) { gid, fields ->
                check()
                if (gid in gids) galleries[gid] = fields
            }
            if ("download_dirname" in tables) db.rows("download_dirname", setOf("dirname"), folders) { _, _ ->
                check()
            }
            val tags = mutableMapOf<String, MutableList<EhTag>>()
            if ("gallery_tags" in tables) db.rows("gallery_tags", namespaces) { gid, fields ->
                check()
                if (gid !in gids) return@rows
                // Match the desktop importer's tag order and comma splitting.
                for ((index, key) in namespaces.withIndex()) {
                    val text = fields[key] ?: continue
                    val namespace = if (index < 6) key else "tag"
                    val names = if (namespace == "tag") text.split(',') else listOf(text)
                    for (name in names) if (name.isNotBlank())
                        tags.getOrPut(gid) { mutableListOf() }.add(EhTag(namespace, name.trim()))
                }
            }
            val books = rows.map { (gid, record) ->
                val gallery = galleries[gid].orEmpty()
                val data = gallery + record
                val evidence = downloadEvidence(record, gallery)
                EhBook(gid = gid, title = data["title"].orEmpty(), titleJpn = data["titlejpn"].orEmpty(),
                    language = data["simplelanguage"].orEmpty(), token = data["token"].orEmpty(),
                    category = data["category"]?.toIntOrNull() ?: 0, tags = tags[gid].orEmpty(),
                    pages = evidence.pages, incomplete = folders.issue(gid).ifBlank { evidence.problem },
                    downloadTimeMillis = downloadRecordTime(record))
            }
            return EhRecords(books, folders.verified())
        }
    } catch (e: SQLiteException) {
        throw IOException("无法读取 EhViewer 导出库，请检查文件格式和完整性", e)
    }
}
