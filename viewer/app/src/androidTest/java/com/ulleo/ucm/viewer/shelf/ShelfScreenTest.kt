package com.ulleo.ucm.viewer.shelf

import android.accessibilityservice.AccessibilityServiceInfo
import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Rect
import android.os.Bundle
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import android.view.accessibility.AccessibilityWindowInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.requiredHeight
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.State
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.core.view.accessibility.AccessibilityNodeInfoCompat
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.sync.EhBook
import com.ulleo.ucm.viewer.sync.EhSync
import com.ulleo.ucm.viewer.sync.LocalSyncEntry
import com.ulleo.ucm.viewer.sync.SyncEntry
import com.ulleo.ucm.viewer.sync.SyncPhase
import com.ulleo.ucm.viewer.sync.SyncState
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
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

    private class Desktop(override val cacheDir: File, extraBooks: Int, extraGroups: List<Group>) : ViewerRemote {
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "epoch", false)
        @Volatile var title = "细雨"
        @Volatile var promote: CompletableDeferred<String>? = null
        @Volatile var partial = false
        @Volatile var offline = false
        @Volatile var unavailable = false
        @Volatile var searchTag: Pair<String, String>? = null
        @Volatile var catalog = JSONObject()
        val catalogRequests = CopyOnWriteArrayList<String>()
        val requests = CopyOnWriteArrayList<String>()
        private fun book(id: String, chapter: String = "") =
            Member(id, "path-$id", chapter = chapter, status = "packed", readable = true)
        private val books = listOf(
            Card("series:2", "春夏秋冬", listOf(book("2", "2-3"), book("3", "9").copy(special = true)), "2"),
            Card("book:4", "新雪", listOf(book("4"))),
        ) + List(extraBooks) { Card("book:t$it", "卷$it", listOf(book("t$it"))) }
        private val groups = listOf(
            Group("pending", "待整理", "pending"),
            Group("folder:0", "A组", "folder", ShelfTag("group", "A组")),
            Group("folder:1", "青山", "folder", ShelfTag("artist", "hill", "青山")),
            Group("multiple", "多作者", "multiple"),
        ) + extraGroups
        override suspend fun post(path: String, body: String): String {
            if (path == "tags") {
                val tag = when (JSONObject(body).getString("query")) {
                    "甲" -> ShelfTag("artist", "alpha", "甲")
                    else -> ShelfTag("group", "spring", "春天")
                }
                return """{"tags":[${Json.encodeToString(tag)}]}"""
            }
            if (path == "detail") {
                if (unavailable) throw ViewerFailure("gone", "不可读")
                val request = JSONObject(body)
                val id = request.getString("cardId")
                requests.add(id)
                val card = JSONObject(Json.encodeToString(books.single { it.cardId == id }))
                val members = card.getJSONArray("members")
                for (i in 0 until members.length()) members.getJSONObject(i).put("pageCount", 12 + i)
                if (request.getString("operation") == "metadata") members.getJSONObject(0).put("notes", "合成资料")
                if (partial && members.length() > 1) members.getJSONObject(1).remove("pageCount")
                return """{"version":"v-$partial","unchanged":false,"card":$card}"""
            }
            check(path == "catalog")
            catalogRequests.add(body)
            if (offline) throw ViewerFailure("offline", "电脑离线")
            val promoted = promote?.await()
            catalog = JSONObject(body)
            searchTag = catalog.optJSONObject("tag")?.let { it.getString("namespace") to it.getString("name") }
            val cards = if (title == "empty") emptyList() else
                listOf(Card("book:1", title, listOf(Member("1", status = "pending")), groupIds = listOf("pending"))) + books
            return """{"library":${Json.encodeToString(library)},"version":"$title","snapshotId":"s1",
                "unchanged":false,"cursor":"","scan":0,"removed":[],
                "groups":${Json.encodeToString(groups)},
                "cards":${Json.encodeToString(cards.sortedByDescending { it.cardId == promoted })}}"""
        }
        override suspend fun fetch(path: String, body: String): ViewerBytes = error("不请求图像")
    }

    private fun onShelf(
        tv: Boolean, extraBooks: Int = 0, updateNotice: State<String?>? = null, tags: List<ShelfTag> = emptyList(),
        extraGroups: List<Group> = emptyList(), onSettings: () -> Unit = {}, pinned: Boolean = false,
        sync: SyncEntry? = null, height: State<Int>? = null,
        verify: (Desktop) -> Unit,
    ) {
        val context = test.targetContext
        val desktop = Desktop(kotlin.io.path.createTempDirectory(context.cacheDir.toPath()).toFile(), extraBooks, extraGroups)
        if (tags.isNotEmpty()) {
            prefs.edit().putString("tag-favorites-" + desktop.shelfId(), protocol.encodeToString(tags)).apply()
            if (pinned) prefs.edit().putString("pins-" + desktop.shelfId(),
                protocol.encodeToString(tags.map { it.key }.toSet())).apply()
        }
        val intent = Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        val sandbox = object : ContextWrapper(activity) {
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        val nightMode = mutableStateOf(false)
        try {
            test.runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalContext provides sandbox, LocalSyncEntry provides sync) {
                        ViewerTheme(tv, nightMode.value) {
                            val bounds = if (height == null) Modifier else Modifier.systemBarsPadding()
                                .requiredHeight(height.value.dp).consumeWindowInsets(WindowInsets.ime)
                            Box(bounds) {
                                ShelfScreen(desktop, tv, onSettings, updateNotice?.value,
                                    toggleNightMode = { nightMode.value = !nightMode.value })
                            }
                        }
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

    private fun chooseLayout(current: String, choice: String) {
        tap(current)
        await("每行漫画")
        click(choice)
        awaitHidden("每行漫画")
        ui.waitForIdle(300, 3000)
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

    private fun swipeToFavorites() {
        swipe(.86f, .42f, .22f, .43f) { await("收藏标签") }
        ui.waitForIdle(450, 3000)
        await("收藏标签")
    }

    @Test fun searchFiltersFoldersAndBothDrawersShareOneFavorite() {
        fun order(first: String, second: String) {
            fun y(name: String) = Rect().also { await(name).getBoundsInScreen(it) }.centerY()
            assertTrue(y("最近阅读") < y(first))
            assertTrue(y(first) < y(second))
        }
        onShelf(false) {
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            order("A组", "青山")
            await("多作者")
            assertNull(find("收藏多作者"))
            openGroupSearch()
            await("A组")
            assertNull(find("最近更新"))
            assertNull(find("最近阅读"))
            assertNull(find("随便看看"))
            searchGroups("a")
            await("A组")
            awaitHidden("青山")
            click("清空搜索")
            searchGroups("hill")
            click("收藏青山")
            click("添加收藏")
            await("取消收藏青山")
            tap("关闭分组搜索")
            await("设置")
            await("取消收藏青山")
            order("A组", "青山")
            click("关闭侧栏")
            await("打开分类")
            swipeToFavorites()
            await("青山")
            await("作者")
            click("管理")
            click("固定到左侧青山")
            await("取消固定青山")
        }
        onShelf(false) {
            click("打开分类")
            await("固定标签")
            openGroupSearch()
            await("固定标签")
            click("青山")
            await("取消收藏标签青山")
            swipeToFavorites()
            click("管理")
            click("取消固定青山")
            await("固定到左侧青山")
        }
        onShelf(false) {
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            order("A组", "青山")
            click("取消收藏青山")
            await("取消收藏「作者 · 青山（hill）」？")
            click("保留")
            await("取消收藏青山")
            order("A组", "青山")
            click("取消收藏青山")
            await("取消收藏「作者 · 青山（hill）」？")
            click("取消收藏")
            await("收藏青山")
            order("A组", "青山")
        }
    }

    @Test fun phoneScrollsGroupsWithoutMovingShortcutsHeadingOrSettings() {
        val groups = List(60) { Group("extra:$it", "合成组$it", "folder") }
        onShelf(false, tags = listOf(ShelfTag("group", "spring", "春天")), extraGroups = groups) {
            swipeToFavorites()
            click("管理")
            click("固定到左侧春天")
            await("取消固定春天")
            click("关闭侧栏")
            await("打开分类")
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            fun bounds(name: String) = Rect().also(await(name)::getBoundsInScreen)
            val fixed = listOf("最近更新", "最近阅读", "随便看看", "固定标签", "春天", "书库分组", "搜索分组", "设置")
            val before = fixed.associateWith(::bounds)
            val first = bounds("A组")
            val x = first.centerX()
            val y = first.centerY()
            val start = y + (before.getValue("设置").top - y) * 4 / 5
            input("swipe $x $start $x $y 350")
            ui.waitForIdle(450, 3000)
            awaitHidden("A组")
            for (name in fixed) assertEquals(name, before.getValue(name), bounds(name))
            val selected = groups.first { find(it.name) != null }.name
            click(selected)
            awaitHidden("书库分组")
            await(selected)
            await("这个分组还没有漫画")
        }
    }

    @Test fun phoneSyncDoesNotHideDrawerGroups() {
        val groups = List(60) { Group("extra:$it", "合成组$it", "folder") }
        val height = mutableStateOf(600)
        val state = MutableStateFlow(SyncState())
        val opened = AtomicBoolean()
        val settings = AtomicBoolean()
        val entry = SyncEntry(EhSync.get(test.targetContext), state, {}) { opened.set(true) }
        val idle = SyncState(available = true)
        val sending = idle.copy(phase = SyncPhase.Sending, books = listOf(EhBook("1")))
        val paused = sending.copy(phase = SyncPhase.Paused)
        val density = test.targetContext.resources.displayMetrics.density
        fun control(name: String) = generateSequence(await(name)) { it.parent }.first { it.isClickable || !it.isEnabled }
        fun bounds(name: String) = Rect().also(control(name)::getBoundsInScreen)
        fun show() {
            tap("打开分类")
            await("设置")
            ui.waitForIdle(350, 3000)
        }
        onShelf(false, tags = listOf(ShelfTag("group", "spring", "春天")), pinned = true,
            extraGroups = groups, onSettings = { settings.set(true) }, sync = entry, height = height) {
            show()
            for (dp in listOf(600, 360, 320, 280, 260)) {
                test.runOnMainSync { height.value = dp }
                for (value in listOf(SyncState(), idle, sending, paused)) {
                    state.value = value
                    ui.waitForIdle(220, 3000)
                    val sync = bounds("EhViewer 同步")
                    assertEquals(value.available, control("EhViewer 同步").isEnabled)
                    assertTrue("$dp dp 同步入口 $sync", sync.height() >= (48 * density).toInt())
                    val first = bounds("A组")
                    assertTrue("$dp dp ${value.phase} 首行 $first", first.height() >= (40 * density).toInt())
                    assertFalse(Rect.intersects(first, sync))
                    assertFalse(Rect.intersects(sync, bounds("设置")))
                    assertFalse(Rect.intersects(sync, bounds("切换到夜间模式")))
                    if (dp == 600) {
                        await("春天")
                        assertTrue(sync.bottom <= bounds("设置").top)
                    } else await("固定标签")
                }
            }
            tap("切换到夜间模式")
            await("切换到日间模式")
            tap("固定标签")
            tap("春天")
            await("取消收藏标签春天")
            show()
            val first = bounds("A组")
            val bottom = bounds("设置")
            // Start inside the small list viewport, then drag past its top.
            for (i in 1..6) {
                input("swipe ${first.centerX()} ${first.centerY()} ${first.centerX()} 0 85")
                ui.waitForIdle(350, 4000)
                if (find(groups.last().name) != null) break
            }
            assertEquals(bottom, bounds("设置"))
            tap(groups.last().name)
            await("这个分组还没有漫画")
            await(groups.last().name)
            show()
            tap("设置")
            await("打开分类")
            assertTrue(settings.get())
            show()
            tap("EhViewer 同步")
            await("打开分类")
            assertTrue(opened.getAndSet(false))
            tap("已暂停 · 已成功 0 本")
            assertTrue(opened.getAndSet(false))
            state.value = sending
            tap("同步中 · 已处理 0/1 本")
            assertTrue(opened.get())
        }
    }

    @Test fun randomOpensReadableDetailsOutsideAnEmptyCategoryAndBackRestoresIt() {
        for (tv in listOf(false, true)) onShelf(tv) { desktop ->
            val before = desktop.catalogRequests.size
            click("打开分类")
            click("最近阅读")
            await("本机还没有阅读记录")
            ui.waitForIdle(450, 3000)
            click("打开分类")
            click("随便看看")
            await("开始阅读")
            assertTrue(desktop.requests.single() in setOf("series:2", "book:4"))
            input("keyevent KEYCODE_BACK")
            await("本机还没有阅读记录")
            assertEquals(before, desktop.catalogRequests.size)
        }
    }

    private fun focused(name: String): Boolean {
        val deadline = SystemClock.uptimeMillis() + 3000
        // The label can already be present one frame before focus returns.
        do {
            if (generateSequence(find(name)) { it.parent }.any { it.isFocused }) return true
            SystemClock.sleep(50)
        } while (SystemClock.uptimeMillis() < deadline)
        return false
    }

    @Test fun tvOpensCategoriesWithoutEditingAndReturnsToTheCard() = onShelf(true) {
        fun card() = Rect().also { bounds ->
            generateSequence(await("细雨")) { it.parent }.first { it.isClickable }.getBoundsInScreen(bounds)
        }
        val full = card()
        repeat(3) {
            input("keyevent --longpress KEYCODE_DPAD_LEFT")
            await("设置")
            ui.waitForIdle(300, 3000)
            assertTrue("打开分类应停在当前分组", focused("最近更新"))
            assertNull(find("搜索分组"))
            assertNull(find("A组"))
            val narrow = card()
            assertTrue("菜单旁应保留缩窄的书架 $full → $narrow", narrow.left > full.left && narrow.width() < full.width())
            input("keyevent KEYCODE_DPAD_RIGHT")
            ui.waitForIdle(300, 3000)
            assertTrue("关闭分类应回到原卡片", focused("细雨"))
            assertEquals(full, card())
        }
    }

    @Test fun tvReturnsToTheLastRowAfterTheNarrowShelfFitsMoreRows() =
        onShelf(true, extraBooks = 18) { desktop ->
            // The last row starts at index 18 with both three and six columns.
            repeat(6) {
                input("keyevent KEYCODE_DPAD_DOWN")
                ui.waitForIdle(180, 2000)
            }
            assertTrue("应先到末行", focused("卷15"))
            input("keyevent KEYCODE_DPAD_LEFT")
            await("设置")
            assertTrue(focused("最近更新"))
            ui.waitForIdle(300, 3000)
            input("keyevent KEYCODE_BACK")
            awaitHidden("设置")
            assertTrue("收起后应回到末行原卡", focused("卷15"))
            input("keyevent KEYCODE_DPAD_CENTER")
            await("单本详情")
            assertEquals("book:t15", desktop.requests.last())
        }

    @Test fun tvFollowsTheFocusedCardWhenRefreshMovesItToTheTop() {
        for (late in listOf(false, true)) onShelf(true, extraBooks = 18) { desktop ->
            repeat(6) {
                input("keyevent KEYCODE_DPAD_DOWN")
                ui.waitForIdle(180, 2000)
            }
            assertTrue(focused("卷15"))
            input("keyevent KEYCODE_DPAD_LEFT")
            assertTrue(focused("最近更新"))
            input("keyevent KEYCODE_DPAD_LEFT")
            input("keyevent KEYCODE_DPAD_RIGHT")
            assertTrue(focused("刷新"))
            val promote = CompletableDeferred<String>()
            desktop.promote = promote
            desktop.title = "晴天"
            if (!late) promote.complete("book:t15")
            input("keyevent KEYCODE_DPAD_CENTER")
            ui.waitForIdle(450, 5000)
            assertTrue(focused("刷新"))
            input("keyevent KEYCODE_BACK")
            awaitHidden("设置")
            if (late) {
                assertTrue(focused("卷15"))
                promote.complete("book:t15")
            }
            await("晴天")
            assertTrue("刷新后应跟随移到首屏的原卡片", focused("卷15"))
            input("keyevent KEYCODE_DPAD_CENTER")
            await("单本详情")
            assertEquals("book:t15", desktop.requests.last())
        }
    }

    @Test fun tvCanReachSettingsWithoutTraversingTheGroups() {
        val opened = AtomicBoolean()
        val groups = List(100) { Group("extra:$it", "合成组$it", "folder") }
        onShelf(true, extraGroups = groups, onSettings = { opened.set(true) }) {
            input("keyevent KEYCODE_DPAD_LEFT")
            await("设置")
            ui.waitForIdle(300, 3000)
            input("keyevent KEYCODE_DPAD_LEFT")
            assertTrue("在菜单左边界按左应直达设置", focused("设置"))
            input("keyevent KEYCODE_DPAD_CENTER")
            ui.waitForIdle(300, 3000)
            assertTrue(opened.get())
        }
    }

    @Test fun tvCanReachSettingsFromAnOffscreenPinnedTag() {
        val tags = List(30) { ShelfTag("artist", "tag$it") } + ShelfTag("group", "spring", "春天")
        onShelf(true, tags = tags, pinned = true) {
            click("搜索作品名或标签")
            typeInSearch("spr")
            click("group:spring")
            await("取消收藏标签春天")
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_MENU")
            await("设置")
            assertTrue("当前固定标签必须进入视口并获得焦点", focused("春天"))
            input("keyevent KEYCODE_DPAD_LEFT")
            assertTrue(focused("设置"))
        }
    }

    @Test fun tvGroupSearchOnlyEditsOnConfirmAndDownReturnsToResults() = onShelf(true) {
        input("keyevent KEYCODE_DPAD_LEFT")
        await("设置")
        ui.waitForIdle(300, 3000)
        repeat(3) { input("keyevent KEYCODE_DPAD_DOWN") }
        assertTrue(focused("书库分组"))
        input("keyevent KEYCODE_DPAD_RIGHT")
        await("搜索分组")
        ui.waitForIdle(350, 3000)
        assertTrue(focused("搜索分组"))
        assertNull(groupSearchEditor())
        input("keyevent KEYCODE_DPAD_CENTER")
        ui.waitForIdle(300, 3000)
        searchGroups("A")
        await("A组")
        input("keyevent KEYCODE_DPAD_DOWN")
        ui.waitForIdle(350, 3000)
        assertTrue("离开输入框应定位到组名", focused("A组"))
        input("keyevent KEYCODE_DPAD_CENTER")
        await("这个分组还没有漫画")
    }

    @Test fun tvDefaultsToKeepingTheFavoriteAndBackReturnsToTheMenu() {
        onShelf(true) {
            click("打开分类")
            await("设置")
            assertNull(find("搜索分组"))
            click("书库分组")
            assertNull(groupSearchEditor())
            assertNull(find("切换到夜间模式"))
            assertNull(find("切换到日间模式"))
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_DPAD_DOWN")
            input("keyevent KEYCODE_DPAD_LEFT")
            assertTrue(focused("收藏A组"))
            input("keyevent KEYCODE_DPAD_CENTER")
            click("添加收藏")
            ui.waitForIdle(350, 3000)
            for (key in listOf("KEYCODE_DPAD_CENTER", "KEYCODE_BACK")) {
                input("keyevent KEYCODE_DPAD_CENTER")
                await("取消收藏「社团 · A组」？")
                ui.waitForIdle(350, 3000)
                input("keyevent $key")
                ui.waitForIdle(350, 3000)
                input("keyevent KEYCODE_DPAD_RIGHT")
                input("keyevent KEYCODE_DPAD_LEFT")
                assertTrue(focused("取消收藏A组"))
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

    @Test fun rightDrawerReordersAndConfirmsRemovalWithoutChangingCategories() {
        val author = ShelfTag("artist", "summer", "夏日")
        val group = ShelfTag("group", "spring", "春天")
        fun top(name: String) = Rect().also(await(name)::getBoundsInScreen).top
        onShelf(false, tags = listOf(author, group)) {
            swipeToFavorites()
            assertTrue(top("夏日") < top("春天"))
            assertNull(find("搜索分组"))
            click("管理")
            click("上移春天")
            // Accessibility can report idle while both rows still have the
            // same screen coordinate. Wait for the reordered layout itself.
            val deadline = SystemClock.uptimeMillis() + 3000
            while (top("春天") >= top("夏日") && SystemClock.uptimeMillis() < deadline) SystemClock.sleep(50)
            assertTrue(top("春天") < top("夏日"))
            click("移除夏日")
            await("取消收藏「作者 · 夏日（summer）」？")
            click("保留")
            await("移除夏日")
            input("keyevent KEYCODE_BACK")
            await("管理")
            ui.waitForIdle(350, 3000)
            swipe(.12f, .54f, .96f, .54f)
            awaitHidden("收藏标签")
            assertNull(find("搜索分组"))
        }
        onShelf(false) { desktop ->
            swipeToFavorites()
            assertTrue(top("春天") < top("夏日"))
            click("管理")
            click("移除夏日")
            click("取消收藏")
            awaitHidden("移除夏日")
            click("完成")
            await("管理")
            click("春天")
            await("取消收藏标签春天")
            ui.waitForIdle(450, 3000)
            assertEquals(group.namespace to group.name, desktop.searchTag)
            swipeToFavorites()
            assertNull(find("夏日"))
        }
    }

    private fun typeInSearch(text: String) {
        val deadline = SystemClock.uptimeMillis() + 5000
        // The TV toolbar and the dialog editor use the same placeholder.
        fun editor() = generateSequence(find("搜索作品名或标签")) { it.parent }.firstOrNull { it.isEditable }
        while (editor() == null && SystemClock.uptimeMillis() < deadline) SystemClock.sleep(50)
        val field = checkNotNull(editor())
        val value = Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text) }
        assertTrue(field.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, value))
    }

    @Test fun composingTagsWithTextKeepsIndividualFavoritesSeparate() = onShelf(false) { desktop ->
        click("最近更新")
        typeInSearch("甲")
        await("artist:alpha")
        await("作者 · 甲")
        click("加入筛选作者 · 甲")
        typeInSearch("spr")
        await("group:spring")
        await("社团 · 春天")
        click("加入筛选社团 · 春天")
        await("搜索包含全部 2 个标签的作品")
        typeInSearch("雪")
        click("在已选标签中搜索「雪」")
        await("雪 · 甲 · 春天")
        ui.waitForIdle(350, 4000)
        assertEquals("雪", desktop.catalog.getString("query"))
        assertEquals(2, desktop.catalog.getJSONArray("tags").length())
        assertNull(find("收藏标签甲"))
        click("雪 · 甲 · 春天")
        click("清空搜索")
        click("移除筛选社团 · 春天")
        click("搜索包含全部 1 个标签的作品")
        await("收藏标签甲")
    }

    private fun withKeyboard(verify: ((Boolean) -> Unit) -> Unit) {
        val info = ui.serviceInfo
        val previous = info.flags
        fun keyboard() = ui.windows.any { it.type == AccessibilityWindowInfo.TYPE_INPUT_METHOD }
        fun expectKeyboard(visible: Boolean) {
            val deadline = SystemClock.uptimeMillis() + 3000
            while (keyboard() != visible && SystemClock.uptimeMillis() < deadline) SystemClock.sleep(60)
            assertEquals("输入法状态", visible, keyboard())
        }
        try {
            info.flags = previous or AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS
            ui.serviceInfo = info
            verify(::expectKeyboard)
        } finally {
            info.flags = previous
            ui.serviceInfo = info
        }
    }

    @Test fun tvCanDismissTheKeyboardAndKeepSearchOpen() = onShelf(true) {
        withKeyboard { expectKeyboard ->
            click("搜索作品名或标签")
            ui.waitForIdle(350, 3000)
            tap("搜索作品名或标签")
            expectKeyboard(true)
            input("keyevent KEYCODE_ENTER")
            expectKeyboard(false)
            ui.waitForIdle(300, 3000)
            assertTrue(generateSequence(await("退出搜索")) { it.parent }.first { it.isClickable }.isFocused)
            input("keyevent KEYCODE_BACK")
            ui.waitForIdle(300, 3000)
            expectKeyboard(false)
            awaitHidden("退出搜索")
            await("未入库")
        }
    }

    @Test fun tvBackHidesTheKeyboardWithoutDiscardingEitherQuery() = onShelf(true) {
        withKeyboard { expectKeyboard ->
            click("搜索作品名或标签")
            typeInSearch("spr")
            await("group:spring")
            expectKeyboard(true)
            input("keyevent KEYCODE_BACK")
            expectKeyboard(false)
            await("group:spring")
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_BACK")
            awaitHidden("退出搜索")
            input("keyevent KEYCODE_MENU")
            click("书库分组")
            click("搜索分组")
            expectKeyboard(true)
            searchGroups("A")
            input("keyevent KEYCODE_BACK")
            expectKeyboard(false)
            await("A组")
            assertNull(find("青山"))
            input("keyevent KEYCODE_DPAD_DOWN")
            ui.waitForIdle(300, 3000)
            assertTrue(focused("A组"))
            input("keyevent KEYCODE_DPAD_LEFT")
            assertTrue(focused("收藏A组"))
            input("keyevent KEYCODE_BACK")
            ui.waitForIdle(300, 3000)
            assertTrue(focused("书库分组"))
        }
    }

    @Test fun tvRefreshesTheShelfWithoutLeavingTheFooter() = onShelf(true) { desktop ->
        input("keyevent KEYCODE_DPAD_LEFT")
        await("设置")
        ui.waitForIdle(300, 3000)
        input("keyevent KEYCODE_DPAD_LEFT")
        input("keyevent KEYCODE_DPAD_RIGHT")
        assertTrue(focused("刷新"))
        desktop.title = "晴天"
        input("keyevent KEYCODE_DPAD_CENTER")
        await("晴天")
        assertTrue(focused("刷新"))
        input("keyevent KEYCODE_BACK")
        awaitHidden("设置")
        ui.waitForIdle(300, 3000)
        assertTrue(focused("晴天"))
    }

    @Test fun televisionCanChooseACompleteSuggestionWithTheDpad() = onShelf(true) { desktop ->
        click("搜索作品名或标签")
        typeInSearch("spr")
        await("group:spring")
        ui.waitForIdle(350, 3000)
        repeat(2) { input("keyevent KEYCODE_DPAD_DOWN") }
        input("keyevent KEYCODE_DPAD_CENTER")
        await("收藏标签春天")
        ui.waitForIdle(350, 3000)
        assertEquals("group" to "spring", desktop.searchTag)
    }

    @Test fun changingFromATagSearchToAFolderUsesTheExistingCatalog() {
        onShelf(false, tags = listOf(ShelfTag("group", "spring", "春天"))) { desktop ->
            val before = desktop.catalogRequests.size
            swipeToFavorites()
            click("春天")
            await("取消收藏标签春天")
            ui.waitForIdle(450, 3000)
            assertEquals(before + 1, desktop.catalogRequests.size)
            click("打开分类")
            click("A组")
            await("这个分组还没有漫画")
            ui.waitForIdle(450, 3000)
            assertEquals(before + 1, desktop.catalogRequests.size)
        }
    }

    @Test fun televisionReturnsFromFavoriteSearchToLastFocusedCard() {
        onShelf(true, tags = listOf(ShelfTag("artist", "snow", "雪"))) { desktop ->
            repeat(2) { input("keyevent KEYCODE_DPAD_RIGHT") }
            input("keyevent KEYCODE_MENU")
            click("收藏标签")
            await("管理")
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_DPAD_CENTER")
            await("取消收藏标签雪")
            ui.waitForIdle(350, 3000)
            assertEquals("artist" to "snow", desktop.searchTag)
            input("keyevent KEYCODE_BACK")
            await("最近更新")
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_DPAD_CENTER")
            await("单本详情")
            assertEquals("book:4", desktop.requests.last())
        }
    }

    @Test fun tvReturnsFromFavoritesToMenuAndKeepsTheFavoriteByDefault() {
        onShelf(true, tags = listOf(ShelfTag("cosplayer", "winter", "冬日"))) {
            input("keyevent KEYCODE_DPAD_LEFT")
            assertTrue(focused("最近更新"))
            repeat(4) { input("keyevent KEYCODE_DPAD_DOWN") }
            assertTrue(focused("收藏标签"))
            input("keyevent KEYCODE_DPAD_RIGHT")
            await("冬日")
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_DPAD_LEFT")
            awaitHidden("管理")
            ui.waitForIdle(300, 3000)
            assertTrue(focused("收藏标签"))
            input("keyevent KEYCODE_DPAD_CENTER")
            click("管理")
            click("移除冬日")
            await("取消收藏「Coser · 冬日（winter）」？")
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_DPAD_CENTER")
            await("移除冬日")
            click("移除冬日")
            click("取消收藏")
            awaitHidden("移除冬日")
            ui.waitForIdle(350, 3000)
            input("keyevent KEYCODE_DPAD_CENTER")
            await("管理")
        }
    }

    @Test fun onlyPhoneHidesTheBarOnScrollAndAReverseDragShowsItMidway() {
        for (tv in listOf(false, true)) onShelf(tv, extraBooks = 90) {
            fun middle(name: String) = Rect().also(await(name)::getBoundsInScreen).centerY()
            val menu = middle("打开分类")
            assertNull(find("打开收藏标签"))
            assertNull(find("刷新"))
            if (!tv) assertTrue(kotlin.math.abs(menu - middle("三列漫画墙")) < 8)
            assertTrue(kotlin.math.abs(middle("搜索") - menu) < 8)
            swipe(.55f, .82f, .55f, .18f) {
                if (tv) await("打开分类") else awaitHidden("打开分类")
                ui.waitForIdle(350, 4000)
            }
            ui.waitForIdle(350, 4000)
            if (!tv) {
                val book = (0 until 90).map { "卷$it" }.first { find(it) != null }
                val before = middle(book)
                click(book)
                await("开始阅读")
                input("keyevent KEYCODE_BACK")
                await(book)
                ui.waitForIdle(350, 4000)
                assertNull(find("打开分类"))
                assertEquals(before, middle(book))
            }
            swipe(.5f, .4f, .5f, .54f) {
                await("最近更新")
                await("打开分类")
            }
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
        assertNull(find("刷新"))
        target("三列漫画墙")
        tap("打开分类")
        ui.waitForIdle(450, 3000)
        target("收藏A组")
        val settings = target("设置")
        val night = target("切换到夜间模式")
        assertTrue(settings.right <= night.left)
        assertTrue(kotlin.math.abs(settings.centerY() - night.centerY()) <= 1)
        val heading = Rect().also(await("书库分组")::getBoundsInScreen)
        val search = target("搜索分组")
        assertTrue(heading.right <= search.left && heading.centerY() in search.top until search.bottom)
        assertNull(groupSearchEditor())
        openGroupSearch()
        searchGroups("a")
        click("A组")
        awaitHidden("关闭分组搜索")
        await("打开分类")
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

    private fun groupSearchEditor() = generateSequence(await("搜索分组")) { it.parent }.firstOrNull { it.isEditable }

    private fun openGroupSearch() {
        click("搜索分组")
        await("关闭分组搜索")
        ui.waitForIdle(350, 3000)
        assertTrue(groupSearchEditor()?.isFocused == true)
    }

    private fun searchGroups(text: String) {
        val editor = checkNotNull(groupSearchEditor())
        val query = Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text) }
        assertTrue(editor.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, query))
        await("清空搜索")
    }

    @Test fun phoneNightModeKeepsTheDrawerOpenAndDismissingGroupSearchRestoresIt() = onShelf(false) {
        tap("打开分类")
        ui.waitForIdle(450, 3000)
        click("切换到夜间模式")
        await("切换到日间模式")
        openGroupSearch()
        searchGroups("不存在的分组")
        await("没有匹配的分组")
        assertNull(find("A组"))
        click("关闭分组搜索")
        await("A组")
        click("切换到日间模式")
        await("切换到夜间模式")
        openGroupSearch()
        await("A组")
        assertNull(find("清空搜索"))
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
                if (layout == "列表") break
                update(null)
                chooseLayout(layout, if (layout == "三列漫画墙") "2 列 · 大图" else "1 列 · 列表")
            }
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            assertEquals("有新版本", settingsState())
            assertNull(find(available))
            tap("切换到夜间模式")
            await("切换到日间模式")
            assertFalse(opened.get())
            assertEquals("有新版本", settingsState())
            click("设置")
            awaitHidden("设置")
            assertTrue(opened.get())
            tap("打开分类")
            ui.waitForIdle(450, 3000)
            assertEquals("有新版本", settingsState())
            update(null)
            val deadline = SystemClock.uptimeMillis() + 3000
            while (settingsState() != null && SystemClock.uptimeMillis() < deadline) SystemClock.sleep(50)
            assertNull(settingsState())
        }
    }

    @Test fun columnChoicePersistsSeparatelyAndTvReturnsFocusWhenChoosingOrCancelling() {
        onShelf(false) {
            chooseLayout("三列漫画墙", "2 列 · 大图")
            await("双列大图")
        }
        onShelf(true, extraBooks = 9) {
            click("书架排版")
            await("每行漫画")
            assertTrue(focused(if (find("自动（6 列）") == null) "自动（3 列）" else "自动（6 列）"))
            input("keyevent KEYCODE_DPAD_DOWN")
            assertTrue(focused("3 列"))
            input("keyevent KEYCODE_DPAD_CENTER")
            awaitHidden("每行漫画")
            assertTrue(focused("书架排版"))
            fun bounds(title: String): Rect {
                val card = generateSequence(await(title)) { it.parent }.first { it.isClickable }
                return Rect().also(card::getBoundsInScreen)
            }
            val row = listOf("细雨", "春夏秋冬", "新雪").map(::bounds)
            assertTrue(row.zipWithNext().all { (left, right) -> left.right < right.left && left.top == right.top })
            // The second row can be below the fold on a short TV.
            if (find("卷0") != null) assertTrue(bounds("卷0").top >= row.first().bottom)
        }
        onShelf(false) { await("双列大图") }
        onShelf(true) {
            click("书架排版")
            await("每行漫画")
            assertTrue(focused("3 列"))
            input("keyevent KEYCODE_DPAD_UP")
            input("keyevent KEYCODE_BACK")
            awaitHidden("每行漫画")
            assertTrue(focused("书架排版"))
            assertEquals(3, prefs.getInt("tv-layout", 0))
        }
    }

    @Test fun televisionShelfMovesVerticallyWithinTheChosenColumn() {
        prefs.edit().putInt("tv-layout", 3).apply()
        onShelf(true, extraBooks = 9) {
            assertTrue(focused("细雨"))
            input("keyevent KEYCODE_DPAD_RIGHT")
            assertTrue(focused("春夏秋冬"))
            input("keyevent KEYCODE_DPAD_DOWN")
            assertTrue(focused("卷1"))
            input("keyevent KEYCODE_DPAD_RIGHT")
            assertTrue(focused("卷2"))
            input("keyevent KEYCODE_DPAD_UP")
            assertTrue(focused("新雪"))
        }
    }

    @Test fun phoneDetailsRetryWithoutChangingShelfLayout() = onShelf(false) { desktop ->
        chooseLayout("三列漫画墙", "1 列 · 列表")
        await("25 页")
        desktop.unavailable = true
        tap("春夏秋冬")
        await("这张卡片已失效，请返回书架刷新")
        desktop.unavailable = false
        tap("刷新")
        await("共 2 章")
        await("开始阅读")
        input("keyevent KEYCODE_BACK")
        await("列表")
        tap("新雪")
        await("开始阅读")
        await("作品资料")
        await("合成资料")
        input("keyevent KEYCODE_BACK")
        await("列表")
    }

    @Test fun onlyVisibleListRowsNeedDetailsAndAnOfflineRefreshUsesTheCache() {
        onShelf(false, extraBooks = 50) { desktop ->
            chooseLayout("三列漫画墙", "1 列 · 列表")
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
            swipe(.5f, .3f, .5f, .9f)
            await("电脑离线 · 请在顶部下拉刷新")
            chooseLayout("列表", "3 列")
            chooseLayout("三列漫画墙", "1 列 · 列表")
            await("25 页")
            assertEquals(1, desktop.requests.count { it == "series:2" })
        }
    }

    @Test fun listShowsPagesAndCountsSeriesMembersIncludingCombinedAndSpecialChapters() {
        onShelf(false) { desktop ->
            chooseLayout("三列漫画墙", "1 列 · 列表")
            await("列表")
            await("2 章")
            await("25 页")
            await("12 页")
            await("— 页")
            assertNull(find("1 章"))
            desktop.partial = true
            swipe(.5f, .3f, .5f, .9f)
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
                chooseLayout(layout, when (layout) {
                    "三列漫画墙" -> "2 列 · 大图"
                    "双列大图" -> "1 列 · 列表"
                    else -> "3 列"
                })
            }
            desktop.title = "empty"
            swipe(.5f, .3f, .5f, .9f)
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
                click("打开分类")
                click("刷新")
                await("晴天")
            }
            assertNull(find("待整理"))
            if (tv) click("书库分组") else click("打开分类")
            await("A组")
            assertNull(find("待整理"))
        }
    }
}
