package com.ulleo.ucm.viewer

import android.app.Application
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.compose.foundation.background
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.ui.platform.ComposeView
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.test.platform.app.InstrumentationRegistry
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
                choosePrimary = {}, chooseBackup = {}, removeBackup = {}, message = { notice = it })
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
                    pairForwarded = { _, _ -> error("已配对时不能通过内网穿透发起新配对") },
                    choosePrimary = { useBackup = false },
                    chooseBackup = {
                        attempts.incrementAndGet()
                        backup = it
                        useBackup = true
                    },
                    removeBackup = { backup = null },
                    message = { error(it) })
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
}
