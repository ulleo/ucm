package com.ulleo.ucm.viewer.shelf

import androidx.compose.material3.Button
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import com.ulleo.ucm.viewer.ViewerRemote

@Composable
fun ShelfScreen(remote: ViewerRemote, tv: Boolean, onSettings: () -> Unit) {
    Button(onClick = onSettings) { Text("书库设置") }
}
