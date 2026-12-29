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
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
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
private val fieldShape @Composable get() = if (LocalTV.current) OutlinedTextFieldDefaults.shape else RoundedCornerShape(10.dp)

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
    CompositionLocalProvider(LocalTV provides tv, LocalContentColor provides colors.onBackground) {
        if (!tv) {
            PhoneConnection(model, step, heading, subtitle) {
                ConnectionForm(model, step, permitted, requestAccess)
            }
            return@CompositionLocalProvider
        }
        val background = Brush.linearGradient(listOf(Color(0xFF132A32), colors.background, Color(0xFF0B1117)))
        BoxWithConstraints(Modifier.fillMaxSize().background(background), contentAlignment = Alignment.Center) {
            val wide = maxWidth >= 670.dp
            val description: @Composable () -> Unit = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(46.dp))
                    Text("ucm Viewer", fontWeight = FontWeight.Bold, fontSize = 22.sp)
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
                ConnectionForm(model, step, permitted, requestAccess)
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
private fun ConnectionForm(model: ViewerModel, step: Panel, permitted: Boolean, requestAccess: () -> Unit) {
    when {
        !permitted -> PermissionPanel(model, requestAccess)
        step == Panel.Computers -> Computers(model)
        step == Panel.Confirm -> {
            Hint(model.computerAddress)
            // Give Android a break opportunity between groups, even when a hyphen joins two digits.
            val code = if (LocalTV.current) model.code else model.code.replace("-", "-\u200B")
            Text(code, fontFamily = FontFamily.Monospace, fontSize = if (LocalTV.current) 21.sp else 16.sp,
                fontWeight = FontWeight.Bold, color = colors.primary,
                modifier = Modifier.fillMaxWidth().background(colors.surfaceVariant, RoundedCornerShape(14.dp))
                    .padding(if (LocalTV.current) 14.dp else 10.dp))
            Action("校验码一致", primary = true, enabled = !model.busy, onClick = model::confirm)
            Action("不一致，返回", onClick = model::back)
        }
        step == Panel.Password -> Password(model)
        step == Panel.Settings -> TelevisionSettings(model)
    }
}

@Composable
private fun PhoneConnection(
    model: ViewerModel, step: Panel, title: String, subtitle: String, form: @Composable () -> Unit,
) {
    val scroll = key(step) { rememberScrollState() }
    BoxWithConstraints(Modifier.fillMaxSize().background(colors.background).safeDrawingPadding(), contentAlignment = Alignment.TopCenter) {
        Column(Modifier.widthIn(max = 480.dp).fillMaxWidth().verticalScroll(scroll).heightIn(min = maxHeight).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp, Alignment.CenterVertically)) {
            FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween,
                itemVerticalAlignment = Alignment.CenterVertically) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(32.dp))
                    Text("ucm Viewer", style = MaterialTheme.typography.titleMedium)
                }
                if (step == Panel.Computers) PhoneModePicker(model, compact = true)
            }
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(title, Modifier.semantics { heading() }, style = MaterialTheme.typography.headlineSmall)
                Hint(subtitle)
            }
            Surface(shape = RoundedCornerShape(16.dp)) {
                Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (model.busy) LinearProgressIndicator(Modifier.fillMaxWidth())
                    PhoneMessage(model.message)
                    form()
                }
            }
        }
    }
}

@Composable
private fun PhoneMessage(message: String) {
    if (message.isEmpty()) return
    val notice = remember { BringIntoViewRequester() }
    Row(Modifier.fillMaxWidth().bringIntoViewRequester(notice).semantics { liveRegion = LiveRegionMode.Polite }
        .background(colors.primaryContainer, RoundedCornerShape(10.dp)).padding(12.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Icon(Icons.Filled.Info, null, Modifier.size(18.dp), tint = colors.onPrimaryContainer)
        Text(message, style = MaterialTheme.typography.bodySmall, color = colors.onPrimaryContainer)
    }
    LaunchedEffect(message) {
        withFrameNanos { }
        notice.bringIntoView()
    }
}

@Composable
private fun Hint(text: String, highlight: Boolean = false) {
    val color = if (highlight) colors.primary else colors.onSurfaceVariant
    if (LocalTV.current) Text(text, color = color, fontSize = 16.sp, lineHeight = 22.sp)
    else Text(text, color = color, style = MaterialTheme.typography.bodySmall)
}

@Composable
private fun Section(title: String) {
    if (LocalTV.current) Text(title, fontWeight = FontWeight.SemiBold, fontSize = 18.sp, modifier = Modifier.padding(top = 10.dp))
    else Text(title, Modifier.semantics { heading() }, style = MaterialTheme.typography.titleMedium)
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
    val shape = RoundedCornerShape(if (LocalTV.current) 14.dp else 12.dp)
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
            colors = ButtonDefaults.buttonColors(containerColor = if (primary) background else Color.Transparent,
                contentColor = if (primary) foreground else colors.primary)) {
            Text(title)
        }
    }
}

@Composable
private fun ModeRow(model: ViewerModel, step: Panel) {
    val focus = remember { FocusRequester() }
    Hint("界面模式 · 当前为电视")
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Mode.entries.forEach { mode ->
            val selected = mode == model.mode
            val modifier = Modifier.weight(1f).then(if (selected) Modifier.focusRequester(focus) else Modifier)
            Action(mode.label, modifier, primary = selected) { model.select(mode) }
        }
    }
    LaunchedEffect(step) { focus.requestFocus() }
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
        ComputerChoice(saved.session.computerName, saved.address, !model.busy, model::retry)
    }
    Section("附近的电脑")
    if (services.value.isEmpty()) {
        if (LocalTV.current) Hint("正在查找… 未找到时可填写电脑显示的地址。")
        else Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(Icons.Filled.Search, null, Modifier.size(18.dp), tint = colors.onSurfaceVariant)
            Hint("正在查找… 也可以手动填写地址。")
        }
    }
    services.value.forEach { entry ->
        ComputerChoice(entry.name, entry.address, !model.busy) { model.choose(entry.address) }
    }
    if (!LocalTV.current) HorizontalDivider(Modifier.padding(vertical = 6.dp), color = colors.outlineVariant)
    Section("手填地址")
    var host by remember { mutableStateOf("") }
    var port by remember { mutableStateOf("") }
    fun connect() {
        val number = port.toIntOrNull() ?: 0
        if (number !in 1..65535 || host.isBlank() || host.trim().any { it !in "0123456789." }) {
            model.message = "请填写电脑显示的 IPv4 地址和端口"
        } else model.choose(Endpoint(host.trim(), number))
    }
    val fields: @Composable (Modifier, Modifier) -> Unit = { hostSize, portSize ->
        OutlinedTextField(value = host, onValueChange = { host = it.take(32) }, singleLine = true,
            modifier = hostSize, shape = fieldShape, label = { Text("IPv4 地址") },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal, imeAction = ImeAction.Next))
        OutlinedTextField(value = port, onValueChange = { port = it.take(5) }, singleLine = true,
            modifier = portSize, shape = fieldShape, label = { Text("端口") },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = { connect() }))
    }
    BoxWithConstraints {
        if (!LocalTV.current && maxWidth < 248.dp * LocalDensity.current.fontScale) {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                fields(Modifier.fillMaxWidth(), Modifier.fillMaxWidth())
            }
        } else Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            fields(Modifier.weight(1.7f), Modifier.weight(1f))
        }
    }
    Action("连接", primary = true, enabled = !model.busy, onClick = ::connect)
    if (model.remote != null) Action("返回设置", onClick = model::back)
    else if (saved != null) {
        if (LocalTV.current) Action("退出登录", enabled = !model.busy, onClick = model::logout)
        else key(saved) { PhoneLogout(Modifier.fillMaxWidth(), !model.busy, model::logout) }
    }
}

@Composable
private fun ComputerChoice(name: String, address: Endpoint, enabled: Boolean, onClick: () -> Unit) {
    if (LocalTV.current) return Action("$name  ·  $address", enabled = enabled, onClick = onClick)
    Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp)).background(colors.surfaceVariant)
        .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
        .heightIn(min = 48.dp).padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(name, style = MaterialTheme.typography.titleSmall)
            Hint(address.toString())
        }
        Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, Modifier.size(20.dp), tint = colors.primary)
    }
}

@Composable
private fun Password(model: ViewerModel) {
    var password by remember { mutableStateOf("") }
    fun submit() {
        if (password.isEmpty()) model.message = "请输入访问密码" else model.authenticate(password)
    }
    OutlinedTextField(value = password, onValueChange = { password = it.take(256) }, singleLine = true,
        label = { Text("访问密码") }, modifier = Modifier.fillMaxWidth(), shape = fieldShape,
        visualTransformation = PasswordVisualTransformation(),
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
    val shape = RoundedCornerShape(16.dp)
    Column(Modifier.fillMaxSize().background(colors.background).safeDrawingPadding(),
        horizontalAlignment = Alignment.CenterHorizontally) {
        Row(Modifier.fillMaxWidth().background(colors.surface).padding(6.dp, 4.dp),
            verticalAlignment = Alignment.CenterVertically) {
            IconButton(onClick = model::back) {
                Icon(Icons.AutoMirrored.Filled.ArrowBack, if (model.remote != null) "返回书架" else "返回")
            }
            Text("设置", Modifier.weight(1f).padding(start = 6.dp).semantics { heading() },
                style = MaterialTheme.typography.titleLarge, color = colors.onSurface)
            if (model.busy) {
                CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                TextButton(onClick = model::back) { Text("取消") }
            }
        }
        Column(Modifier.widthIn(max = 540.dp).fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            PhoneMessage(model.message)
            Text("电脑连接", color = colors.primary, style = MaterialTheme.typography.titleSmall)
            Surface(shape = shape) {
                Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 14.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    ComputerInfo(saved)
                    HorizontalDivider(Modifier.padding(top = 6.dp), color = colors.outlineVariant)
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        TextButton(model::retry, Modifier.weight(1f), enabled = !model.busy) { Text("重新连接") }
                        VerticalDivider(Modifier.height(18.dp), color = colors.outlineVariant)
                        TextButton(model::changeAddress, Modifier.weight(1f), enabled = !model.busy) { Text("更换地址") }
                    }
                }
            }
            Text("应用", Modifier.padding(top = 8.dp), color = colors.primary,
                style = MaterialTheme.typography.titleSmall)
            Surface(shape = shape) {
                Column {
                    PhoneModePicker(model)
                    HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = colors.outlineVariant)
                    PhoneVersion(model)
                    if (model.update != null) {
                        Column(Modifier.padding(horizontal = 16.dp).padding(bottom = 16.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)) { AvailableUpdate(model) }
                    }
                }
            }
            Hint("界面选择和阅读记录只保存在本机。")
            key(saved) { PhoneLogout(Modifier.align(Alignment.CenterHorizontally), !model.busy, model::logout) }
        }
    }
}

@Composable
private fun PhoneVersion(model: ViewerModel) {
    BoxWithConstraints(Modifier.fillMaxWidth().padding(12.dp)) {
        val stack = maxWidth < 260.dp * LocalDensity.current.fontScale
        val checkUpdate: @Composable (Modifier) -> Unit = { layout ->
            TextButton(model::checkUpdate, layout, enabled = !model.busy) { Text("检查更新") }
        }
        Column {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Image(painterResource(R.drawable.viewer_icon), null, Modifier.size(32.dp))
                Column(Modifier.weight(1f)) {
                    Text("ucm Viewer · ${versionChannel(BuildConfig.VERSION_NAME)}", style = MaterialTheme.typography.titleSmall)
                    Hint(BuildConfig.VERSION_NAME)
                }
                if (!stack) checkUpdate(Modifier)
            }
            if (stack) checkUpdate(Modifier.fillMaxWidth())
        }
    }
}

@Composable
internal fun PhoneLogout(modifier: Modifier, enabled: Boolean, onConfirm: () -> Unit) {
    var confirmLogout by remember { mutableStateOf(false) }
    TextButton(onClick = { confirmLogout = true }, enabled = enabled, modifier = modifier,
        colors = ButtonDefaults.textButtonColors(contentColor = colors.error)) { Text("退出登录") }
    if (confirmLogout) AlertDialog(
        onDismissRequest = { confirmLogout = false },
        containerColor = colors.surface, shape = RoundedCornerShape(20.dp),
        title = { Text("退出登录？") },
        text = { Text("退出会清除本机书目、详情和封面，保留阅读记录。") },
        dismissButton = { TextButton(onClick = { confirmLogout = false }) { Text("取消") } },
        confirmButton = {
            TextButton(enabled = enabled, onClick = {
                confirmLogout = false
                onConfirm()
            }) { Text("确认退出", color = colors.error) }
        },
    )
}

@Composable
private fun PhoneModePicker(model: ViewerModel, compact: Boolean = false) {
    var expanded by remember { mutableStateOf(false) }
    val focus = remember { FocusRequester() }
    val layout = if (compact) Modifier.clip(RoundedCornerShape(10.dp)) else Modifier.fillMaxWidth()
    Row(layout.focusRequester(focus).clickable(role = Role.Button, onClickLabel = "切换界面模式") {
        expanded = true
    }.heightIn(min = 48.dp).padding(horizontal = if (compact) 6.dp else 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically) {
        if (!compact) Text("界面模式", Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
        Hint(if (model.mode == Mode.Auto) "自动 · 手机" else model.mode.label)
        Box {
            Icon(Icons.Filled.ArrowDropDown, null, Modifier.size(20.dp), tint = colors.primary)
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
        if (LocalTV.current) Section("${info.channel}  ·  ${info.versionName}")
        else {
            HorizontalDivider(color = colors.outlineVariant)
            Text("可更新至${info.channel}", style = MaterialTheme.typography.titleSmall)
            Hint(info.versionName)
        }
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
