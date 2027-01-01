package com.ulleo.ucm.viewer

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.ArrowForward
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties

private const val project = "github.com/ulleo/ucm"
private val links = listOf(
    "项目主页" to "https://$project",
    "操作手册" to "https://$project/blob/main/docs/operations.md",
    "反馈问题" to "https://$project/issues",
    "开源许可 · GNU GPL v3" to "https://$project/blob/main/LICENSE",
)

@Composable
internal fun AboutEntry(compact: Boolean = false) {
    var visible by remember { mutableStateOf(false) }
    if (LocalTV.current || compact) {
        Action("关于") { visible = true }
    } else {
        Row(Modifier.fillMaxWidth().clickable(role = Role.Button) { visible = true }
            .heightIn(min = 48.dp).padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
            Text("关于", Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
            Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, Modifier.size(20.dp),
                tint = MaterialTheme.colorScheme.primary)
        }
    }
    if (visible) AboutPage { visible = false }
}

@Composable
private fun AboutPage(dismiss: () -> Unit) {
    val tv = LocalTV.current
    val browser = LocalUriHandler.current
    var unavailable by remember { mutableStateOf<String?>(null) }
    val open: (String) -> Unit = { url ->
        runCatching { browser.openUri(url) }.onFailure { unavailable = url }
    }
    // 独立窗口接管返回键，保留底层的表单、焦点与更新操作。
    Dialog(onDismissRequest = dismiss, properties = DialogProperties(
        usePlatformDefaultWidth = false, decorFitsSystemWindows = tv,
    )) {
        val colors = MaterialTheme.colorScheme
        if (!tv) PhoneDialogBars(darkBackground = LocalPhoneNight.current)
        Column(Modifier.fillMaxSize().background(colors.background).safeDrawingPadding(),
            horizontalAlignment = Alignment.CenterHorizontally) {
            if (!tv) {
                Row(Modifier.fillMaxWidth().background(colors.surface).padding(6.dp, 4.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    IconButton(onClick = dismiss) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回") }
                    Text("关于", Modifier.padding(start = 6.dp).semantics { heading() },
                        style = MaterialTheme.typography.titleLarge)
                }
            }
            BoxWithConstraints(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                if (tv && maxWidth >= 670.dp) {
                    Row(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).heightIn(min = maxHeight)
                        .padding(56.dp, 32.dp), verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(54.dp)) {
                        Identity(Modifier.weight(0.92f))
                        Resources(Modifier.weight(1.08f), open, dismiss)
                    }
                } else {
                    Column(Modifier.widthIn(max = 540.dp).fillMaxSize().verticalScroll(rememberScrollState())
                        .padding(16.dp, 24.dp), verticalArrangement = Arrangement.spacedBy(24.dp)) {
                        Identity(Modifier.fillMaxWidth())
                        Resources(Modifier.fillMaxWidth(), open, dismiss)
                    }
                }
            }
        }
        unavailable?.let { url ->
            val close = { unavailable = null }
            AlertDialog(onDismissRequest = close, containerColor = colors.surface,
                title = { Text("无法打开链接") },
                text = {
                    Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text("请在其他浏览器中打开以下地址。")
                        Text(url, color = colors.primary)
                    }
                },
                confirmButton = {
                    val focus = remember { FocusRequester() }
                    Action("关闭", Modifier.focusRequester(focus), onClick = close)
                    if (tv) LaunchedEffect(Unit) { focus.requestFocus() }
                })
        }
    }
}

@Composable
private fun Identity(modifier: Modifier) {
    val tv = LocalTV.current
    val colors = MaterialTheme.colorScheme
    val type = MaterialTheme.typography
    Column(modifier, horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (tv) Text("关于", Modifier.semantics { heading() }, style = type.titleMedium, color = colors.primary)
        Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(84.dp))
        Text("ucm Viewer", style = type.headlineSmall)
        Text("${versionChannel(BuildConfig.VERSION_NAME)} · ${BuildConfig.VERSION_NAME}",
            color = colors.primary, textAlign = TextAlign.Center, style = type.bodyMedium)
        Text("构建号 ${BuildConfig.VERSION_CODE}  ·  开发者 ulleo", color = colors.onSurfaceVariant,
            textAlign = TextAlign.Center, style = if (tv) type.bodyMedium else type.bodySmall)
        Text("连接电脑上的 UCM，浏览书架、阅读漫画。", Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
            textAlign = TextAlign.Center, style = type.bodyLarge)
    }
}

@Composable
private fun Resources(modifier: Modifier, open: (String) -> Unit, dismiss: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    Column(modifier, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(project, style = MaterialTheme.typography.titleSmall, color = colors.primary)
        if (LocalTV.current) {
            val focus = remember { FocusRequester() }
            links.forEachIndexed { index, (label, url) ->
                Action(label, if (index == 0) Modifier.focusRequester(focus) else Modifier) { open(url) }
            }
            Action("返回", onClick = dismiss)
            LaunchedEffect(Unit) { focus.requestFocus() }
        } else {
            Surface(shape = RoundedCornerShape(16.dp)) {
                Column {
                    links.forEachIndexed { index, (label, url) ->
                        if (index > 0) HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = colors.outlineVariant)
                        Row(Modifier.fillMaxWidth().clickable(role = Role.Button, onClickLabel = "打开链接") { open(url) }
                            .heightIn(min = 52.dp).padding(16.dp, 8.dp), verticalAlignment = Alignment.CenterVertically) {
                            Text(label, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
                            Icon(Icons.AutoMirrored.Filled.ArrowForward, null, Modifier.size(18.dp).rotate(-45f),
                                tint = colors.primary)
                        }
                    }
                }
            }
        }
    }
}
