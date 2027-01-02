package com.ulleo.ucm.viewer

import android.app.Application
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.compose.foundation.background
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.ui.platform.ComposeView
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.node.RootForTest
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getAllSemanticsNodes
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.sync.EhBook
import com.ulleo.ucm.viewer.sync.EhSync
import com.ulleo.ucm.viewer.sync.LocalSyncEntry
import com.ulleo.ucm.viewer.sync.PhoneSyncEntry
import com.ulleo.ucm.viewer.sync.RetryRound
import com.ulleo.ucm.viewer.sync.SyncEntry
import com.ulleo.ucm.viewer.sync.SyncPhase
import com.ulleo.ucm.viewer.sync.SyncResult
import com.ulleo.ucm.viewer.sync.SyncState
import kotlinx.coroutines.flow.MutableStateFlow
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import org.junit.Assert.*
import org.junit.Test

class ConnectionPanelTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val ui = test.uiAutomation

    private fun onPhone(content: @Composable () -> Unit, verify: () -> Unit) {
        val intent = Intent(test.targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        val isolated = object : ContextWrapper(activity) {
            override fun getSystemService(name: String): Any? =
                if (name == Context.NSD_SERVICE) null else super.getSystemService(name)
        }
        try {
            test.runOnMainSync {
                // Detach the startup form and its focused text field on API 26.
                val host = ComposeView(activity)
                activity.setContentView(host)
                host.setContent {
                    ViewerTheme(false) {
                        CompositionLocalProvider(LocalContext provides isolated) {
                            Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background),
                                contentAlignment = Alignment.Center) { content() }
                        }
                    }
                }
            }
            verify()
        } finally {
            test.runOnMainSync { activity.finish() }
        }
    }

    private fun find(label: String, node: AccessibilityNodeInfo? = ui.rootInActiveWindow): AccessibilityNodeInfo? {
        if (node == null || !node.refresh()) return null
        if (node.text?.toString() == label || node.hintText?.toString() == label) return node
        return (0 until node.childCount).firstNotNullOfOrNull { find(label, node.getChild(it)) }
    }

    private fun await(label: String): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + 5000
        while (SystemClock.uptimeMillis() < deadline) {
            find(label)?.let { return it }
            SystemClock.sleep(50)
        }
        error("未显示 $label")
    }

    private fun click(label: String) {
        val button = generateSequence(await(label)) { it.parent }.first { it.isClickable }
        assertTrue(button.performAction(AccessibilityNodeInfo.ACTION_CLICK))
    }

    private fun fill(label: String, value: String) {
        val editor = generateSequence(await(label)) { it.parent }.first { it.isEditable }
        val input = Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, value) }
        assertTrue(editor.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, input))
    }

    @Test fun phoneAboutOpensOnlySelectedProjectLinksAndKeepsTheAddress() = withViewerPreferences { app ->
        val opened = CopyOnWriteArrayList<String>()
        val browser = object : UriHandler {
            override fun openUri(uri: String) { opened.add(uri) }
        }
        val model = ViewerModel(app)
        onPhone({
            CompositionLocalProvider(LocalUriHandler provides browser) {
                ConnectionPanel(model, tv = false, permitted = true) {}
            }
        }) {
            fill("IPv4 地址", "192.0.2.10")
            generateSequence(await("手填地址")) { it.parent }.firstOrNull { it.isScrollable }
                ?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD)
            click("关于")
            await("${versionChannel(BuildConfig.VERSION_NAME)} · ${BuildConfig.VERSION_NAME}")
            await("构建号 ${BuildConfig.VERSION_CODE}  ·  开发者 ulleo")
            await("github.com/ulleo/ucm")
            assertTrue(opened.isEmpty())
            for (label in listOf("项目主页", "操作手册", "反馈问题", "开源许可 · GNU GPL v3")) click(label)
            test.waitForIdleSync()
            assertEquals(listOf(
                "https://github.com/ulleo/ucm",
                "https://github.com/ulleo/ucm/blob/main/docs/operations.md",
                "https://github.com/ulleo/ucm/issues",
                "https://github.com/ulleo/ucm/blob/main/LICENSE",
            ), opened)
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("192.0.2.10")
        }
    }

    @Test fun televisionAboutWorksWithoutNetworkPermissionOrBrowser() = withViewerPreferences { app ->
        val model = ViewerModel(app)
        val noBrowser = object : UriHandler {
            override fun openUri(uri: String) { throw IllegalArgumentException("没有浏览器") }
        }
        onPhone({
            ViewerTheme(true) {
                CompositionLocalProvider(LocalUriHandler provides noBrowser) {
                    ConnectionPanel(model, tv = true, permitted = false) { error("不应申请权限") }
                }
            }
        }) {
            click("关于")
            await("项目主页")
            ui.waitForIdle(300, 3000)
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_DOWN)
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_CENTER)
            await("无法打开链接")
            await("https://github.com/ulleo/ucm/blob/main/docs/operations.md")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("项目主页")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("允许访问局域网")
        }
    }

    @Test fun emptyAddressShowsCorrectionWithoutLeavingConnectionForm() = onPhone({
        val model = remember { ViewerModel(object : Application() { init { attachBaseContext(test.context) } }) }
        ConnectionPanel(model, tv = false, permitted = true) {}
    }) {
        generateSequence(await("手填地址")) { it.parent }.firstOrNull { it.isScrollable }
            ?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD)
        click("连接")
        assertNull(find("连接备用地址"))
        await("请填写电脑显示的 IPv4 地址和端口")
        await("手填地址")
    }

    @Test fun forwardedPairingReusesExternalAddressAndRequiresTheLanTarget() = onPhone({
        var notice by remember { mutableStateOf("") }
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
            if (notice.isNotEmpty()) Text(notice)
            AddressForm(null, emptyList(), busy = false,
                choose = { notice = "普通 $it" },
                pairForwarded = { external, primary -> notice = "外网 $external，内网 $primary" },
                choosePrimary = {}, pairPrimary = {}, chooseBackup = {}, removeBackup = {},
                deleteConnection = {}, message = { notice = it })
        }
    }) {
        click("通过内网穿透配对")
        await("内网穿透配对")
        assertNull(find("附近的电脑"))
        fill("外网 IPv4 地址", "https://192.0.2.10:8080/")
        await("8080")
        assertNull(find("连接"))
        click("核对电脑身份")
        await("请填写内网 IPv4 地址和端口")
        click("返回普通连接")
        click("连接")
        await("普通 192.0.2.10:8080")
        click("通过内网穿透配对")
        fill("内网 IPv4 地址", "192.168.1.8:1500")
        await("1500")
        assertNull(find("外网 192.0.2.10:8080，内网 192.168.1.8:1500"))
        click("核对电脑身份")
        await("外网 192.0.2.10:8080，内网 192.168.1.8:1500")
        assertNull(find("访问密码"))
    }

    @Test fun explicitPairingUsesTheOriginalAddressOrTheConfirmedForwardingPair() {
        val primary = Endpoint("192.168.1.8", 1500)
        val backup = Endpoint("192.0.2.10", 8080)
        val session = Session(1, 1, "ok", "电脑", "1.0", ViewerLibrary("work", "target", "epoch", false), false)
        val saved = Login(primary, byteArrayOf(), "old", session).backup(backup)
        onPhone({
            var notice by remember { mutableStateOf("") }
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
                if (notice.isNotEmpty()) Text(notice)
                AddressForm(saved, listOf(Nearby("电脑", primary)), busy = false,
                    choose = { error("不应普通连接") },
                    pairForwarded = { external, lan -> notice = "外网 $external，内网 $lan" },
                    choosePrimary = { error("不应恢复原登录") },
                    pairPrimary = { notice = "重新核对原地址" },
                    chooseBackup = { error("不应切换备用地址") },
                    removeBackup = { error("不应移除备用地址") },
                    deleteConnection = {}, message = { notice = it })
            }
        }) {
            assertNull(find("附近的电脑"))
            click("重新配对")
            await("重新核对原地址")
            click("通过内网穿透重新配对")
            await(backup.host)
            await(primary.host)
            assertNull(find("重新配对"))
            click("返回普通连接")
            await("备用地址 · 上次连接")
            click("通过内网穿透重新配对")
            fill(backup.host, "192.0.2.11:8443")
            await("8443")
            click("核对电脑身份")
            await("外网 192.0.2.11:8443，内网 $primary")
        }
    }

    @Test fun expiredLoginKeepsBothRoutesAvailableOnPhoneAndTelevision() {
        val primary = Endpoint("192.168.1.8", 1500)
        val backup = Endpoint("192.0.2.10", 8080)
        val saved = RememberedComputer(primary, backup, true, byteArrayOf(), "电脑")
        for (tv in listOf(false, true)) {
            onPhone({
                var notice by remember { mutableStateOf("") }
                ViewerTheme(tv) {
                    CompositionLocalProvider(LocalTV provides tv) {
                        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
                            if (notice.isNotEmpty()) Text(notice)
                            AddressForm(saved, emptyList(), busy = false,
                                choose = { error("不应手填") }, pairForwarded = { _, _ -> error("未选择重配") },
                                choosePrimary = { notice = "局域网登录" }, pairPrimary = { error("未选择重配") },
                                chooseBackup = { notice = "外网登录 $it" }, removeBackup = { error("不应移除") },
                                deleteConnection = {}, message = { notice = it })
                        }
                    }
                }
            }) {
                await("登录已失效。请选择地址，输入电脑当前的访问密码重新登录。")
                click(if (tv) "备用地址 · 上次连接  ·  $backup" else "备用地址 · 上次连接")
                await("外网登录 $backup")
                click(if (tv) "原地址  ·  $primary" else "原地址")
                await("局域网登录")
            }
        }
    }

    @Test fun expiredLanLoginCanStartForwardedPairingAndEditBothAddresses() {
        val saved = RememberedComputer(Endpoint("192.168.1.8", 1500), null, false, byteArrayOf(), "电脑")
        onPhone({
            var notice by remember { mutableStateOf("") }
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
                if (notice.isNotEmpty()) Text(notice)
                AddressForm(saved, emptyList(), busy = false, choose = {},
                    pairForwarded = { external, lan -> notice = "外网 $external，内网 $lan" },
                    choosePrimary = {}, pairPrimary = {}, chooseBackup = {}, removeBackup = {},
                    deleteConnection = {}, message = { notice = it })
            }
        }) {
            click("通过内网穿透重新配对")
            await(saved.primaryAddress.host)
            fill("外网 IPv4 地址", "192.0.2.11:8443")
            fill(saved.primaryAddress.host, "192.168.1.12:1600")
            await("1600")
            click("核对电脑身份")
            await("外网 192.0.2.11:8443，内网 192.168.1.12:1600")
        }
    }

    @Test fun pairedComputerCanAddUpdateAndRemoveAManuallySelectedBackup() {
        val primary = Endpoint("192.168.1.8", 1500)
        val session = Session(1, 1, "ok", "电脑", "1.0", ViewerLibrary("work", "target", "epoch", false), false)
        val attempts = AtomicInteger()
        onPhone({
            var backup by remember { mutableStateOf<Endpoint?>(null) }
            var useBackup by remember { mutableStateOf(false) }
            val saved = Login(primaryAddress = primary, root = byteArrayOf(), token = "test", session = session,
                backupAddress = backup, useBackup = useBackup)
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
                AddressForm(saved, listOf(Nearby("电脑", primary)), busy = false,
                    choose = { error("切换已配对电脑时不能发起新配对") },
                    pairForwarded = { _, _ -> error("切换地址不能发起新配对") },
                    choosePrimary = { useBackup = false },
                    pairPrimary = { error("切换地址不能重新配对") },
                    chooseBackup = {
                        attempts.incrementAndGet()
                        backup = it
                        useBackup = true
                    },
                    removeBackup = { backup = null },
                    deleteConnection = {}, message = { error(it) })
            }
        }) {
            await("原地址")
            assertNull(find("附近的电脑"))
            assertNull(find("通过内网穿透配对"))
            fill("IPv4 地址", "192.0.2.10")
            fill("端口", "8080")
            click("连接备用地址")
            await("备用地址 · 上次连接")
            await("192.0.2.10:8080")
            assertNull(find("移除备用地址"))
            fill("192.0.2.10", "https://192.0.2.11:8443/")
            await("8443")
            assertEquals(1, attempts.get())
            await("192.0.2.10:8080")
            click("更新备用地址并连接")
            await("192.0.2.11:8443")
            assertEquals(2, attempts.get())
            click("原地址")
            await("原地址 · 上次连接")
            click("备用地址")
            await("备用地址 · 上次连接")
            click("原地址")
            click("移除备用地址")
            await("原地址")
            assertNull(find("备用地址"))
        }
    }

    @Test fun deletingConnectionRequiresConfirmationAndReturnsToFirstContact() {
        val primary = Endpoint("192.168.1.8", 1500)
        val backup = Endpoint("192.0.2.10", 8080)
        onPhone({
            var saved by remember { mutableStateOf<RememberedComputer?>(
                RememberedComputer(primary, backup, true, byteArrayOf(), "电脑"),
            ) }
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())) {
                AddressForm(saved, emptyList(), busy = false, choose = {}, pairForwarded = { _, _ -> },
                    choosePrimary = {}, pairPrimary = {}, chooseBackup = {}, removeBackup = {},
                    deleteConnection = { saved = null }, message = {})
            }
        }) {
            click("删除连接配置")
            await("删除连接配置？")
            click("取消")
            await("备用地址 · 上次连接")
            click("删除连接配置")
            click("确认删除")
            await("通过内网穿透配对")
            assertNull(find("删除连接配置"))
            assertNull(find("备用地址 · 上次连接"))
        }
    }

    @Test fun logoutOnlyRunsUponExplicitConfirmation() {
        val exits = AtomicInteger()
        onPhone({ PhoneLogout(Modifier, enabled = true) { exits.incrementAndGet() } }) {
            val button = Rect().also { await("退出登录").getBoundsInScreen(it) }
            click("退出登录")
            click("取消")
            ui.waitForIdle(350, 3000)
            assertEquals(0, exits.get())
            // API 26 can keep the closed dialog as its active accessibility
            // window. A physical tap also proves the scrim no longer blocks it.
            val down = SystemClock.uptimeMillis()
            for (action in listOf(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP)) {
                val e = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action,
                    button.exactCenterX(), button.exactCenterY(), 0)
                test.sendPointerSync(e)
                e.recycle()
            }
            click("确认退出")
            test.waitForIdleSync()
            assertEquals(1, exits.get())
        }
    }

    private fun withViewerPreferences(verify: (Application) -> Unit) {
        val prefs = test.context.getSharedPreferences("viewer-preferences-test", 0)
        val app = object : Application() {
            init { attachBaseContext(test.context) }
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        prefs.edit().clear().apply()
        try {
            verify(app)
        } finally {
            prefs.edit().clear().apply()
        }
    }

    @Test fun phoneNightModePersistsIndependentlyOfTheSelectedInterface() = withViewerPreferences { app ->
        val phone = ViewerModel(app)
        assertFalse(phone.nightMode)
        phone.toggleNightMode()
        phone.select(Mode.TV)
        val reopened = ViewerModel(app)
        assertTrue(reopened.nightMode)
        reopened.select(Mode.Phone)
        assertTrue(reopened.nightMode)
        reopened.toggleNightMode()
        assertFalse(ViewerModel(app).nightMode)
    }

    @Test fun narrowShelfShortcutWrapsTheEntireRecoveredRetryMessage() {
        val books = (1..4).map { EhBook(it.toString(), kind = "new") }
        val state = MutableStateFlow(SyncState(phase = SyncPhase.Offline, recovered = true, books = books,
            results = books.associate { it.gid to SyncResult(it.gid, it.gid == "1" || it.gid == "3") },
            retryRound = RetryRound(null, setOf("2", "3", "4"), failed = setOf("2"))))
        val entry = SyncEntry(EhSync.get(test.targetContext), state, {}) {}
        lateinit var root: RootForTest
        onPhone({
            root = LocalView.current as RootForTest
            CompositionLocalProvider(LocalSyncEntry provides entry) {
                Box(Modifier.width(300.dp)) { PhoneSyncEntry() }
            }
        }) {
            val summary = "上次同步未完成 · 累计成功 2 本 · 本次重试 2/3 本"
            for ((phase, label) in listOf(SyncPhase.Offline to "$summary · 等待重新连接", SyncPhase.Paused to summary)) {
                state.value = state.value.copy(phase = phase)
                await(label)
                // An ellipsized Text can still expose the full accessibility label.
                val layouts = mutableListOf<TextLayoutResult>()
                test.runOnMainSync {
                    val text = root.semanticsOwner.getAllSemanticsNodes(mergingEnabled = false).single {
                        it.config.getOrNull(SemanticsProperties.Text)?.singleOrNull()?.text == label
                    }
                    text.config[SemanticsActions.GetTextLayoutResult].action!!.invoke(layouts)
                }
                val layout = layouts.single()
                assertFalse(layout.hasVisualOverflow)
                assertFalse(layout.isLineEllipsized(layout.lineCount - 1))
                assertEquals(label.length, layout.getLineEnd(layout.lineCount - 1, visibleEnd = true))
            }
        }
    }

    @Test fun shortPhoneCanReopenSyncFromSettingsAndConnection() = withViewerPreferences { app ->
        val model = ViewerModel(app)
        val session = Session(1, 1, "ok", "合成电脑", "1.0", ViewerLibrary("work", "target", "epoch", false), false)
        val saved = Login(Endpoint("192.0.2.5", 1500), byteArrayOf(), "test", session)
        val state = MutableStateFlow(SyncState(phase = SyncPhase.Paused))
        val taps = AtomicInteger()
        val entry = SyncEntry(EhSync.get(test.targetContext), state, {}) { taps.incrementAndGet() }
        for (settings in listOf(true, false)) onPhone({
            CompositionLocalProvider(LocalSyncEntry provides entry) {
                Box(Modifier.width(460.dp).height(260.dp)) {
                    if (settings) PhoneSettings(model, saved)
                    else ConnectionPanel(model, tv = false, permitted = false) {}
                }
            }
        }) {
            val anchor = await(if (settings) "电脑连接" else "连接电脑")
            val label = if (settings) "EhViewer 同步" else "已暂停 · 已成功 0 本"
            val scroll = generateSequence(anchor) { it.parent }.first { it.isScrollable }
            val threshold = (48 * test.targetContext.resources.displayMetrics.density).toInt()
            fun button() = generateSequence(find(label)) { it.parent }.firstOrNull { it.isClickable }
            val deadline = SystemClock.uptimeMillis() + 4000
            while (SystemClock.uptimeMillis() < deadline) {
                val rect = Rect()
                button()?.getBoundsInScreen(rect)
                if (rect.height() >= threshold) break
                assertTrue(scroll.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD))
                ui.waitForIdle(300, 2000)
            }
            val action = checkNotNull(button())
            assertTrue(Rect().also(action::getBoundsInScreen).height() >= threshold)
            assertTrue(action.performAction(AccessibilityNodeInfo.ACTION_CLICK))
            test.waitForIdleSync()
            assertEquals(if (settings) 1 else 2, taps.get())
        }
    }

    @Test fun versionSectionKeepsUpdateCheckVisibleOnNarrowScreensAndReachableByRemote() = withViewerPreferences { app ->
        val model = ViewerModel(app)
        onPhone({
            Column(Modifier.width(240.dp).verticalScroll(rememberScrollState())) { VersionSettings(model) }
        }) {
            assertTrue(await("版本更新").isHeading)
            val version = Rect().also { await(BuildConfig.VERSION_NAME).getBoundsInScreen(it) }
            val check = Rect().also { await("检查更新").getBoundsInScreen(it) }
            assertTrue(!version.isEmpty && !check.isEmpty && version.bottom <= check.top)
        }
        onPhone({
            ViewerTheme(true) {
                CompositionLocalProvider(LocalTV provides true) {
                    val start = remember { FocusRequester() }
                    Column(Modifier.verticalScroll(rememberScrollState())) {
                        Action("预加载", Modifier.focusRequester(start)) {}
                        VersionSettings(model)
                        AboutEntry()
                    }
                    LaunchedEffect(Unit) { start.requestFocus() }
                }
            }
        }) {
            assertTrue(await("版本更新").isHeading)
            ui.waitForIdle(300, 3000)
            for (target in listOf("检查更新", "关于")) {
                test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_DOWN)
                ui.waitForIdle(150, 2000)
                assertTrue(generateSequence(await(target)) { it.parent }.any { it.isFocused })
            }
        }
    }

    @Test fun cacheLimitFollowsTheCurrentInterfaceUntilExplicitlySetOnThisDevice() = withViewerPreferences { app ->
        val phone = ViewerModel(app)
        assertEquals(256L shl 20, phone.cacheSize.bytes(false))
        assertEquals(128L shl 20, phone.cacheSize.bytes(true))
        onPhone({ CacheSizePicker(phone) }) {
            await("默认 · 256 MiB")
            click("缓存大小")
            click("2 GiB")
            test.waitForIdleSync()
            assertEquals(2L shl 30, phone.cacheSize.bytes(false))
        }
        val television = ViewerModel(app)
        assertEquals(2L shl 30, television.cacheSize.bytes(true))
        onPhone({
            ViewerTheme(true) {
                CompositionLocalProvider(LocalTV provides true) { CacheSizePicker(television) }
            }
        }) {
            click("缓存大小  ·  2 GiB")
            await("默认 · 128 MiB")
            ui.waitForIdle(300, 3000)
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_UP)
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_CENTER)
            test.waitForIdleSync()
            assertEquals(CacheSize.GiB1, television.cacheSize)
            assertEquals(1L shl 30, ViewerModel(app).cacheSize.bytes(false))
        }
    }

    @Test fun prefetchDefaultsToThreeAndOneAndCanBeDisabledOrExtended() = withViewerPreferences { app ->
        val phone = ViewerModel(app)
        assertEquals(3, phone.prefetchAhead)
        onPhone({ PrefetchPicker(phone) }) {
            await("3 + 1（默认）")
            click("预加载")
            await("1 + 1")
            await("5 + 1")
            await("8 + 1")
            click("关闭")
            test.waitForIdleSync()
        }
        val television = ViewerModel(app)
        assertEquals(0, television.prefetchAhead)
        onPhone({
            ViewerTheme(true) {
                CompositionLocalProvider(LocalTV provides true) { PrefetchPicker(television) }
            }
        }) {
            click("预加载  ·  关闭")
            click("8 + 1")
            test.waitForIdleSync()
            assertEquals(8, ViewerModel(app).prefetchAhead)
        }
    }

    @Test fun manualPhoneCheckRevealsDownloadWithoutAutoScrollingOnEntry() {
        val busy = mutableStateOf(false)
        val scroll = androidx.compose.foundation.ScrollState(0)
        onPhone({
            Column(Modifier.width(280.dp).height(160.dp).verticalScroll(scroll)) {
                PhoneUpdateCard(busy.value, { busy.value = true }) { action ->
                    if (!busy.value) {
                        Text("可更新至正式版", Modifier.height(100.dp))
                        Action("下载更新", action) {}
                        Text("更新说明".repeat(100))
                    }
                }
            }
        }) {
            await("检查更新")
            ui.waitForIdle(300, 3000)
            assertEquals(0, scroll.value)
            click("检查更新")
            ui.waitForIdle(150, 2000)
            assertTrue(busy.value)
            test.runOnMainSync { busy.value = false }
            await("下载更新")
            ui.waitForIdle(300, 3000)
            assertTrue(scroll.value > 0 && scroll.value < scroll.maxValue)
        }
    }

    @Test fun downloadPrecedesLongNotesOnBothDevicesAndOnlyOverflowTakesFocus() = withViewerPreferences { app ->
        val model = ViewerModel(app)
        val short = "手机更新。\n电视更新。"
        val long = (1..16).joinToString("\n") { "• 第 ${it} 条更新。" }
        val info = Update(BuildConfig.APPLICATION_ID, BuildConfig.VERSION_CODE.toLong() + 1, "1.2.3", false,
            long, 1L, "", 1, 1, 1, 1)
        onPhone({
            Column(Modifier.verticalScroll(rememberScrollState())) { AvailableUpdate(model, info) }
        }) {
            val download = Rect().also { await("下载更新").getBoundsInScreen(it) }
            val notes = Rect().also { await(long).getBoundsInScreen(it) }
            assertTrue(!download.isEmpty && !notes.isEmpty && download.bottom <= notes.top)
        }
        onPhone({
            ViewerTheme(true) {
                CompositionLocalProvider(LocalTV provides true) {
                    val start = remember { FocusRequester() }
                    Column(Modifier.verticalScroll(rememberScrollState())) {
                        Action("检查更新", Modifier.focusRequester(start)) {}
                        AvailableUpdate(model, info)
                        UpdateNotes(short)
                        AboutEntry()
                    }
                    LaunchedEffect(Unit) { start.requestFocus() }
                }
            }
        }) {
            fun focused(label: String) = generateSequence(find(label)) { it.parent }.any { it.isFocused }
            fun move(key: Int) {
                test.sendKeyDownUpSync(key)
                ui.waitForIdle(150, 2000)
            }
            await("检查更新")
            ui.waitForIdle(300, 3000)
            move(KeyEvent.KEYCODE_DPAD_DOWN)
            assertTrue(focused("下载更新"))
            for ((key, target) in listOf(KeyEvent.KEYCODE_DPAD_DOWN to "关于", KeyEvent.KEYCODE_DPAD_UP to "下载更新")) {
                move(key)
                assertTrue(focused(long))
                move(key)
                assertTrue(focused(long))
                for (i in 1..8) {
                    move(key)
                    assertFalse(focused(short))
                    if (focused(target)) break
                }
                assertTrue(focused(target))
            }
        }
    }
}
