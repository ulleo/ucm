package com.ulleo.ucm.viewer.reader

import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Rect
import android.os.*
import android.view.*
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.LocalContext
import androidx.test.platform.app.InstrumentationRegistry
import com.ulleo.ucm.viewer.*
import com.ulleo.ucm.viewer.shelf.*
import java.io.ByteArrayOutputStream
import java.util.concurrent.CompletableFuture
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.delay
import kotlinx.serialization.json.Json
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Assume.assumeTrue
import org.junit.Test

// Opt-in comparison on an isolated, portrait emulator. Only synthetic pixels.
class MotionTest {
    private val test = InstrumentationRegistry.getInstrumentation()
    private val args = InstrumentationRegistry.getArguments()
    private val miss = args.getString("miss") == "true"
    private val lag = args.getString("delay", "140").toLong()
    private val member = Member("sample", "path", "山海之间", readable = true, status = "packed")
    private val progress = CopyOnWriteArrayList<Int>()
    private lateinit var activity: MainActivity
    private val view get() = activity.window.decorView
    private fun now() = SystemClock.uptimeMillis()
    private fun report(value: String) = test.sendStatus(0, Bundle().apply { putString("stream", "$value\n") })

    private fun image(w: Int, h: Int): ByteArray {
        val bitmap = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
        for (y in 0 until h) {
            val row = IntArray(w) { x -> Color.rgb(32 + x * 210 / w, 32 + y * 210 / h, 145) }
            bitmap.setPixels(row, 0, w, 0, y, w, 1)
        }
        return ByteArrayOutputStream().apply {
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, this)
            bitmap.recycle()
        }.toByteArray()
    }

    private fun runScene(
        strip: Boolean = false, shelf: Boolean = false, offset: Float = 0f,
        previousChapter: Boolean = false, secondPage: CompletableDeferred<Unit>? = null,
        volume: Boolean = false, body: () -> Unit,
    ) {
        assumeTrue(args.getString("motion") == "true")
        val width = if (shelf) 320 else 1080
        val height = if (shelf) 480 else if (strip) 4320 else 1800
        val data = image(width, height)
        progress.clear()
        val prefs = test.targetContext.getSharedPreferences("motion", 0)
        // A non-black reading background distinguishes a transparent gap from a blank frame.
        prefs.edit().clear().putBoolean("volume", volume).putString("background", ReaderBackground.Night.name).apply()
        val members = if (previousChapter) listOf(member.copy(bookId = "first", pathId = "first"), member)
            else listOf(member)
        val remote = object : ViewerRemote {
            override val computerId = "motion"
            override val library = ViewerLibrary("work", "target", "epoch", false)
            override val cacheDir = kotlin.io.path.createTempDirectory(test.targetContext.cacheDir.toPath()).toFile()
            val cards = List(120) { Card("book:$it", "山海之间 · $it", listOf(member.copy(bookId = "$it")), cover = "c$it") }
            val groups = List(60) { Group("g$it", "分组 $it", "folder") }
            override suspend fun post(path: String, body: String): String = when (path) {
                "open" -> {
                    val book = JSONObject(body).getString("bookId")
                    Json.encodeToString(Session(book, "v", 1, members, 12, strip && book == member.bookId,
                        List(12) { PageSize(width, height, 1) }))
                }
                "check" -> { delay(lag); body }
                "catalog" -> """{"library":${Json.encodeToString(library)},"version":"v","snapshotId":"s",
                    "unchanged":false,"cursor":"","scan":0,"removed":[],"groups":${Json.encodeToString(groups)},
                    "cards":${Json.encodeToString(cards)}}"""
                "detail" -> {
                    val card = cards.first { it.cardId == JSONObject(body).getString("cardId") }
                    """{"version":"v","unchanged":false,"card":${Json.encodeToString(card)}}"""
                }
                "close" -> "{}"
                else -> error(path)
            }
            override suspend fun fetch(path: String, body: String): ViewerBytes {
                val request = JSONObject(body)
                if (path == "cover") {
                    delay(16)
                    return ViewerBytes(data, "v", unchanged = request.optString("version") == "v")
                }
                delay(lag)
                if (miss && request.optBoolean("prefetch")) throw ViewerFailure("busy", "后台预取繁忙")
                if (request.getInt("page") == 2) secondPage?.await()
                return ViewerBytes(data, "v", request.getString("page"), request.getString("operation"), "image/png")
            }
        }
        activity = test.startActivitySync(Intent(test.targetContext, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        val sandbox = object : ContextWrapper(activity) {
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        val cache = ShelfCache(remote, CacheSize.Default.bytes(false))
        try {
            test.runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalContext provides sandbox) {
                        ViewerTheme(false) {
                            if (shelf) ShelfScreen(remote, false, {}, null)
                            else ReaderScreen(remote, false, ReadingStart("", member, imageId = "1", offset = offset),
                                { progress.add(it.page) }, {}, cache)
                        }
                    }
                }
            }
            await(if (shelf) "三列漫画墙" else "1 / 12")
            SystemClock.sleep(650 + lag)
            body()
        } finally {
            test.runOnMainSync { activity.finish() }
            remote.cacheDir.deleteRecursively()
        }
    }

    private fun find(text: String, node: AccessibilityNodeInfo? = test.uiAutomation.rootInActiveWindow): AccessibilityNodeInfo? {
        if (node == null || !node.refresh()) return null
        if (node.text?.toString() == text || node.contentDescription?.toString() == text) return node
        return (0 until node.childCount).firstNotNullOfOrNull { find(text, node.getChild(it)) }
    }

    private fun await(text: String): AccessibilityNodeInfo {
        val end = now() + 4000
        while (now() < end) {
            find(text)?.let { return it }
            SystemClock.sleep(40)
        }
        error("未显示 $text")
    }

    private fun gesture(
        dx: Float, dy: Float, steps: Int, holdMs: Long = 0,
        centerX: Float = .5f, centerY: Float = .5f, whileHeld: ((Long) -> Unit)? = null,
    ): LongRange {
        val start = now()
        var first = 0L
        var up = 0L
        fun send(action: Int, i: Int) {
            val x = (centerX + dx * (i.toFloat() / steps - .5f)) * view.width
            val y = (centerY + dy * (i.toFloat() / steps - .5f)) * view.height
            val event = MotionEvent.obtain(start, now(), action, x, y, 0)
            test.runOnMainSync {
                if (action == MotionEvent.ACTION_MOVE && i == 1) first = now()
                if (action == MotionEvent.ACTION_UP) up = now()
                activity.dispatchTouchEvent(event)
            }
            event.recycle()
        }
        send(MotionEvent.ACTION_DOWN, 0)
        for (i in 1..steps) {
            SystemClock.sleep((start + i * 16 - now()).coerceAtLeast(0))
            send(MotionEvent.ACTION_MOVE, i)
        }
        try {
            if (holdMs > 0) SystemClock.sleep(holdMs)
            whileHeld?.invoke(first)
        } finally {
            send(MotionEvent.ACTION_UP, steps)
        }
        return first..up
    }

    private data class Sample(
        val firstMs: Long, val darkSamples: Int, val tintedSamples: Int, val adjacentSamples: Int,
    )

    // PixelCopy samples the last queued window buffer. Its callback time is
    // an upper bound on app feedback, not a physical display timestamp.
    private fun sample(
        label: String, dx: Float, dy: Float, count: Int = 1, steps: Int = if (count == 1) 36 else 6,
        holdMs: Long = 0, brakeAfterRelease: Boolean = false,
    ): Sample {
        val thread = HandlerThread("pixel-sampler").apply { start() }
        val handler = Handler(thread.looper)
        val frames = mutableListOf<Long>()
        val listener = Window.OnFrameMetricsAvailableListener { _, metrics, _ ->
            frames += metrics.getMetric(FrameMetrics.TOTAL_DURATION) / 1000
        }
        val pixels = mutableListOf<Pair<Long, Int>>()
        val line = IntArray(96)
        val edgeColors = mutableListOf<Pair<Long, Int>>()
        val probeEdge = label.startsWith("forward") || label.startsWith("backward")
        val positions = mutableListOf<Pair<Long, Int>>()
        var reveal = 0L
        var preview = 0L
        val y = view.height / 2
        val rect = Rect(0, y, view.width, y + 1)
        val pixel = Bitmap.createBitmap(line.size, 1, Bitmap.Config.ARGB_8888)
        val probe = object : Runnable {
            override fun run() {
                PixelCopy.request(activity.window, rect, pixel, {
                    if (it == PixelCopy.SUCCESS) {
                        pixel.getPixels(line, 0, line.size, 0, 0, line.size, 1)
                        val time = now()
                        pixels.add(time to line.contentHashCode())
                        if (probeEdge || count > 1) {
                            // Also catch a narrow flash before the gap reaches the inner probe.
                            val outer = if (dx < 0) line.last() else line.first()
                            val inner = line[if (dx < 0) 90 else 5]
                            edgeColors.add(time to if (Color.blue(outer) < Color.blue(inner)) outer else inner)
                        }
                        if (brakeAfterRelease || holdMs > 0) positions.add(now() to Color.green(line[24]))
                        if (reveal == 0L && Color.blue(line.last()) >= 90 && Color.red(line.last()) < 200) {
                            reveal = now()
                        }
                        if (preview == 0L && Color.blue(line.last()) == 145 && Color.red(line.last()) < 200) {
                            preview = now()
                        }
                    }
                    handler.postDelayed(this, 8)
                }, handler)
            }
        }
        activity.window.addOnFrameMetricsAvailableListener(listener, handler)
        handler.post(probe)
        SystemClock.sleep(90)
        val strokes = mutableListOf<LongRange>()
        var brake = 0L
        try {
            repeat(count) {
                if (it > 0) SystemClock.sleep(75)
                strokes += gesture(dx, dy, steps, holdMs)
            }
            if (brakeAfterRelease) {
                SystemClock.sleep(160)
                brake = now()
                gesture(0f, 0f, 1, holdMs = 220)
            }
            SystemClock.sleep(when {
                holdMs > 0 -> 240
                probeEdge -> lag + 260
                count == 1 -> 40
                else -> 1200
            })
        } finally {
            activity.window.removeOnFrameMetricsAvailableListener(listener)
            thread.quitSafely()
            thread.join()
        }
        val drag = strokes.first().first..strokes.last().last
        val before = pixels.last { it.first < drag.first }.second
        val samples = pixels.filter { it.first in drag }
        val feedback = samples.firstOrNull { it.second != before }?.first?.minus(drag.first) ?: -1
        val changes = (listOf(before) + samples.map { it.second }).zipWithNext().count { it.first != it.second }
        val sorted = frames.sorted()
        check(sorted.isNotEmpty())
        fun elapsed(stamp: Long) = if (label == "page" && stamp in drag) (stamp - drag.first).toString() else "-"
        report("$label delay=$lag firstMs=$feedback previewMs=${elapsed(preview)} changes=$changes/${samples.size} " +
            "frames=${frames.size} p95us=${sorted[(sorted.size * 95 - 1) / 100]} " +
            "over16ms=${frames.count { it > 16667 }} maxUs=${sorted.last()} revealMs=${elapsed(reveal)} miss=$miss")
        if (count > 1) {
            val changesDuring = strokes.map { stroke ->
                pixels.filter { it.first in stroke }.zipWithNext().count { (a, b) -> a.second != b.second }
            }
            val after = pixels.filter { it.first > drag.last }.zipWithNext().count { (a, b) -> a.second != b.second }
            report("rapid strokeChanges=$changesDuring afterUpChanges=$after")
        }
        if (brakeAfterRelease || holdMs > 0) {
            // Green rises by 210 over four viewport widths. Ignore late buffers
            // from the last move and stop sampling before the braking finger lifts.
            fun track(from: Long, to: Long) = positions.filter { it.first in from..to }.map { it.second }
                .also { assertTrue("Too few strip samples: $it", it.size >= 3) }
            val stop = if (brake > 0) brake else drag.last
            val held = track(stop + 50, stop + 210)
            val drift = held.max() - held.min()
            if (brake > 0) {
                val coast = track(drag.last + 40, brake)
                val delta = coast.last() - coast.first()
                report("fling dy=$dy coastGreen=$delta approxPx=${delta * 4 * view.width / 210} brakeDriftGreen=$drift")
                assertTrue("No continued strip motion after release: $coast", if (dy < 0) delta >= 3 else delta <= -3)
            } else report("rest driftGreen=$drift")
            assertTrue("Strip kept moving after stop: $held", drift <= 1)
        }
        // The synthetic page has constant blue (145). Distinguish the
        // selected background from a blank frame or the old grey fill.
        val blue = edgeColors.map { Color.blue(it.second) }
        val dark = blue.count { it < 24 }
        val tinted = blue.count { it in 24..141 }
        // Red runs left to right. A stationary page followed by an instant
        // swap would also have zero tinted samples, but never show the opposite edge.
        val adjacent = edgeColors.count { (time, color) ->
            strokes.any { time in it.first until it.last } && Color.blue(color) in 142..148 &&
                (if (dx < 0) Color.red(color) < 200 else Color.red(color) > 74)
        }
        if (blue.isNotEmpty()) {
            val transition = blue.filter { it in 90..139 }.distinct()
            val waiting = blue.count { it in 43..47 }
            val neutral = blue.count { it in 66..70 }
            report("$label edgeSamples=${blue.size} black=$dark waiting=$waiting neutral=$neutral " +
                "masked=${tinted - waiting - neutral} " +
                "adjacent=$adjacent transition=$transition")
        }
        return Sample(feedback, dark, tinted, adjacent)
    }

    @Test fun strip() = runScene(strip = true) {
        val first = sample("strip", 0f, -.55f).firstMs
        SystemClock.sleep(500)
        sample("seam", 0f, -.55f)
        if (lag >= 140) assertTrue("visible strip waited for network ($first ms)", first in 0 until lag)
    }

    @Test fun fling() = runScene(strip = true, offset = .8f) {
        // On the reference phone the drag ends ~200px before page 2.
        // Inertia crosses the seam. A braking tap must not open the tools.
        sample("rest", 0f, -.1f, steps = 20, holdMs = 200)
        for (direction in listOf(-.2f, .2f)) {
            sample("fling", 0f, direction, steps = 6, brakeAfterRelease = true)
            await(if (direction < 0) "2 / 12" else "1 / 12")
            assertNull("Braking opened the tools", find("阅读设置"))
        }
        gesture(0f, 0f, 1)
        await("阅读设置")
    }

    @Test fun stripGesturesContinueAfterScrollingBackIntoOrdinaryPages() = runScene(strip = true, previousChapter = true) {
        val start = now()
        fun touch(action: Int, x: Float, y: Float) {
            val e = MotionEvent.obtain(start, now(), action, x * view.width, y * view.height, 0)
            try { test.runOnMainSync { activity.dispatchTouchEvent(e) } } finally { e.recycle() }
        }
        touch(MotionEvent.ACTION_DOWN, .25f, .4f)
        touch(MotionEvent.ACTION_MOVE, .25f, .52f)
        await("12 / 12")
        touch(MotionEvent.ACTION_MOVE, .75f, .52f)
        touch(MotionEvent.ACTION_UP, .75f, .52f)
        test.waitForIdleSync()
        assertNotNull(find("12 / 12"))
        gesture(0f, -.3f, 12, holdMs = 200)
        await("1 / 12")
    }

    @Test fun page() = runScene {
        sample("page", -.62f, 0f)
        await("2 / 12")
        SystemClock.sleep(500)
        gesture(0f, 0f, 1)
        gesture(0f, 0f, 1)
        SystemClock.sleep(300)
        sample("pan", -.78f, 0f)
        SystemClock.sleep(400)
        sample("edge", -.62f, 0f)
        await("3 / 12")
    }

    @Test fun loadingInPageGap() {
        for (strip in listOf(false, true)) {
            val secondPage = CompletableDeferred<Unit>()
            runScene(strip = strip, offset = if (strip) .4f else 0f, secondPage = secondPage) {
                gesture(if (strip) 0f else -.5f, if (strip) -.5f else 0f, steps = 1) { moved ->
                    SystemClock.sleep(300)
                    assertNull(find("正在读取"))
                    val ring = await("正在读取")
                    val elapsed = now() - moved
                    assertTrue("Loading appeared at $elapsed ms", elapsed >= 500)
                    assertEquals("正在读取", ring.contentDescription?.toString())
                    assertNull("Old loading panel", find("  正在读取…"))
                    val bounds = Rect().also(ring::getBoundsInScreen)
                    val dp = view.resources.displayMetrics.density
                    // The strip starts 40% into a page four screen widths tall.
                    val gap = if (strip) 1.5f * view.height - .6f * 4 * view.width else .5f * view.width
                    val x = if (strip) view.width / 2f else view.width - gap / 2
                    val y = if (strip) view.height - gap / 2 else view.height / 2f
                    report("loading strip=$strip afterMs=$elapsed gap=$gap ring=$bounds")
                    assertEquals(20f, bounds.width() / dp, 2f)
                    assertEquals(20f, bounds.height() / dp, 2f)
                    assertEquals(x, bounds.exactCenterX(), 2 * dp)
                    assertEquals(y, bounds.exactCenterY(), 2 * dp)
                    secondPage.complete(Unit)
                    val end = now() + 4000
                    while (now() < end && find("正在读取") != null) SystemClock.sleep(40)
                    assertNull("Still loading after page arrived", find("正在读取"))
                }
                if (!strip) await("2 / 12")
            }
        }
    }

    @Test fun neighbors() = runScene {
        val turns = mutableListOf<Sample>()
        fun turn(label: String, dx: Float, steps: Int) {
            if (turns.isNotEmpty()) SystemClock.sleep(350 + lag)
            turns += sample(label, dx, 0f, steps = steps)
            await(if (dx < 0) "2 / 12" else "1 / 12")
        }
        turn("forward", -.62f, 36)
        turn("backward", .62f, 36)
        turn("forwardShort", -.2f, 6)
        turn("backwardShort", .2f, 6)
        assertEquals("Black gap while dragging", 0, turns.sumOf { it.darkSamples })
        if (!miss) {
            assertEquals("Tint on a prepared page", 0, turns.sumOf { it.tintedSamples })
            assertTrue("No adjacent pixels during a turn: $turns", turns.all { it.adjacentSamples > 0 })
        }
    }

    @Test fun rapid() = runScene {
        val burst = sample("rapid", -.57f, 0f, count = 4)
        await("5 / 12")
        report("rapid delay=$lag turns=4 page=5")
        assertEquals("Black gap during rapid turns", 0, burst.darkSamples)
    }

    private fun assertWaitingForSecondPage(keepImage: Boolean = false) {
        await("2 / 12")
        // Sample both sides of the image away from the label and toolbars.
        val area = Rect(0, view.height / 4, view.width, view.height * 3 / 4)
        val bitmap = Bitmap.createBitmap(8, 8, Bitmap.Config.ARGB_8888)
        fun filled(edge: Int): Boolean {
            val color = bitmap.getPixel(edge, 2)
            return if (keepImage) Color.blue(color) == 145 else color == Color.rgb(24, 40, 45)
        }
        val end = now() + 1000
        do {
            val result = CompletableFuture<Int>()
            PixelCopy.request(activity.window, area, bitmap, { result.complete(it) }, view.handler)
            assertEquals(PixelCopy.SUCCESS, result.get(3, TimeUnit.SECONDS))
            if (keepImage) {
                assertTrue("Current picture disappeared during the seek", filled(0) && filled(7))
                assertEquals(listOf(1), progress)
                if (find("正在读取") != null) return
                SystemClock.sleep(16)
                continue
            }
            if (filled(0) && filled(7)) {
                assertEquals(listOf(1), progress)
                return
            }
            SystemClock.sleep(20)
        } while (now() < end)
        fail("Unexpected pixels while waiting for page 2, keepImage=$keepImage")
    }

    private fun awaitDrawn(page: Int) {
        await("$page / 12")
        val end = now() + 4000
        while (now() < end && progress.lastOrNull() != page) SystemClock.sleep(40)
        assertEquals(page, progress.lastOrNull())
        assertFalse("Unloaded page recorded as read: $progress", 2 in progress)
    }

    @Test fun turnPastPendingPage() = runScene(secondPage = CompletableDeferred()) {
        gesture(-.65f, 0f, steps = 6)
        assertWaitingForSecondPage()
        repeat(2) {
            gesture(-.65f, 0f, steps = 6)
            SystemClock.sleep(130)
        }
        awaitDrawn(4)
    }

    @Test fun tapThenSwipePastPendingPage() = runScene(secondPage = CompletableDeferred()) {
        gesture(0f, 0f, 1, centerX = .82f)
        assertWaitingForSecondPage(keepImage = true)
        assertNotNull(find("第 2 页"))
        gesture(-.65f, 0f, steps = 6)
        awaitDrawn(3)
    }

    private fun volumeKey(action: Int, code: Int = KeyEvent.KEYCODE_VOLUME_DOWN) {
        test.runOnMainSync { assertTrue(activity.window.superDispatchKeyEvent(KeyEvent(action, code))) }
    }

    @Test fun volumeTurnsPastPendingPage() = runScene(volume = true, secondPage = CompletableDeferred()) {
        fun press(code: Int = KeyEvent.KEYCODE_VOLUME_DOWN) {
            volumeKey(KeyEvent.ACTION_DOWN, code)
            volumeKey(KeyEvent.ACTION_UP, code)
        }
        press()
        assertWaitingForSecondPage(keepImage = true)
        press(KeyEvent.KEYCODE_VOLUME_UP)
        awaitDrawn(1)
        repeat(3) { press() }
        awaitDrawn(4)
    }

    @Test fun heldVolumeScrollsPastPendingPage() = runScene(
        strip = true, offset = .4f, volume = true, secondPage = CompletableDeferred(),
    ) {
        volumeKey(KeyEvent.ACTION_DOWN)
        await("3 / 12")
        volumeKey(KeyEvent.ACTION_UP)
        awaitDrawn(3)
        SystemClock.sleep(400)
        assertNotNull(find("3 / 12"))
    }

    @Test fun scrollPastPendingPage() = runScene(strip = true, offset = .4f, secondPage = CompletableDeferred()) {
        // Scroll the top edge past the remaining 2592 px of page 1
        // and one 2220 px placeholder, 516 px into page 3.
        repeat(3) { gesture(0f, -.8f, steps = 10, holdMs = 200) }
        awaitDrawn(3)
    }

    @Test fun jumpPastPendingPage() = runScene(secondPage = CompletableDeferred()) {
        fun jump(page: Int) {
            val slider = Rect().also { await("阅读进度").getBoundsInScreen(it) }
            val radius = 9 * view.resources.displayMetrics.density
            val x = slider.left + radius + (slider.width() - 2 * radius) * (page - 1) / 11
            gesture(0f, 0f, 1, centerX = x / view.width, centerY = slider.exactCenterY() / view.height)
        }
        gesture(0f, 0f, 1)
        jump(2)
        assertWaitingForSecondPage(keepImage = true)
        jump(10)
        awaitDrawn(10)
        assertNotNull(find("阅读进度"))
        test.runOnMainSync { activity.onBackPressedDispatcher.onBackPressed() }
        test.uiAutomation.waitForIdle(200, 3000)
        assertNull(find("阅读进度"))
        assertNotNull(find("10 / 12"))
    }

    @Test fun browse() = runScene(shelf = true) {
        for (mode in listOf("三列漫画墙", "双列大图", "列表")) {
            sample(mode, 0f, -.56f)
            SystemClock.sleep(450)
            sample("$mode back", 0f, .56f)
            SystemClock.sleep(650)
            if (mode == "列表") break
            val bounds = Rect().also { await(mode).getBoundsInScreen(it) }
            val start = now()
            for (action in listOf(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP)) {
                val e = MotionEvent.obtain(start, now(), action, bounds.exactCenterX(), bounds.exactCenterY(), 0)
                test.runOnMainSync { activity.dispatchTouchEvent(e) }
                e.recycle()
            }
            val option = if (mode == "三列漫画墙") "2 列 · 大图" else "1 列 · 列表"
            val row = generateSequence(await(option)) { it.parent }.first { it.isClickable }
            assertTrue(row.performAction(AccessibilityNodeInfo.ACTION_CLICK))
            SystemClock.sleep(600)
        }
        sample("drawer", .7f, 0f)
        await("最近阅读")
        SystemClock.sleep(450)
        sample("close", -.7f, 0f)
    }
}
