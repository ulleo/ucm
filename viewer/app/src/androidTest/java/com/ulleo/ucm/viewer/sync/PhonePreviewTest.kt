package com.ulleo.ucm.viewer.sync

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.MainActivity
import com.ulleo.ucm.viewer.ViewerTheme
import java.io.ByteArrayOutputStream
import org.junit.Assert.*
import org.junit.Test

class PhonePreviewTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val ui = test.uiAutomation
    private val books = List(12) { EhBook("${200 + it}", "合成书 $it", kind = "new",
        downloadTimeMillis = 1_704_067_200_000L + it) }
    private val preview = SyncState(available = true, database = "长名称".repeat(25) + ".db",
        databaseBytes = 65536, computer = "合成电脑").preview(books)
    private var panelDensity = 1f

    @Test fun desktopCoverIsAResizedJpeg() {
        val source = Bitmap.createBitmap(600, 900, Bitmap.Config.ARGB_8888)
        val output = ByteArrayOutputStream()
        assertTrue(source.compress(Bitmap.CompressFormat.PNG, 100, output))
        source.recycle()
        val jpeg = requireNotNull(coverJpeg(output.toByteArray()))
        val info = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(jpeg, 0, jpeg.size, info)
        assertEquals("image/jpeg", info.outMimeType)
        assertTrue(info.outWidth in 1..168 && info.outHeight in 1..232)
        assertTrue(jpeg.size <= 32 * 1024)
    }

    @Test fun onlySelectionsWithPhoneOriginalsShowTheCoverNotice() {
        val label = "电脑核对清单时会按需获取已选漫画的缩略图。"
        panel(640, preview) { shown(label) }
        panel(640, preview.preview(listOf(EhBook("1", kind = "register")))) {
            button("请求同步")
            assertNull(find { it.text?.toString() == label })
        }
    }

    // The host applies system insets and consumes 54 dp for the toolbar.
    private fun panel(height: Int, state: SyncState, width: Int = if (height == 640) 360 else 640, verify: () -> Unit) {
        val context = test.targetContext
        val intent = Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        try {
            test.runOnMainSync {
                val sync = EhSync.get(context)
                activity.setContent {
                    ViewerTheme(tv = false) {
                        BoxWithConstraints(Modifier.fillMaxSize().safeDrawingPadding(), contentAlignment = Alignment.Center) {
                            // Keep the requested dp viewport even on a portrait test device.
                            panelDensity = minOf(LocalDensity.current.density, constraints.maxWidth.toFloat() / width,
                                constraints.maxHeight.toFloat() / height)
                            CompositionLocalProvider(LocalDensity provides Density(panelDensity)) {
                                Box(Modifier.size(width.dp, (height - 54).dp)) {
                                    when (state.phase) {
                                        SyncPhase.Preview -> Preview(sync, state)
                                        SyncPhase.Preparing -> Preparing(sync, state)
                                        else -> Progress(sync, state) {}
                                    }
                                }
                            }
                        }
                    }
                }
            }
            ui.waitForIdle(200, 3000)
            verify()
        } finally {
            test.runOnMainSync { activity.finish() }
        }
    }

    private fun find(node: AccessibilityNodeInfo? = ui.rootInActiveWindow,
        matches: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
        if (node == null || !node.refresh()) return null
        if (matches(node) && !Rect().also(node::getBoundsInScreen).isEmpty) return node
        return (0 until node.childCount).firstNotNullOfOrNull { find(node.getChild(it), matches) }
    }

    private fun shown(label: String, scroll: Boolean = false): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + 3500
        while (SystemClock.uptimeMillis() < deadline) {
            find { it.text?.toString() == label || it.contentDescription?.toString() == label }?.let { return it }
            if (scroll) find { it.isScrollable }?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD)
            SystemClock.sleep(if (scroll) 300 else 50)
        }
        error("未显示 $label")
    }

    private fun button(label: String) =
        generateSequence(shown(label)) { it.parent }.first { it.isClickable && it.isEnabled }

    private fun checkList() {
        val editor = generateSequence(shown("搜索标题或 GID", scroll = true)) { it.parent }.first { it.isEditable }
        val query = Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "211") }
        assertTrue(editor.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, query))
        shown("清空搜索")
        val row = generateSequence(shown("ehv:211")) { it.parent }.first { it.isCheckable && it.isClickable }
        shown("下载于 ${downloadDate(1_704_067_200_011L)}")
        val height = Rect().also(row::getBoundsInScreen).height() / panelDensity
        assertTrue("单本勾选区域过小，只有 $height dp", height >= 48)
        assertTrue(row.performAction(AccessibilityNodeInfo.ACTION_CLICK))
        // The complete DB disclosure must stay with the approval button even when filtered.
        val db = shown("整份导出库")
        shown(exportDisclosure)
        if (find { it.text?.toString() == "请求同步" } == null) {
            val scroll = generateSequence(db) { it.parent }.first { it.isScrollable }
            assertTrue(scroll.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD))
        }
        button("请求同步")
    }

    @Test fun narrowLandscapeKeepsBooksAndConfirmationReachable() {
        for (width in listOf(420, 487)) {
            panel(260, preview.copy(message = "已取消准备，勾选已保留"), width) { checkList() }
        }
    }

    @Test fun cancelledPreparationRetainsSearchAndBookSelectionOnShortScreens() {
        for (height in listOf(260, 280, 320, 640)) {
            panel(height, preview.copy(message = "已取消准备，勾选已保留")) {
                shown("已取消准备，勾选已保留")
                checkList()
            }
        }
    }

    @Test fun statisticsAndLongFailureDoNotHideTheChecklist() {
        panel(260, preview) {
            shown("正在统计文件 0 / 12 本，可直接选书")
            checkList()
        }
        panel(260, preview.copy(message = "连接暂时中断，请检查电脑后重试。".repeat(6))) { checkList() }
    }

    @Test fun preparationAndProgressActionsRemainAvailable() {
        panel(260, preview.copy(phase = SyncPhase.Preparing)) { button("取消准备") }
        panel(260, preview.copy(phase = SyncPhase.Sending)) {
            button("暂停同步")
            assertTrue(button("终止本批").performAction(AccessibilityNodeInfo.ACTION_CLICK))
            shown("成功 0 本，失败 0 本，未处理 12 本。")
            shown("如已断线，将先清理手机暂存。电脑重连后再核对接收结果并清理。", scroll = true)
            button("确认终止")
            assertTrue(button("取消").performAction(AccessibilityNodeInfo.ACTION_CLICK))
            button("暂停同步")
        }
        panel(260, preview.copy(phase = SyncPhase.Paused)) { button("继续同步") }
    }
}
