package com.ulleo.ucm.viewer

import android.app.Application
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Rect
import android.os.SystemClock
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.compose.foundation.background
import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.platform.ComposeView
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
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

    private fun await(label: String): AccessibilityNodeInfo {
        fun find(node: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
            if (node == null || !node.refresh()) return null
            if (node.text?.toString() == label) return node
            return (0 until node.childCount).firstNotNullOfOrNull { find(node.getChild(it)) }
        }
        val deadline = SystemClock.uptimeMillis() + 5000
        while (SystemClock.uptimeMillis() < deadline) {
            find(ui.rootInActiveWindow)?.let { return it }
            SystemClock.sleep(50)
        }
        error("未显示 $label")
    }

    private fun click(label: String) {
        val button = generateSequence(await(label)) { it.parent }.first { it.isClickable }
        assertTrue(button.performAction(AccessibilityNodeInfo.ACTION_CLICK))
    }

    @Test fun emptyAddressShowsCorrectionWithoutLeavingConnectionForm() = onPhone({
        val model = remember { ViewerModel(object : Application() { init { attachBaseContext(test.context) } }) }
        ConnectionPanel(model, tv = false, permitted = true) {}
    }) {
        generateSequence(await("手填地址")) { it.parent }.firstOrNull { it.isScrollable }
            ?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD)
        click("连接")
        await("请填写电脑显示的 IPv4 地址和端口")
        await("手填地址")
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
