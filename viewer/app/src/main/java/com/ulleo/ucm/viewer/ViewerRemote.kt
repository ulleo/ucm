package com.ulleo.ucm.viewer

import kotlinx.serialization.Serializable
import java.io.File
import java.io.IOException

@Serializable
data class ViewerLibrary(
    val workspaceId: String,
    val targetId: String,
    val epoch: String,
    val readOnly: Boolean,
)

interface ViewerRemote {
    val computerId: String
    val library: ViewerLibrary
    val cacheDir: File

    suspend fun post(path: String, body: String = "{}"): String
    suspend fun fetch(path: String, body: String): ViewerBytes
}

class ViewerFailure(val code: String, override val message: String) : IOException(message)

data class ViewerBytes(
    val bytes: ByteArray,
    val version: String = "",
    val imageId: String = "",
    val operation: String = "",
    val contentType: String = "",
    val unchanged: Boolean = false,
)
