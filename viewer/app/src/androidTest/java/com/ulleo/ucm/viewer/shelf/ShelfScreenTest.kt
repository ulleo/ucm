package com.ulleo.ucm.viewer.shelf

import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Rect
import android.os.Bundle
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.State
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.platform.LocalContext
import androidx.core.view.accessibility.AccessibilityNodeInfoCompat
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test

class ShelfScreenTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val ui = test.uiAutomation
    private val prefs = test.context.getSharedPreferences("shelf-test", 0)

    @Before @After fun resetPreferences() { prefs.edit().clear().apply() }

    private class Desktop(override val cacheDir: File, extraBooks: Int) : ViewerRemote {
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "epoch", false)
        @Volatile var title = "细雨"
        @Volatile var partial = false
        @Volatile var offline = false
        @Volatile var unavailable = false
        val requests = CopyOnWriteArrayList<String>()
        private fun book(id: String, chapter: String = "") =
            Member(id, "path-$id", chapter = chapter, status = "packed", readable = true)
        private val books = listOf(
            Card("series:2", "春夏秋冬", listOf(book("2", "2-3"), book("3", "9").copy(special = true)), "2"),
            Card("book:4", "新雪", listOf(book("4"))),
        ) + List(extraBooks) { Card("book:t$it", "卷$it", listOf(book("t$it"))) }
        override suspend fun post(path: String, body: String): String {
            if (path == "detail") {
                if (unavailable) throw ViewerFailure("gone", "不可读")
                val id = JSONObject(body).getString("cardId")
                requests.add(id)
                val card = JSONObject(Json.encodeToString(books.single { it.cardId == id }))
                val members = card.getJSONArray("members")
                for (i in 0 until members.length()) members.getJSONObject(i).put("pageCount", 12 + i)
                if (partial && members.length() > 1) members.getJSONObject(1).remove("pageCount")
                return """{"version":"v-$partial","unchanged":false,"card":$card}"""
            }
            check(path == "catalog")
            if (offline) throw ViewerFailure("offline", "电脑离线")
            val cards = if (title == "empty") emptyList() else
                listOf(Card("book:1", title, listOf(Member("1", status = "pending")), groupIds = listOf("pending"))) + books
            return """{"library":${Json.encodeToString(library)},"version":"$title","snapshotId":"s1",
                "unchanged":false,"cursor":"","scan":0,"removed":[],
                "groups":[{"groupId":"pending","name":"待整理","kind":"pending"},
                    {"groupId":"folder:0","name":"A组","kind":"folder"},
                    {"groupId":"folder:1","name":"青山","kind":"folder"}],
                "cards":${Json.encodeToString(cards)}}"""
        }
        override suspend fun fetch(path: String, body: String): ViewerBytes = error("不请求图像")
    }

    private fun onShelf(
        tv: Boolean, extraBooks: Int = 0, updateNotice: State<String?>? = null,
        onSettings: () -> Unit = {}, verify: (Desktop) -> Unit,
    ) {
        val context = test.targetContext
        val desktop = Desktop(kotlin.io.path.createTempDirectory(context.cacheDir.toPath()).toFile(), extraBooks)
        val intent = Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        val sandbox = object : ContextWrapper(activity) {
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        try {
            test.runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalContext provides sandbox) {
                        ViewerTheme(tv) { ShelfScreen(desktop, tv, onSettings, updateNotice?.value) }
                    }
                }
            }
            await("未入库")
            ui.waitForIdle(450, 5000)
            verify(desktop)
        } finally {
            test.runOnMainSync { activity.finish() }
            desktop.cacheDir.deleteRecursively()
        }
    }

    private fun find(name: String, root: AccessibilityNodeInfo? = ui.rootInActiveWindow): AccessibilityNodeInfo? {
        if (root == null || !root.refresh()) return null
        if (root.text?.toString() == name || root.contentDescription?.toString() == name ||
            root.hintText?.toString() == name) return root
        return (0 until root.childCount).firstNotNullOfOrNull { find(name, root.getChild(it)) }
    }

    private fun await(name: String): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + 5000
        while (SystemClock.uptimeMillis() < deadline) {
            find(name)?.let { return it }
            SystemClock.sleep(50)
        }
        error("未显示 $name")
    }

    private fun awaitHidden(name: String) {
        val deadline = SystemClock.uptimeMillis() + 5000
        while (find(name) != null && SystemClock.uptimeMillis() < deadline) SystemClock.sleep(50)
        assertNull("仍显示 $name", find(name))
    }

    private fun input(command: String) {
        ParcelFileDescriptor.AutoCloseInputStream(ui.executeShellCommand("input $command")).use { it.readBytes() }
    }

    private fun tap(name: String) {
        val bounds = Rect().also { await(name).getBoundsInScreen(it) }
        input("tap ${bounds.centerX()} ${bounds.centerY()}")
    }

    private fun click(name: String) {
        val node = generateSequence(await(name)) { it.parent }.first { it.isClickable }
        assertTrue(node.performAction(AccessibilityNodeInfo.ACTION_CLICK))
    }

    private fun swipe(x1: Float, y1: Float, x2: Float, y2: Float, held: () -> Unit = {}) {
        val screen = Rect().also { ui.rootInActiveWindow.getBoundsInScreen(it) }
        val down = SystemClock.uptimeMillis()
        fun send(action: Int, fraction: Float) {
            val x = screen.left + (x1 + (x2 - x1) * fraction) * screen.width()
            val y = screen.top + (y1 + (y2 - y1) * fraction) * screen.height()
            val event = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, x, y, 0)
            test.sendPointerSync(event)
            event.recycle()
        }
        send(MotionEvent.ACTION_DOWN, 0f)
        try {
            for (i in 1..12) {
                SystemClock.sleep(16)
                send(MotionEvent.ACTION_MOVE, i / 12f)
            }
            held()
        } finally {
            send(MotionEvent.ACTION_UP, 1f)
        }
    }

    @Test fun searchFiltersGroupsAndFavoritesStayUnderRecentUntilRemoved() {
        fun order(first: String, second: String) {
            fun y(name: String) = Rect().also { await(name).getBoundsInScreen(it) }.centerY()
            assertTrue(y("最近阅读") < y(first))
            assertTrue(y(first) < y(second))
        }
        onShelf(false) {
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            val placeholder = await("搜索分组")
            val editor = generateSequence(placeholder) { it.parent }.first { it.isEditable }
            order("A组", "青山")
            val query = Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "a") }
            assertTrue(editor.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, query))
            await("清空搜索")
            await("A组")
            assertNull(find("青山"))
            click("清空搜索")
            click("收藏青山")
            await("取消收藏青山")
            order("青山", "A组")
        }
        onShelf(false) {
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            order("青山", "A组")
            click("取消收藏青山")
            await("取消收藏「青山」？")
            click("保留")
            await("取消收藏青山")
            order("青山", "A组")
            click("取消收藏青山")
            await("取消收藏「青山」？")
            click("取消收藏")
            await("收藏青山")
            order("A组", "青山")
        }
    }

    @Test fun tvDefaultsToKeepingTheFavoriteAndBackReturnsToTheMenu() {
        onShelf(true) {
            click("打开分类")
            click("收藏A组")
            for (key in listOf("KEYCODE_DPAD_CENTER", "KEYCODE_BACK")) {
                click("取消收藏A组")
                await("取消收藏「A组」？")
                ui.waitForIdle(350, 3000)
                input("keyevent $key")
                await("取消收藏A组")
            }
        }
    }

    @Test fun swipingRightFromTheLeftOfACardOpensCategories() {
        onShelf(false) {
            assertNull(find("最近阅读"))
            swipe(.15f, .4f, .74f, .43f) {
                // The drawer must already follow the finger before ACTION_UP.
                await("最近阅读")
            }
            ui.waitForIdle(450, 3000)
            await("最近阅读")
            swipe(.69f, .42f, .12f, .41f)
            awaitHidden("最近阅读")
            await("打开分类")
        }
    }

    @Test fun phoneToolbarKeepsFullTouchTargetsAndCanClearAnEmptyGroup() = onShelf(false) {
        fun target(name: String): Rect {
            val node = generateSequence(await(name)) { it.parent }.first { it.isClickable }
            val rect = Rect().also(node::getBoundsInScreen)
            val minimum = (48 * test.targetContext.resources.displayMetrics.density).toInt()
            assertTrue("$name $rect", rect.width() >= minimum && rect.height() >= minimum)
            return rect
        }
        target("打开分类")
        target("刷新")
        target("三列漫画墙")
        tap("打开分类")
        ui.waitForIdle(450, 3000)
        target("收藏A组")
        target("设置")
        val editor = generateSequence(await("搜索分组")) { it.parent }.first { it.isEditable }
        val query = Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "a") }
        assertTrue(editor.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, query))
        await("清空搜索")
        click("A组")
        // Empty state appears behind the scrim before the close animation ends.
        awaitHidden("设置")
        await("这个分组还没有漫画")
        ui.waitForIdle(450, 3000)
        val clear = target("清除筛选")
        input("tap ${clear.centerX()} ${clear.centerY()}")
        await("最近更新")
        await("未入库")
        assertNull(find("清除筛选"))
        assertNull(find("搜索分组"))
        tap("打开分类")
        ui.waitForIdle(450, 3000)
        await("搜索分组")
        assertNull(find("清空搜索"))
        await("青山")
    }

    @Test fun phoneUpdateMarksSettingsWithoutMovingBooks() {
        val notice = mutableStateOf<String?>(null)
        val opened = AtomicBoolean()
        val available = "可更新至预览版 1.2.3\n合成更新说明"
        fun update(value: String?) {
            test.runOnMainSync { notice.value = value }
            ui.waitForIdle(350, 3000)
        }
        fun settingsState(): String? {
            val row = generateSequence(await("设置")) { it.parent }.first { it.isClickable }
            assertTrue(row.refresh())
            return AccessibilityNodeInfoCompat.wrap(row).stateDescription?.toString()
        }
        onShelf(false, updateNotice = notice, onSettings = { opened.set(true) }) {
            for (layout in listOf("三列漫画墙", "双列大图", "列表")) {
                await(layout)
                val before = Rect().also(await("细雨")::getBoundsInScreen)
                update(available)
                assertNull(find(available))
                assertEquals(layout, before, Rect().also(await("细雨")::getBoundsInScreen))
                if (layout != "列表") {
                    update(null)
                    tap(layout)
                }
            }
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            assertEquals("有新版本", settingsState())
            assertNull(find(available))
            click("设置")
            awaitHidden("设置")
            assertTrue(opened.get())
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            assertEquals("有新版本", settingsState())
            update(null)
            assertNull(settingsState())
        }
    }

    @Test fun phoneDetailsRetryWithoutChangingShelfLayout() = onShelf(false) { desktop ->
        tap("三列漫画墙")
        tap("双列大图")
        await("25 页")
        desktop.unavailable = true
        tap("春夏秋冬")
        await("这张卡片已失效，请返回书架刷新")
        desktop.unavailable = false
        tap("刷新")
        await("系列详情")
        await("共 2 章")
        await("开始阅读")
        tap("返回")
        await("列表")
        tap("新雪")
        await("单本详情")
        await("作品资料")
        tap("返回")
        await("列表")
    }

    @Test fun onlyVisibleListRowsNeedDetailsAndAnOfflineRefreshUsesTheCache() {
        onShelf(false, extraBooks = 50) { desktop ->
            tap("三列漫画墙")
            tap("双列大图")
            await("25 页")
            ui.waitForIdle(350, 5000)
            val start = desktop.requests.toList()
            swipe(.6f, .86f, .6f, .25f) {
                ui.waitForIdle(350, 5000)
                assertEquals(start, desktop.requests.toList())
            }
            swipe(.6f, .25f, .6f, .86f) { ui.waitForIdle(350, 5000) }
            await("25 页")
            assertFalse("book:1" in desktop.requests)
            assertFalse("book:t49" in desktop.requests)
            assertEquals(1, desktop.requests.count { it == "series:2" })
            desktop.offline = true
            tap("刷新")
            await("电脑离线 · 请刷新重试")
            tap("列表")
            tap("三列漫画墙")
            tap("双列大图")
            await("25 页")
            assertEquals(1, desktop.requests.count { it == "series:2" })
        }
    }

    @Test fun listShowsPagesAndCountsSeriesMembersIncludingCombinedAndSpecialChapters() {
        onShelf(false) { desktop ->
            tap("三列漫画墙")
            tap("双列大图")
            await("列表")
            await("2 章")
            await("25 页")
            await("12 页")
            await("— 页")
            assertNull(find("1 章"))
            desktop.partial = true
            tap("刷新")
            await("≥ 12 页")
            assertNull(find("25 页"))
        }
    }

    @Test fun pullRefreshesEveryPhoneLayoutAndTheEmptyShelf() {
        onShelf(false) { desktop ->
            for ((layout, title) in listOf("三列漫画墙" to "甲", "双列大图" to "乙", "列表" to "丙")) {
                await(layout)
                desktop.title = title
                swipe(.16f, .3f, .2f, .9f)
                await(title)
                tap(layout)
            }
            desktop.title = "empty"
            tap("刷新")
            await("书库暂无漫画")
            desktop.title = "雪"
            swipe(.5f, .3f, .5f, .88f)
            await("雪")
        }
    }

    @Test fun pendingBooksRemainInUpdatesWithoutAPendingCategory() {
        for (tv in listOf(false, true)) onShelf(tv) { desktop ->
            if (tv) {
                desktop.title = "晴天"
                assertTrue(await("刷新").performAction(AccessibilityNodeInfo.ACTION_CLICK))
                await("晴天")
            }
            assertNull(find("待整理"))
            assertTrue(await("打开分类").performAction(AccessibilityNodeInfo.ACTION_CLICK))
            await("A组")
            assertNull(find("待整理"))
        }
    }
}
