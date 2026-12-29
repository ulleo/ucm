package com.ulleo.ucm.viewer

import android.content.Intent
import android.net.Uri
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.tv.material3.Button as TVButton
import androidx.tv.material3.ButtonDefaults as TVDefaults

private val LocalTV = staticCompositionLocalOf { false }
private val colors @Composable get() = MaterialTheme.colorScheme

@Composable
internal fun ConnectionPanel(model: ViewerModel, tv: Boolean, permitted: Boolean, requestAccess: () -> Unit) {
    val step = if (permitted) model.panel else Panel.Computers
    if (step == Panel.Settings && !tv) return PhoneSettings(model)
    val heading = when (step) {
        Panel.Computers -> "连接电脑"
        Panel.Confirm -> "核对电脑身份"
        Panel.Password -> "登录书库"
        Panel.Settings -> "设置"
        Panel.Books -> return
    }
    val subtitle = when (step) {
        Panel.Computers -> "在电脑上打开 UCM，进入「设置 → 远程阅读」允许当前网络。"
        Panel.Confirm -> "请与电脑「远程阅读」中显示的校验码逐组核对。"
        Panel.Password -> "已核对 ${model.computerAddress}。请输入在这台电脑上设置的访问密码。"
        else -> "界面选择和阅读记录只保存在本机。"
    }
    val background = if (tv) Brush.linearGradient(listOf(Color(0xFF132A32), colors.background, Color(0xFF0B1117)))
        else Brush.verticalGradient(listOf(Color(0xFFF2FBF8), colors.background), endY = 520f)
    CompositionLocalProvider(LocalTV provides tv, LocalContentColor provides colors.onBackground) {
        BoxWithConstraints(Modifier.fillMaxSize().background(background), contentAlignment = Alignment.Center) {
            val wide = tv && maxWidth >= 670.dp
            val description: @Composable () -> Unit = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(if (tv) 46.dp else 38.dp))
                    Text("ucm Viewer", fontWeight = FontWeight.Bold, fontSize = if (tv) 22.sp else 20.sp)
                }
                Spacer(Modifier.height(if (wide) 28.dp else 20.dp))
                Text(heading, fontWeight = FontWeight.Bold, fontSize = if (wide) 34.sp else 28.sp)
                Spacer(Modifier.height(8.dp))
                Hint(subtitle)
                Spacer(Modifier.height(18.dp))
            }
            val body: @Composable ColumnScope.() -> Unit = {
                if (!wide) Column { description() }
                if (step == Panel.Computers || step == Panel.Settings) ModeRow(model, step)
                if (model.busy) CircularProgressIndicator(
                    Modifier.align(Alignment.CenterHorizontally).size(24.dp), strokeWidth = 2.dp,
                )
                if (model.message.isNotEmpty()) Hint(model.message, highlight = true)
                when {
                    !permitted -> PermissionPanel(model, requestAccess)
                    step == Panel.Computers -> Computers(model)
                    step == Panel.Confirm -> {
                        Hint(model.computerAddress)
                        Text(model.code, fontFamily = FontFamily.Monospace, fontSize = if (tv) 21.sp else 18.sp,
                            fontWeight = FontWeight.Bold, color = colors.primary,
                            modifier = Modifier.fillMaxWidth().background(colors.surfaceVariant, RoundedCornerShape(14.dp)).padding(14.dp))
                        Action("校验码一致", primary = true, enabled = !model.busy, onClick = model::confirm)
                        Action("不一致，返回", onClick = model::back)
                    }
                    step == Panel.Password -> Password(model)
                    step == Panel.Settings -> TelevisionSettings(model)
                }
            }
            val scroll = key(step) { rememberScrollState() }
            if (wide) {
                Row(Modifier.fillMaxSize().padding(horizontal = 56.dp), verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(54.dp)) {
                    Column(Modifier.weight(0.92f).verticalScroll(rememberScrollState()).padding(vertical = 32.dp)) {
                        description()
                    }
                    Column(Modifier.weight(1.08f).verticalScroll(scroll).padding(vertical = 36.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp), content = body)
                }
            } else {
                Column(Modifier.widthIn(max = 480.dp).fillMaxSize().verticalScroll(scroll)
                    .padding(horizontal = 22.dp, vertical = 28.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp), content = body)
            }
        }
    }
}

@Composable
private fun Hint(text: String, highlight: Boolean = false) {
    val color = if (highlight) colors.primary else colors.onSurfaceVariant
    Text(text, color = color, fontSize = if (LocalTV.current) 16.sp else 14.sp, lineHeight = 22.sp)
}

@Composable
private fun Section(title: String) {
    Text(title, fontWeight = FontWeight.SemiBold, fontSize = 18.sp, modifier = Modifier.padding(top = 10.dp))
}

@Composable
private fun Action(
    title: String,
    modifier: Modifier = Modifier,
    primary: Boolean = false,
    enabled: Boolean = true,
    onClick: () -> Unit,
) {
    val background = if (primary) colors.primary else colors.surfaceVariant
    val foreground = if (primary) colors.onPrimary else colors.onSurface
    val layout = modifier.fillMaxWidth().heightIn(min = 48.dp)
    val shape = RoundedCornerShape(14.dp)
    if (LocalTV.current) {
        TVButton(onClick = onClick, enabled = enabled, modifier = layout,
            shape = TVDefaults.shape(shape = shape), scale = TVDefaults.scale(focusedScale = 1f),
            colors = TVDefaults.colors(containerColor = background, contentColor = foreground,
                focusedContainerColor = Color.White, focusedContentColor = Color(0xFF0D151B))) {
            Text(title, fontSize = 16.sp, color = androidx.tv.material3.LocalContentColor.current)
        }
    } else {
        var focused by remember { mutableStateOf(false) }
        Button(onClick = onClick, enabled = enabled, shape = shape, contentPadding = PaddingValues(10.dp),
            modifier = layout.onFocusChanged { focused = it.isFocused }
                .then(if (focused) Modifier.border(3.dp, colors.onSurface, shape) else Modifier),
            colors = ButtonDefaults.buttonColors(containerColor = background, contentColor = foreground)) {
            Text(title, fontSize = 15.sp)
        }
    }
}

@Composable
private fun ModeRow(model: ViewerModel, step: Panel) {
    val focus = remember { FocusRequester() }
    val tv = LocalTV.current
    Hint("界面模式 · 当前为" + if (tv) "电视" else "手机")
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Mode.entries.forEach { mode ->
            val selected = mode == model.mode
            val modifier = Modifier.weight(1f).then(if (selected) Modifier.focusRequester(focus) else Modifier)
            Action(mode.label, modifier, primary = selected) { model.select(mode) }
        }
    }
    LaunchedEffect(tv, step) { focus.requestFocus() }
}

@Composable
private fun PermissionPanel(model: ViewerModel, requestAccess: () -> Unit) {
    val context = LocalContext.current
    Section("允许访问局域网")
    Hint("发现电脑和手填地址都需要此权限。拒绝后，可在系统设置中允许「附近的设备」。")
    Action("允许访问", primary = true, onClick = requestAccess)
    Action("打开系统设置") {
        runCatching {
            context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}")))
        }.onFailure { model.message = "请从系统设置中找到 ucm Viewer 并允许访问附近的设备" }
    }
}

@Composable
private fun Computers(model: ViewerModel) {
    val context = LocalContext.current
    val services = remember { discover(context) }.collectAsStateWithLifecycle(emptyList())
    val saved = model.login
    if (saved != null) {
        Section("上次登录")
        Action("${saved.session.computerName}  ·  ${saved.address}", enabled = !model.busy, onClick = model::retry)
    }
    Section("附近的电脑")
    if (services.value.isEmpty()) Hint("正在查找… 未找到时可填写电脑显示的地址。")
    services.value.forEach { entry ->
        Action("${entry.name}  ·  ${entry.address}", enabled = !model.busy) { model.choose(entry.address) }
    }
    Section("手填地址")
    var host by remember { mutableStateOf("") }
    var port by remember { mutableStateOf("") }
    fun connect() {
        val number = port.toIntOrNull() ?: 0
        if (number !in 1..65535 || host.isBlank() || host.trim().any { it !in "0123456789." }) {
            model.message = "请填写电脑显示的 IPv4 地址和端口"
        } else model.choose(Endpoint(host.trim(), number))
    }
    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        OutlinedTextField(value = host, onValueChange = { host = it.take(32) }, singleLine = true,
            modifier = Modifier.weight(1.7f), label = { Text("IPv4 地址") },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal, imeAction = ImeAction.Next))
        OutlinedTextField(value = port, onValueChange = { port = it.take(5) }, singleLine = true,
            modifier = Modifier.weight(1f), label = { Text("端口") },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = { connect() }))
    }
    Action("连接", primary = true, enabled = !model.busy, onClick = ::connect)
    if (model.remote != null) Action("返回设置", onClick = model::back)
    else if (saved != null) Action("退出登录", enabled = !model.busy, onClick = model::logout)
}

@Composable
private fun Password(model: ViewerModel) {
    var password by remember { mutableStateOf("") }
    fun submit() {
        if (password.isEmpty()) model.message = "请输入访问密码" else model.authenticate(password)
    }
    OutlinedTextField(value = password, onValueChange = { password = it.take(256) }, singleLine = true,
        label = { Text("访问密码") }, modifier = Modifier.fillMaxWidth(), visualTransformation = PasswordVisualTransformation(),
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Done),
        keyboardActions = KeyboardActions(onDone = { submit() }))
    Action("登录", primary = true, enabled = !model.busy, onClick = ::submit)
    Action("返回", onClick = model::back)
}

@Composable
private fun ComputerInfo(saved: Login) {
    val session = saved.session
    Section(session.computerName)
    Hint("${saved.address}  ·  UCM ${session.ucmVersion}")
    when {
        session.compatibility == "updateViewer" -> Hint("请更新 Viewer 后继续阅读", true)
        session.compatibility == "updateUCM" -> Hint("请在电脑上更新 UCM 后继续阅读", true)
        session.library.workspaceId.isBlank() -> Hint("请先在电脑上打开工作库", true)
        session.library.readOnly -> Hint("工作库为只读，暂时只能浏览资料", true)
        session.library.targetId.isBlank() -> Hint("目标书库未确认，暂时只能浏览资料", true)
    }
}

@Composable
private fun PhoneSettings(model: ViewerModel) {
    val saved = model.login ?: return
    var confirmLogout by remember(saved) { mutableStateOf(false) }
    val shape = RoundedCornerShape(16.dp)
    Column(Modifier.fillMaxSize().background(Color(0xFFF3F7F6)).safeDrawingPadding(),
        horizontalAlignment = Alignment.CenterHorizontally) {
        Row(Modifier.fillMaxWidth().background(colors.surface).padding(6.dp, 4.dp),
            verticalAlignment = Alignment.CenterVertically) {
            IconButton(onClick = model::back) {
                Icon(Icons.AutoMirrored.Filled.ArrowBack, if (model.remote != null) "返回书架" else "返回")
            }
            Text("设置", Modifier.weight(1f).padding(start = 6.dp), fontSize = 21.sp, fontWeight = FontWeight.Bold)
            if (model.busy) {
                CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                TextButton(onClick = model::back) { Text("取消") }
            }
        }
        Column(Modifier.widthIn(max = 540.dp).fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (model.message.isNotEmpty()) Hint(model.message, highlight = true)
            Text("电脑连接", color = colors.primary, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            Surface(shape = shape) {
                Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    ComputerInfo(saved)
                    HorizontalDivider(color = colors.surfaceVariant)
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        TextButton(model::retry, Modifier.weight(1f), enabled = !model.busy) { Text("重新连接") }
                        VerticalDivider(Modifier.height(18.dp), color = colors.surfaceVariant)
                        TextButton(model::changeAddress, Modifier.weight(1f), enabled = !model.busy) { Text("更换地址") }
                    }
                }
            }
            Text("应用", Modifier.padding(top = 8.dp), color = colors.primary,
                fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            Surface(shape = shape) {
                Column {
                    PhoneModePicker(model)
                    HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = colors.surfaceVariant)
                    Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(40.dp))
                        Column(Modifier.weight(1f)) {
                            Text("ucm Viewer · ${versionChannel(BuildConfig.VERSION_NAME)}",
                                fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
                            Text(BuildConfig.VERSION_NAME, color = colors.onSurfaceVariant,
                                fontSize = 13.sp, lineHeight = 18.sp)
                        }
                        TextButton(model::checkUpdate, enabled = !model.busy) { Text("检查更新") }
                    }
                    if (model.update != null) {
                        Column(Modifier.padding(horizontal = 16.dp).padding(bottom = 16.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)) { AvailableUpdate(model) }
                    }
                }
            }
            Hint("界面选择和阅读记录只保存在本机。")
            TextButton(onClick = { confirmLogout = true }, enabled = !model.busy,
                modifier = Modifier.align(Alignment.CenterHorizontally).padding(top = 16.dp),
                colors = ButtonDefaults.textButtonColors(contentColor = colors.error)) { Text("退出登录") }
        }
    }
    if (confirmLogout) AlertDialog(
        onDismissRequest = { confirmLogout = false },
        containerColor = colors.surface,
        title = { Text("退出登录？") },
        text = { Text("退出会清除本机书目、详情和封面，保留阅读记录。") },
        dismissButton = { TextButton(onClick = { confirmLogout = false }) { Text("取消") } },
        confirmButton = {
            TextButton(enabled = !model.busy, onClick = {
                confirmLogout = false
                model.logout()
            }) { Text("确认退出", color = colors.error) }
        },
    )
}

@Composable
private fun PhoneModePicker(model: ViewerModel) {
    var expanded by remember { mutableStateOf(false) }
    val focus = remember { FocusRequester() }
    Row(Modifier.fillMaxWidth().focusRequester(focus).clickable { expanded = true }.padding(16.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Text("界面模式", Modifier.weight(1f), fontWeight = FontWeight.Medium)
        Hint(if (model.mode == Mode.Auto) "自动 · 当前为手机" else model.mode.label)
        Box {
            Icon(Icons.Filled.ArrowDropDown, null, tint = colors.primary)
            DropdownMenu(expanded, onDismissRequest = { expanded = false },
                containerColor = colors.surface, shape = RoundedCornerShape(12.dp)) {
                Mode.entries.forEach { mode ->
                    DropdownMenuItem(text = { Text(mode.label) }, onClick = {
                        expanded = false
                        model.select(mode)
                    }, trailingIcon = {
                        if (mode == model.mode) Icon(Icons.Filled.Check, "已选中", tint = colors.primary)
                    })
                }
            }
        }
    }
    LaunchedEffect(Unit) { focus.requestFocus() }
}

@Composable
private fun TelevisionSettings(model: ViewerModel) {
    val saved = model.login ?: return
    ComputerInfo(saved)
    if (model.remote != null) Action("返回书架", primary = true, onClick = model::back)
    Action("重新连接", enabled = !model.busy, onClick = model::retry)
    Action("更换地址", enabled = !model.busy, onClick = model::changeAddress)
    Section("ucm Viewer")
    Hint("${versionChannel(BuildConfig.VERSION_NAME)}  ·  ${BuildConfig.VERSION_NAME}")
    Action("检查更新", enabled = !model.busy, onClick = model::checkUpdate)
    AvailableUpdate(model)
    if (model.busy) Action("取消", onClick = model::back)
    HorizontalDivider(Modifier.padding(vertical = 10.dp))
    Hint("退出会清除本机书目、详情和封面，保留阅读记录。")
    Action("退出登录", enabled = !model.busy, onClick = model::logout)
}

@Composable
private fun AvailableUpdate(model: ViewerModel) {
    model.update?.let { info ->
        Section("${info.channel}  ·  ${info.versionName}")
        Hint(info.notes)
        if (model.installer == null) {
            Action("下载更新", primary = true, enabled = !model.busy, onClick = model::download)
        } else {
            Install(model)
        }
    }
}

@Composable
private fun Install(model: ViewerModel) {
    val apk = model.installer ?: return
    val context = LocalContext.current
    val install = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        model.clearInstaller()
    }
    Hint(if (LocalTV.current) "校验已通过。请在系统提示中确认安装。如电视禁止安装，请在电脑导出 APK 后手动覆盖。"
        else "校验已通过。请在系统提示中确认安装。")
    Action("安装更新", primary = true) {
        runCatching {
            if (context.packageManager.canRequestPackageInstalls()) {
                install.launch(model.device.install(apk))
            } else {
                context.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}")))
                model.message = "请允许本应用安装更新，返回后再次选择「安装更新」"
            }
        }.onFailure { model.message = "系统不允许安装。请从电脑导出 APK 手动覆盖。" }
    }
    Action("取消下载的更新", onClick = model::clearInstaller)
}
