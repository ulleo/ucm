package com.ulleo.ucm.viewer.shelf

import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalContext
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.reader.PageSize
import com.ulleo.ucm.viewer.reader.Session
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.math.roundToInt
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class BookDetailTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val ui = test.uiAutomation
    private val author = ShelfTag("artist", "sky", "晴空 ![图](data:image/png;base64,AA==)")
    private val book = Member("a", "path-a", "山谷", readable = true, status = "packed", pageCount = 8,
        tagDetails = listOf(author), category = "画集")
    private val series = Card("series:season", "四季", listOf(
        book.copy(chapter = "2-3", subtitle = "春雨"),
        Member("b", title = "冬雪", special = true, status = "pending", reason = "尚未打包",
            tagDetails = listOf(author), notes = "冬季附录"),
    ), seriesId = "season")

    private class Desktop(override val cacheDir: File, val card: Card) : ViewerRemote {
        override val computerId = "test"
        override val library = ViewerLibrary("work", "target", "epoch", false)
        val details = CopyOnWriteArrayList<String>()
        val opens = CopyOnWriteArrayList<JSONObject>()
        var pageImage: ByteArray? = null
        override suspend fun post(path: String, body: String): String {
            if (path == "close") return "{}"
            if (path == "check") return body
            val request = JSONObject(body)
            if (path == "open") {
                opens.add(request)
                if (pageImage != null) return Json.encodeToString(Session("s", "v", 1, card.members, 2, false,
                    List(2) { PageSize(80, 120, 1) }))
                // An explicit chapter must never silently advance past an unavailable book.
                throw ViewerFailure("unavailable", "已收到开册请求")
            }
            check(path == "detail")
            details.add(request.getString("cardId"))
            return """{"version":"1","unchanged":false,"card":${Json.encodeToString(card)}}"""
        }
        override suspend fun fetch(path: String, body: String): ViewerBytes {
            check(path == "page")
            val request = JSONObject(body)
            return ViewerBytes(checkNotNull(pageImage), "v", request.getString("page"), request.getString("operation"), "image/png")
        }
    }

    private fun show(
        card: Card, tv: Boolean = false, position: DetailPosition = DetailPosition(),
        progress: ReadingProgress? = null, verify: (Desktop) -> Unit,
    ) {
        val context = test.targetContext
        val desktop = Desktop(kotlin.io.path.createTempDirectory(context.cacheDir.toPath()).toFile(), card)
        val shelf = Shelf(desktop, History())
        progress?.let(shelf.history::displayed)
        val intent = Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val activity = test.startActivitySync(intent) as MainActivity
        val sandbox = object : ContextWrapper(activity) {
            override fun getSharedPreferences(name: String, mode: Int) = test.context.getSharedPreferences("detail-test", 0)
        }
        try {
            test.runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalContext provides sandbox) {
                        ViewerTheme(tv) {
                            var tag by remember { mutableStateOf<ShelfTag?>(null) }
                            val result = tag
                            if (result != null) {
                                Text("查找 ${result.namespace}:${result.name}")
                                BackHandler { tag = null }
                            } else BookDetail(desktop, shelf, card, tv, tv, false, 0, { tag = it }, position, back = {})
                        }
                    }
                }
            }
            await(if (progress == null) "开始阅读" else "从头阅读")
            verify(desktop)
        } finally {
            test.runOnMainSync { activity.finish() }
            desktop.cacheDir.deleteRecursively()
        }
    }

    private fun find(
        name: String, node: AccessibilityNodeInfo? = ui.rootInActiveWindow, merged: Boolean = false,
    ): AccessibilityNodeInfo? {
        if (node == null || !node.refresh()) return null
        val text = node.text?.toString()
        if (text == name || node.contentDescription?.toString() == name) return node
        if (merged && node.isClickable && text?.contains(name) == true) return node
        return (0 until node.childCount).firstNotNullOfOrNull { find(name, node.getChild(it), merged) }
    }

    private fun await(name: String): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + 5000
        while (SystemClock.uptimeMillis() < deadline) {
            find(name)?.let { return it }
            SystemClock.sleep(50)
        }
        error("未显示 $name")
    }

    private fun control(name: String) = generateSequence(await(name)) { it.parent }.firstOrNull { it.isClickable }
    private fun click(name: String) {
        assertTrue(name, control(name)?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true)
    }

    @Test fun phoneReadingButtonStaysInPlaceAcrossTitlesExpandedCreditsAndScrolling() {
        fun button() = Rect().also(requireNotNull(control("开始阅读"))::getBoundsInScreen)
        val authors = List(4) { ShelfTag("artist", "作者$it") }
        val long = series.copy(title = "春夏秋冬的山谷与河流合成系列长标题", members = series.members.map {
            it.copy(tagDetails = authors, category = "", notes = "合成作品备注\n".repeat(90), group = "末尾分组")
        })
        lateinit var expected: Rect
        show(series) {
            expected = button()
            val title = Rect().also(await(series.title)::getBoundsInScreen)
            assertTrue(title.bottom <= expected.top)
        }
        val position = DetailPosition()
        show(long, position = position) {
            val screen = Rect().also(requireNotNull(ui.rootInActiveWindow)::getBoundsInScreen)
            fun cover() = Rect().also(await("《${long.title}》封面")::getBoundsInScreen)
            val initial = cover()
            await("展开全部")
            assertEquals(expected, button())
            click("展开全部")
            ui.waitForIdle(350, 3000)
            assertTrue(position.main.expanded)
            assertEquals(expected, button())

            val grid = position.main.grid
            test.runOnMainSync { grid.requestScrollToItem(grid.layoutInfo.totalItemsCount - 1) }
            val last = Rect().also(await("末尾分组")::getBoundsInScreen)
            assertTrue(grid.canScrollBackward && !grid.canScrollForward)
            val layout = grid.layoutInfo
            val row = layout.visibleItemsInfo.last()
            assertTrue(row.offset.y >= layout.viewportStartOffset && row.offset.y + row.size.height <= layout.viewportEndOffset)
            assertEquals(expected, button())
            assertFalse(last.isEmpty)
            assertTrue(last.bottom <= expected.top)
            if (screen.width() > screen.height()) {
                assertEquals(initial, cover())
                assertTrue(initial.right < last.left && initial.right < expected.left)
            }
        }
    }

    @Test fun phoneResumeIncludesThePageForALongUnnumberedChapter() {
        val chapter = book.copy(title = "无章号的山谷河流合成章节长标题".repeat(4))
        val progress = ReadingProgress(chapter.pathId, chapter.bookId, page = 3, total = 8, scan = 1, finished = false)
        show(series.copy(members = listOf(chapter, series.members.last())), progress = progress) { desktop ->
            val label = requireNotNull(find("继续阅读", merged = true))
            val resume = generateSequence(label) { it.parent }.first { it.isClickable }
            val page = requireNotNull(find("第 3 页", resume, merged = true))
            // Merged accessibility nodes only expose the text of the whole button.
            if (page != resume) {
                val bounds = Rect().also(page::getBoundsInScreen)
                assertFalse(bounds.isEmpty)
                assertTrue(Rect().also(resume::getBoundsInScreen).contains(bounds))
            }
            assertTrue(resume.performAction(AccessibilityNodeInfo.ACTION_CLICK))
            await("已收到开册请求")
            assertEquals(3, desktop.opens.single().getInt("page"))
        }
    }

    @Test fun onlyTheReadingButtonOpensASingleBook() =
        show(Card("book:a", "山谷", listOf(book))) { desktop ->
            assertNull(control("《山谷》封面"))
            assertNull(find("返回"))
            assertNull(find("单本详情"))
            assertNull(control("作者"))
            assertNull(control("画集"))
            click("晴空")
            await("查找 artist:sky")
            assertTrue(desktop.opens.isEmpty())
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            click("开始阅读")
            await("已收到开册请求")
            assertEquals("a", desktop.opens.single().getString("bookId"))
        }

    @Test fun detailsShowOneHeadingPerKindAndKeepTheSelectedTagIdentity() {
        val member = book.copy(tagDetails = listOf(
            ShelfTag("character", "spring", "春"), ShelfTag("parody", "spring", "春日"),
            ShelfTag("character", "winter", "冬"),
        ), tagGroups = listOf(ShelfTagGroup("character", listOf(0, 2)), ShelfTagGroup("parody", listOf(1))))
        for (tv in listOf(false, true)) {
            val position = DetailPosition()
            show(Card("book:a", "山谷", listOf(member)), tv, position) {
                test.runOnMainSync { position.main.grid.requestScrollToItem(1) }
                ui.waitForIdle(350, 3000)
                fun bounds(name: String) = Rect().also(await(name)::getBoundsInScreen)
                assertNull(control("角色"))
                assertNull(control("原作"))
                assertNull(find("其他标签"))
                assertTrue(bounds("春").bottom <= bounds("原作").top)
                assertTrue(bounds("冬").bottom <= bounds("原作").top)
                click("春日")
                await("查找 parody:spring")
            }
        }
    }

    @Test fun phoneChapterDrawerUsesTheBottomOrRightAndBlocksTheDetail() {
        val density = test.targetContext.resources.displayMetrics.density
        fun button() = Rect().also(requireNotNull(control("开始阅读"))::getBoundsInScreen)
        fun expand(): Rect {
            click("选章")
            await("收起章节")
            ui.waitForIdle(350, 3000)
            return button()
        }
        lateinit var short: Rect
        show(series.copy(members = series.members.take(1))) { desktop ->
            val screen = Rect().also(requireNotNull(ui.rootInActiveWindow)::getBoundsInScreen)
            val cover = Rect().also(await("《四季》封面")::getBoundsInScreen)
            assertNull(find("返回"))
            assertNull(find("系列详情"))
            val collapsed = button()
            short = expand()
            val shortTop = short.top - (10 * density).roundToInt()
            val landscape = screen.width() > screen.height()
            if (landscape) {
                assertTrue(cover.right < collapsed.left)
                assertEquals(collapsed.left.toFloat(), short.left.toFloat(), 1f)
                assertEquals(collapsed.right.toFloat(), short.right.toFloat(), 1f)
                assertTrue(shortTop <= cover.top)
                val first = Rect().also(await("查看第 2-3 章详情")::getBoundsInScreen)
                assertTrue(first.left >= short.left && first.top >= short.bottom)
            } else {
                // The bottom edge of the collapsed row excludes the system navigation bar.
                val bottom = collapsed.bottom + (14 * density).roundToInt()
                assertTrue("sheet $shortTop..$bottom, window $screen",
                    bottom - shortTop >= screen.height() - screen.height() / 3)
            }
            assertNull(find("《四季》封面"))
            if (landscape || shortTop > cover.top) {
                val y = if (landscape) cover.exactCenterY() else (cover.top + minOf(shortTop, cover.bottom)) / 2f
                val down = SystemClock.uptimeMillis()
                for (action in listOf(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP)) {
                    val tap = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, cover.exactCenterX(), y, 0)
                    test.sendPointerSync(tap)
                    tap.recycle()
                }
            } else {
                test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            }
            await("选章")
            await("《四季》封面")
            assertTrue(desktop.opens.isEmpty())
        }
        val many = List(40) { book.copy(bookId = "chapter-$it", chapter = "${it + 1}") }
        val position = DetailPosition()
        show(series.copy(members = many), position = position) {
            val long = expand()
            assertTrue(long.top <= short.top)
            assertEquals(short.left, long.left)
            assertTrue(position.chapters.canScrollForward)
        }
    }

    @Test fun returningToAShorterChapterListRevealsTheSelectionOnlyOnce() {
        val many = List(40) { book.copy(bookId = "chapter-$it", chapter = "${it + 1}") }
        val position = DetailPosition().apply {
            choosingChapter = true
            main.origin = DetailTarget.Chapter(many[24].bookId)
        }
        show(series.copy(members = many), position = position) {
            await("查看第 25 章详情")
            assertNull(position.main.origin)
            test.runOnMainSync { position.chapters.requestScrollToItem(0) }
            await("查看第 1 章详情")
            click("收起章节")
            await("选章")
            ui.waitForIdle(350, 3000)
            click("选章")
            await("查看第 1 章详情")
            assertNull(find("查看第 25 章详情"))
        }
    }

    @Test fun chapterCoverInspectsTheMemberAndTextOpensItsFirstPageInTheOriginalSeries() =
        show(series) { desktop ->
            assertNull(control("《四季》封面"))
            await("≥ 8 页")
            await("画集")
            assertNull(find("春雨"))
            val read = Rect().also(requireNotNull(control("开始阅读"))::getBoundsInScreen)
            val choose = Rect().also(requireNotNull(control("选章"))::getBoundsInScreen)
            assertTrue(read.right <= choose.left && read.centerY() in choose.top until choose.bottom)
            click("选章")
            await("春雨")
            await("8 页")
            ui.waitForIdle(350, 3000)
            val lifted = Rect().also(requireNotNull(control("开始阅读"))::getBoundsInScreen)
            val first = Rect().also(await("查看第 2-3 章详情")::getBoundsInScreen)
            assertTrue(lifted.top < read.top && lifted.bottom <= first.top)
            click("收起章节")
            await("选章")
            ui.waitForIdle(350, 3000)
            assertEquals(read, Rect().also(requireNotNull(control("开始阅读"))::getBoundsInScreen))
            assertNull(find("春雨"))
            click("选章")
            ui.waitForIdle(350, 3000)
            click("查看第 2-3 章详情")
            await("《山谷》封面")
            assertNull(find("选章"))
            assertNull(find("章节详情"))
            assertNull(find("返回"))
            assertNull(control("《山谷》封面"))
            assertEquals(listOf("series:season"), desktop.details)
            assertTrue(desktop.opens.isEmpty())
            click("晴空")
            await("查找 artist:sky")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("《山谷》封面")
            click("开始阅读")
            await("已收到开册请求")
            click("返回详情")
            await("《山谷》封面")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("查看第 2-3 章详情")
            ui.waitForIdle(350, 3000)
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("选章")
            ui.waitForIdle(350, 3000)
            assertNull(find("春雨"))
            click("选章")
            click("春雨")
            await("已收到开册请求")
            assertEquals(listOf("series:season", "series:season"), desktop.details)
            assertEquals(2, desktop.opens.size)
            for (request in desktop.opens) {
                assertEquals("season", request.getString("seriesId"))
                assertEquals("a", request.getString("bookId"))
                assertEquals(1, request.getInt("page"))
            }
        }

    @Test fun finishedBookOffersOneRestartRatherThanTwoIdenticalActions() {
        val last = ReadingProgress("path-a", "a", 8, 8, 1, true)
        for (tv in listOf(false, true)) {
            show(Card("book:a", "山谷", listOf(book)), tv, progress = last) { desktop ->
                await("已读完")
                assertNull(find("继续阅读", merged = true))
                click("从头阅读")
                await("已收到开册请求")
                assertEquals(1, desktop.opens.single().getInt("page"))
            }
        }
    }

    @Test fun phoneLocatesTheNextReadableChapterInALongSeries() {
        val members = List(35) { book.copy(bookId = "member$it", pathId = "p$it", chapter = "${it + 1}", readable = it != 24) }
        val last = ReadingProgress("p23", "member23", 8, 8, 1, true)
        show(series.copy(members = members), progress = last) {
            click("选章")
            await("定位续读章")
            ui.waitForIdle(350, 3000)
            click("定位续读章")
            await("查看第 26 章详情")
            click("回到开头")
            await("查看第 1 章详情")
        }
    }

    @Test fun phoneResumeLabelKeepsThePageWhileTheTitleStillStartsAtPageOne() {
        val last = ReadingProgress("path-a", "a", 3, 8, 1, false)
        show(series, progress = last) { desktop ->
            click("选章")
            await("续读 · 第 3 页")
            ui.waitForIdle(350, 3000)
            click("续读 · 第 3 页")
            await("已收到开册请求")
            assertEquals(3, desktop.opens.single().getInt("page"))
            click("返回详情")
            click("春雨")
            await("已收到开册请求")
            assertEquals(listOf(3, 1), desktop.opens.map { it.getInt("page") })
            click("返回详情")
            click("冬雪")
            await("尚未打包")
            assertEquals(2, desktop.opens.size)
        }
    }

    @Test fun televisionReturnsToContinueAfterStartingAnUnreadBook() {
        show(Card("book:a", "山谷", listOf(book.copy(pageCount = 2))), tv = true) { desktop ->
            desktop.pageImage = ByteArrayOutputStream().apply {
                Bitmap.createBitmap(80, 120, Bitmap.Config.ARGB_8888).compress(Bitmap.CompressFormat.PNG, 100, this)
            }.toByteArray()
            fun expectFocus(label: String) {
                ui.waitForIdle(250, 3000)
                val node = requireNotNull(find(label, merged = true))
                assertTrue("焦点应在 $label", generateSequence(node) { it.parent }.any { it.isFocused })
            }
            expectFocus("开始阅读")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_CENTER)
            await("1 / 2")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("从头阅读")
            expectFocus("继续阅读")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_RIGHT)
            expectFocus("从头阅读")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_CENTER)
            await("1 / 2")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("从头阅读")
            expectFocus("从头阅读")
        }
    }

    @Test fun televisionTabsAndEachChapterTakeOneDpadStep() {
        val second = book.copy(bookId = "b", pathId = "p2", chapter = "2", notes = "合成备注")
        show(series.copy(members = listOf(book.copy(chapter = "1"), second)), tv = true) { desktop ->
            fun press(code: Int) {
                test.sendKeyDownUpSync(code)
                ui.waitForIdle(300, 3000)
            }
            ui.waitForIdle(300, 3000)
            press(KeyEvent.KEYCODE_DPAD_DOWN)
            press(KeyEvent.KEYCODE_DPAD_RIGHT)
            await("合成备注")
            press(KeyEvent.KEYCODE_DPAD_LEFT)
            press(KeyEvent.KEYCODE_DPAD_DOWN)
            press(KeyEvent.KEYCODE_DPAD_RIGHT)
            ParcelFileDescriptor.AutoCloseInputStream(
                ui.executeShellCommand("input keyevent --longpress KEYCODE_DPAD_CENTER")
            ).use { it.readBytes() }
            await("章节详情")
            assertTrue(desktop.opens.isEmpty())
            press(KeyEvent.KEYCODE_BACK)
            await("系列详情")
            press(KeyEvent.KEYCODE_DPAD_CENTER)
            await("已收到开册请求")
            val request = desktop.opens.single()
            assertEquals("b", request.getString("bookId"))
            assertEquals("season", request.getString("seriesId"))
            assertEquals(1, request.getInt("page"))
        }
    }

    @Test fun televisionStaysInTheSameChapterColumnAcrossViewports() {
        val members = List(60) { book.copy(bookId = "member$it", pathId = "p$it", chapter = "${it + 1}") }
        val position = DetailPosition()
        show(series.copy(members = members), tv = true, position = position) { desktop ->
            fun press(code: Int) {
                test.sendKeyDownUpSync(code)
                ui.waitForIdle(200, 3000)
            }
            ui.waitForIdle(300, 3000)
            val page = position.main
            val columns = page.grid.layoutInfo.maxSpan
            press(KeyEvent.KEYCODE_DPAD_DOWN)
            press(KeyEvent.KEYCODE_DPAD_DOWN)
            repeat(columns - 1) { press(KeyEvent.KEYCODE_DPAD_RIGHT) }
            var index = columns - 1
            val steps = minOf(8, members.size / columns - 1)
            assertEquals(members[index].bookId, page.selectedChapter)
            repeat(steps) {
                press(KeyEvent.KEYCODE_DPAD_DOWN)
                index += columns
                assertEquals(members[index].bookId, page.selectedChapter)
            }
            repeat(steps) {
                press(KeyEvent.KEYCODE_DPAD_UP)
                index -= columns
                assertEquals(members[index].bookId, page.selectedChapter)
            }
            assertTrue(desktop.opens.isEmpty())
        }
    }

    @Test fun televisionCanInspectUnreadableChaptersAndReturnsToTheSameCard() =
        show(series, tv = true) { desktop ->
            click("查看特典详情")
            await("尚未打包")
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_BACK)
            await("系列详情")
            ui.waitForIdle(350, 3000)
            test.sendKeyDownUpSync(KeyEvent.KEYCODE_DPAD_CENTER)
            await("尚未打包")
            assertTrue(desktop.opens.isEmpty())
        }
}
