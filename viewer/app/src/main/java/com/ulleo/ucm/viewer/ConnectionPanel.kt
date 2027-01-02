package com.ulleo.ucm.viewer

import android.content.Intent
import android.net.Uri
import android.provider.Settings
import androidx.activity.compose.BackHandler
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
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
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
import androidx.compose.ui.text.style.TextIndent
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.ulleo.ucm.viewer.shelf.scrollableText
import com.ulleo.ucm.viewer.sync.PhoneSyncEntry
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import androidx.tv.material3.Button as TVButton
import androidx.tv.material3.ButtonDefaults as TVDefaults

private const val pasteHint = "可在地址栏粘贴 IP:端口 或 HTTPS 链接。"
private const val logoutHint = "退出会清除本机缓存的书目、详情、封面和漫画正文，保留阅读记录。"
private const val deleteHint = "只删除这部手机保存的电脑地址、身份、登录凭据和缓存，保留阅读记录、收藏和应用偏好。不会通知电脑。如需撤销设备授权，请在电脑的 UCM 中移除此设备。"
internal val LocalTV = staticCompositionLocalOf { false }
private val colors @Composable get() = MaterialTheme.colorScheme
private val fieldShape @Composable get() = if (LocalTV.current) OutlinedTextFieldDefaults.shape else RoundedCornerShape(10.dp)

@Composable
internal fun ConnectionPanel(model: ViewerModel, tv: Boolean, permitted: Boolean, requestAccess: () -> Unit) {
    val step = if (permitted) model.panel else Panel.Computers
    if (step == Panel.Settings && !tv) {
        model.login?.let { PhoneSettings(model, it) }
        return
    }
    val heading = when (step) {
        Panel.Computers -> "连接电脑"
        Panel.Confirm -> "核对电脑身份"
        Panel.Password -> "登录书库"
        Panel.Settings -> "设置"
        Panel.Books -> return
    }
    val subtitle = when (step) {
        Panel.Computers -> "在电脑上打开 UCM，进入「设置 → 远程阅读」允许当前网络。"
        Panel.Confirm -> if (model.forwardedPrimary != null)
            "请与电脑「远程阅读」中的校验码逐组核对。完全一致后才能输入密码。"
            else "请与电脑「远程阅读」中显示的校验码逐组核对。"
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
                // Keep About reachable without moving focus through the address editor.
                if (step == Panel.Computers) Box(Modifier.width(144.dp)) { AboutEntry() }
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
    if (step == Panel.Computers && !LocalTV.current) PhoneSyncEntry()
    when {
        !permitted -> PermissionPanel(model, requestAccess)
        step == Panel.Computers -> Computers(model)
        step == Panel.Confirm -> {
            val primary = model.forwardedPrimary
            if (primary == null) Hint(model.computerAddress) else {
                Hint("外网地址  ·  ${model.computerAddress}")
                Hint("内网地址  ·  $primary")
            }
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
    if (step == Panel.Computers && !LocalTV.current) AboutEntry(compact = true)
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
internal fun Action(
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
    if (!LocalTV.current) {
        val stored by produceState(false, model.checkedLogin, model.savedComputer) {
            // 没有局域网权限时仅检查本地文件是否存在，不恢复会话。
            value = if (model.checkedLogin) model.savedComputer != null
                else withContext(Dispatchers.IO) { model.device.hasSavedComputer() }
        }
        if (stored) PhoneLogout(Modifier.fillMaxWidth(), !model.busy, delete = true, onConfirm = model::deleteConnection)
    }
}

@Composable
private fun Computers(model: ViewerModel) {
    val context = LocalContext.current
    val services = remember { discover(context) }.collectAsStateWithLifecycle(emptyList())
    val saved = model.savedComputer
    AddressForm(saved, services.value, model.busy, choose = model::choose, pairForwarded = model::pairForwarded,
        choosePrimary = model::choosePrimary, pairPrimary = model::pairPrimary,
        chooseBackup = model::chooseBackup, removeBackup = model::removeBackup, state = model.addressForm,
        deleteConnection = model::deleteConnection) { model.message = it }
    if (model.remote != null) Action("返回设置", onClick = model::back)
    else if (saved != null) {
        val forget = saved is RememberedComputer
        if (LocalTV.current) Action(if (forget) "忘记电脑" else "退出登录", enabled = !model.busy, onClick = model::logout)
        else if (!forget) key(saved) { PhoneLogout(Modifier.fillMaxWidth(), !model.busy, onConfirm = model::logout) }
    }
}

// 证书不符时，连接页会从书架上的弹窗切换成独立页面。保留本次填写的地址供重配。
internal class AddressFormState {
    val manual = AddressInput()
    var forwarded by mutableStateOf(false)
    var external = manual
    var primary = AddressInput()

    fun openForwarded(saved: SavedComputer?) {
        external = if (saved == null) manual else AddressInput(
            manual.endpoint()?.takeIf { it.validIpv4() } ?: saved.backupAddress,
        )
        primary = AddressInput(saved?.primaryAddress)
        forwarded = true
    }
}

@Composable
internal fun AddressForm(
    saved: SavedComputer?, nearby: List<Nearby>, busy: Boolean,
    choose: (Endpoint) -> Unit, pairForwarded: (Endpoint, Endpoint) -> Unit,
    choosePrimary: () -> Unit, pairPrimary: () -> Unit, chooseBackup: (Endpoint) -> Unit,
    removeBackup: () -> Unit, deleteConnection: () -> Unit,
    state: AddressFormState = remember { AddressFormState() }, message: (String) -> Unit,
) {
    val address = state.manual
    fun openForwarded() {
        message("")
        state.openForwarded(saved)
    }
    if (saved != null && !LocalTV.current) key(saved) {
        PhoneConnectionHeading(!busy, deleteConnection) { Section(saved.computerName) }
    }
    if (saved != null && !state.forwarded) {
        if (LocalTV.current) Section(saved.computerName)
        if (saved is RememberedComputer) Hint("登录已失效。请选择地址，输入电脑当前的访问密码重新登录。")
        val backup = saved.backupAddress
        val primary = !saved.useBackup
        ComputerChoice(if (backup != null && primary) "原地址 · 上次连接" else "原地址",
            saved.primaryAddress, !busy, choosePrimary)
        if (backup != null) {
            ComputerChoice(if (primary) "备用地址" else "备用地址 · 上次连接", backup, !busy) { chooseBackup(backup) }
            if (saved is Login) {
                Hint(if (primary) "只重连上次成功的地址。点选另一地址可手动切换。"
                    else "只重连上次成功的地址。切回原地址后可移除备用地址。")
                if (primary) Action("移除备用地址", enabled = !busy, onClick = removeBackup)
            }
        }
        Hint("电脑身份变更后，可用原地址重新核对校验码并登录。")
        Action("重新配对", enabled = !busy, onClick = pairPrimary)
        Action("通过内网穿透重新配对", enabled = !busy, onClick = ::openForwarded)
    }
    if (state.forwarded) {
        val entry = state.external
        val primary = state.primary
        fun submit() {
            val external = entry.endpoint() ?: return message("请填写外网 IPv4 地址和端口")
            val lan = primary.endpoint() ?: return message("请填写内网 IPv4 地址和端口")
            pairForwarded(external, lan)
        }
        fun cancel() {
            message("")
            state.forwarded = false
        }
        BackHandler(enabled = !busy, onBack = ::cancel)
        Section("内网穿透配对")
        Hint("外网填穿透服务的公网入口，内网填电脑 UCM 显示的局域网地址和当前端口。${pasteHint}只连接外网入口，加密流量可能经第三方转发。")
        AddressFields(entry, "外网", next = true)
        AddressFields(primary, "内网", onDone = ::submit)
        Action("核对电脑身份", primary = true, enabled = !busy, onClick = ::submit)
        Action("返回普通连接", enabled = !busy, onClick = ::cancel)
        return
    }
    val others = nearby.filterNot { it.address == saved?.primaryAddress || it.address == saved?.backupAddress }
    if (others.isNotEmpty() || nearby.isEmpty()) Section("附近的电脑")
    if (nearby.isEmpty()) {
        if (LocalTV.current) Hint("正在查找… 未找到时可填写电脑显示的地址。")
        else Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(Icons.Filled.Search, null, Modifier.size(18.dp), tint = colors.onSurfaceVariant)
            Hint("正在查找… 也可以手动填写地址。")
        }
    }
    others.forEach { entry ->
        ComputerChoice(entry.name, entry.address, !busy) { choose(entry.address) }
    }
    if (!LocalTV.current) HorizontalDivider(Modifier.padding(vertical = 6.dp), color = colors.outlineVariant)
    Section("手填地址")
    if (saved != null) Hint(pasteHint)
    fun connect(backup: Boolean = false) {
        val endpoint = address.endpoint()
        if (endpoint == null) message(if (backup) "请填写备用 IPv4 地址和端口" else "请填写电脑显示的 IPv4 地址和端口")
        else if (backup) chooseBackup(endpoint) else choose(endpoint)
    }
    AddressFields(address, allowPaste = saved != null, onDone = if (saved == null) ({ connect() }) else null)
    Action("连接", primary = true, enabled = !busy) { connect() }
    if (saved == null) {
        Action("通过内网穿透配对", enabled = !busy, onClick = ::openForwarded)
    } else {
        Hint("备用地址仅用于已配对的电脑。加密流量可能经过第三方。" +
            if (saved.backupAddress != null) "连接成功后会替换之前的备用地址。" else "")
        val label = if (saved.backupAddress == null) "连接备用地址" else "更新备用地址并连接"
        Action(label, enabled = !busy) { connect(backup = true) }
        Hint("内网地址或端口也变了？选择上方「通过内网穿透重新配对」，可沿用这里填写的外网地址和端口。")
    }
}

internal class AddressInput(endpoint: Endpoint? = null) {
    var host by mutableStateOf(endpoint?.host.orEmpty())
    var port by mutableStateOf(endpoint?.port?.toString().orEmpty())

    fun endpoint(): Endpoint? {
        val number = port.toIntOrNull() ?: return null
        if (number !in 1..65535 || host.isBlank() || host.trim().any { it !in "0123456789." }) return null
        return Endpoint(host.trim(), number)
    }
}

@Composable
private fun AddressFields(
    input: AddressInput, prefix: String = "", next: Boolean = false,
    allowPaste: Boolean = true, onDone: (() -> Unit)? = null,
) {
    val fields: @Composable (Modifier, Modifier) -> Unit = { hostSize, portSize ->
        OutlinedTextField(value = input.host, onValueChange = { text ->
            val pasted = if (allowPaste) pastedEndpoint(text) else null
            input.host = pasted?.host ?: text.take(32)
            if (pasted != null) input.port = pasted.port.toString()
        }, singleLine = true,
            modifier = hostSize, shape = fieldShape, label = { Text(if (prefix.isEmpty()) "IPv4 地址" else "$prefix IPv4 地址") },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal, imeAction = ImeAction.Next))
        OutlinedTextField(value = input.port, onValueChange = { input.port = it.take(5) }, singleLine = true,
            modifier = portSize, shape = fieldShape, label = { Text("${prefix}端口") },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = if (next) ImeAction.Next else ImeAction.Done),
            keyboardActions = if (onDone == null) KeyboardActions.Default else KeyboardActions(onDone = { onDone() }))
    }
    BoxWithConstraints {
        val minWidth = if (prefix.isEmpty()) 248.dp else 304.dp
        if (!LocalTV.current && maxWidth < minWidth * LocalDensity.current.fontScale) {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                fields(Modifier.fillMaxWidth(), Modifier.fillMaxWidth())
            }
        } else Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            fields(Modifier.weight(1.7f), Modifier.weight(1f))
        }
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
private fun SettingsHeading(title: String, modifier: Modifier = Modifier) {
    if (LocalTV.current) {
        Row(modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Text(title, Modifier.semantics { heading() }, color = colors.primary,
                fontWeight = FontWeight.SemiBold, fontSize = 18.sp)
            HorizontalDivider(Modifier.weight(1f))
        }
    } else {
        Text(title, modifier.semantics { heading() }, color = colors.primary, style = MaterialTheme.typography.titleSmall)
    }
}

@Composable
private fun ComputerInfo(saved: Login) {
    val session = saved.session
    if (LocalTV.current) SettingsHeading("电脑连接  ·  ${session.computerName}", Modifier.padding(top = 8.dp))
    else Section(session.computerName)
    val label = when {
        saved.backupAddress == null -> ""
        saved.useBackup -> "备用地址  ·  "
        else -> "原地址  ·  "
    }
    Hint("$label${saved.address}  ·  UCM ${session.ucmVersion}")
    when {
        session.compatibility == "updateViewer" -> Hint("请更新 Viewer 后继续阅读", true)
        session.compatibility == "updateUCM" -> Hint("请在电脑上更新 UCM 后继续阅读", true)
        session.library.workspaceId.isBlank() -> Hint("请先在电脑上打开工作库", true)
        session.library.readOnly -> Hint("工作库为只读，暂时只能浏览资料", true)
        session.library.targetId.isBlank() -> Hint("目标书库未确认，暂时只能浏览资料", true)
    }
}

@Composable
internal fun PhoneSettings(model: ViewerModel, saved: Login) {
    val shape = RoundedCornerShape(16.dp)
    Column(Modifier.fillMaxSize().background(colors.background)
        .windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal + WindowInsetsSides.Bottom)),
        horizontalAlignment = Alignment.CenterHorizontally) {
        Row(Modifier.fillMaxWidth().background(colors.surface)
            .windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Top)).padding(6.dp, 4.dp),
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
            key(saved) {
                PhoneConnectionHeading(!model.busy, model::deleteConnection) {
                    SettingsHeading("电脑连接")
                }
            }
            Surface(shape = shape) {
                Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 14.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    ComputerInfo(saved)
                    HorizontalDivider(Modifier.padding(top = 6.dp), color = colors.outlineVariant)
                    PhoneSyncEntry(settings = true, enabled = !model.busy)
                    HorizontalDivider(color = colors.outlineVariant)
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        TextButton(model::retry, Modifier.weight(1f), enabled = !model.busy) { Text("重新连接") }
                        VerticalDivider(Modifier.height(18.dp), color = colors.outlineVariant)
                        TextButton(model::changeAddress, Modifier.weight(1f), enabled = !model.busy) { Text("更换地址") }
                    }
                }
            }
            SettingsHeading("应用", Modifier.padding(top = 8.dp))
            Surface(shape = shape) {
                Column {
                    PhoneModePicker(model)
                    HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = colors.outlineVariant)
                    CacheSizePicker(model)
                    HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = colors.outlineVariant)
                    PrefetchPicker(model)
                    HorizontalDivider(Modifier.padding(horizontal = 16.dp), color = colors.outlineVariant)
                    AboutEntry()
                }
            }
            Hint("界面选择和阅读记录只保存在本机。")
            VersionSettings(model)
            key(saved) { PhoneLogout(Modifier.align(Alignment.CenterHorizontally), !model.busy, onConfirm = model::logout) }
        }
    }
}

@Composable
private fun PhoneVersion(busy: Boolean, onCheck: () -> Unit) {
    BoxWithConstraints(Modifier.fillMaxWidth().padding(12.dp)) {
        val stack = maxWidth < 260.dp * LocalDensity.current.fontScale
        val checkUpdate: @Composable (Modifier) -> Unit = { layout ->
            TextButton(onCheck, layout, enabled = !busy) { Text("检查更新") }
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
private fun PhoneConnectionHeading(enabled: Boolean, onDelete: () -> Unit, title: @Composable () -> Unit) {
    FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween,
        itemVerticalAlignment = Alignment.CenterVertically) {
        title()
        PhoneLogout(Modifier, enabled, delete = true, onConfirm = onDelete)
    }
}

@Composable
internal fun PhoneLogout(modifier: Modifier, enabled: Boolean, delete: Boolean = false, onConfirm: () -> Unit) {
    var confirmLogout by remember { mutableStateOf(false) }
    val action = if (delete) "删除连接配置" else "退出登录"
    TextButton(onClick = { confirmLogout = true }, enabled = enabled, modifier = modifier,
        colors = ButtonDefaults.textButtonColors(contentColor = colors.error)) { Text(action) }
    if (confirmLogout) AlertDialog(
        onDismissRequest = { confirmLogout = false },
        containerColor = colors.surface, shape = RoundedCornerShape(20.dp),
        title = { Text("$action？") },
        text = { Text(if (delete) deleteHint else logoutHint) },
        dismissButton = { TextButton(onClick = { confirmLogout = false }) { Text("取消") } },
        confirmButton = {
            TextButton(enabled = enabled, onClick = {
                confirmLogout = false
                onConfirm()
            }) { Text(if (delete) "确认删除" else "确认退出", color = colors.error) }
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
internal fun CacheSizePicker(model: ViewerModel) {
    val tv = LocalTV.current
    CachePicker("缓存大小", "书目、详情、封面和漫画正文共用磁盘空间。超出上限时，先清理最久未用的图片。",
        model.cacheSize, CacheSize.entries, { it.label(tv) }, model::selectCacheSize)
}

@Composable
internal fun PrefetchPicker(model: ViewerModel) {
    CachePicker("预加载", "第一个数字是往大页码方向预加载的页数，第二个是往小页码方向的页数。回看时顺序不变。长图按区段计算，实际数量受内存和章节边界限制。",
        model.prefetchAhead, prefetchOptions, { ahead ->
            when (ahead) {
                0 -> "关闭"
                3 -> "3 + 1（默认）"
                else -> "$ahead + 1"
            }
        }, model::selectPrefetch)
}

@Composable
private fun <T> CachePicker(
    title: String, hint: String, current: T, options: List<T>, label: (T) -> String, select: (T) -> Unit,
) {
    val tv = LocalTV.current
    var expanded by remember { mutableStateOf(false) }
    val value = label(current)
    if (tv) {
        Action("$title  ·  $value") { expanded = true }
    } else {
        Row(Modifier.fillMaxWidth().clickable(role = Role.Button) { expanded = true }
            .heightIn(min = 48.dp).padding(horizontal = 16.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Text(title, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
            Hint(value)
            Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, Modifier.size(20.dp), tint = colors.primary)
        }
    }
    if (!expanded) return
    Dialog(onDismissRequest = { expanded = false }) {
        Surface(shape = RoundedCornerShape(16.dp)) {
            Column(Modifier.widthIn(max = 400.dp).verticalScroll(rememberScrollState()).padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(if (tv) 8.dp else 4.dp)) {
                Section(title)
                Hint(hint)
                val focus = remember { FocusRequester() }
                Column(Modifier.selectableGroup(), verticalArrangement = Arrangement.spacedBy(if (tv) 6.dp else 0.dp)) {
                    options.forEach { option ->
                        val selected = current == option
                        val choose = {
                            select(option)
                            expanded = false
                        }
                        if (tv) {
                            val modifier = if (selected) Modifier.focusRequester(focus) else Modifier
                            Action(label(option), modifier, primary = selected, onClick = choose)
                        } else {
                            Row(Modifier.fillMaxWidth().selectable(selected, role = Role.RadioButton, onClick = choose)
                                .heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                                RadioButton(selected, onClick = null)
                                Text(label(option))
                            }
                        }
                    }
                }
                if (tv) LaunchedEffect(Unit) { focus.requestFocus() }
            }
        }
    }
}

@Composable
private fun TelevisionSettings(model: ViewerModel) {
    val saved = model.login ?: return
    ComputerInfo(saved)
    if (model.remote != null) Action("返回书架", primary = true, onClick = model::back)
    Action("重新连接", enabled = !model.busy, onClick = model::retry)
    Action("更换地址", enabled = !model.busy, onClick = model::changeAddress)
    SettingsHeading("阅读", Modifier.padding(top = 8.dp))
    CacheSizePicker(model)
    PrefetchPicker(model)
    VersionSettings(model)
    HorizontalDivider(Modifier.padding(top = 8.dp))
    AboutEntry()
    HorizontalDivider(Modifier.padding(vertical = 10.dp))
    Hint(logoutHint)
    Action("退出登录", enabled = !model.busy, onClick = model::logout)
}

@Composable
internal fun VersionSettings(model: ViewerModel) {
    SettingsHeading("版本更新", Modifier.padding(top = 8.dp))
    if (LocalTV.current) {
        Hint("当前${versionChannel(BuildConfig.VERSION_NAME)}  ·  ${BuildConfig.VERSION_NAME}")
        Action("检查更新", enabled = !model.busy, onClick = model::checkUpdate)
        if (model.busy) Action("取消", onClick = model::back)
        model.update?.let { AvailableUpdate(model, it) }
    } else {
        PhoneUpdateCard(model.busy, model::checkUpdate) { action ->
            model.update?.let { info ->
                Column(Modifier.padding(horizontal = 16.dp).padding(bottom = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)) { AvailableUpdate(model, info, action) }
            }
        }
    }
}

@Composable
internal fun PhoneUpdateCard(busy: Boolean, check: () -> Unit, content: @Composable (Modifier) -> Unit) {
    val download = remember { BringIntoViewRequester() }
    var checking by remember { mutableStateOf(false) }
    Surface(shape = RoundedCornerShape(16.dp)) {
        Column {
            PhoneVersion(busy) {
                checking = true
                check()
            }
            content(Modifier.bringIntoViewRequester(download))
        }
    }
    // Refreshing can briefly remove the notes and clamp the scroll position.
    // Only a manual check should move the viewport to the resulting button.
    if (checking && !busy) LaunchedEffect(Unit) {
        withFrameNanos { }
        download.bringIntoView()
        checking = false
    }
}

@Composable
internal fun UpdateNotes(notes: String) {
    val tv = LocalTV.current
    val layout = if (tv) Modifier.fillMaxWidth().scrollableText(focusOnlyOnOverflow = true, inset = 8.dp) else Modifier
    val style = if (tv) MaterialTheme.typography.bodyLarge.copy(fontSize = 16.sp, lineHeight = 22.sp)
        else MaterialTheme.typography.bodySmall
    val indent = if ("• " in notes) TextIndent(restLine = .9.em) else TextIndent.None
    Text(notes, layout, color = colors.onSurfaceVariant, style = style.copy(textIndent = indent))
}

@Composable
internal fun AvailableUpdate(model: ViewerModel, info: Update, download: Modifier = Modifier) {
    if (LocalTV.current) Section("可更新至${info.channel}  ·  ${info.versionName}")
    else {
        HorizontalDivider(color = colors.outlineVariant)
        Text("可更新至${info.channel}", style = MaterialTheme.typography.titleSmall)
        Hint(info.versionName)
    }
    if (model.installer == null) {
        Action("下载更新", download, primary = true, enabled = !model.busy, onClick = model::download)
    } else {
        Install(model)
    }
    UpdateNotes(info.notes)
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
    val action = if (LocalTV.current) {
        val focus = remember { FocusRequester() }
        LaunchedEffect(apk) { focus.requestFocus() }
        Modifier.focusRequester(focus)
    } else {
        val button = remember { BringIntoViewRequester() }
        LaunchedEffect(apk) {
            withFrameNanos { }
            button.bringIntoView()
        }
        Modifier.bringIntoViewRequester(button)
    }
    Action("安装更新", action, primary = true) {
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
