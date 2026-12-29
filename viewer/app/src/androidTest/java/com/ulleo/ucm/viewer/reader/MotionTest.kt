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

    private fun runScene(strip: Boolean = false, shelf: Boolean = false, body: () -> Unit) {
        assumeTrue(args.getString("motion") == "true")
        val width = if (shelf) 320 else 1080
        val height = if (shelf) 480 else if (strip) 4320 else 1800
        val data = image(width, height)
        val prefs = test.targetContext.getSharedPreferences("motion", 0)
        prefs.edit().clear().apply()
        val remote = object : ViewerRemote {
            override val computerId = "motion"
            override val library = ViewerLibrary("work", "target", "epoch", false)
            override val cacheDir = kotlin.io.path.createTempDirectory(test.targetContext.cacheDir.toPath()).toFile()
            val cards = List(120) { Card("book:$it", "山海之间 · $it", listOf(member.copy(bookId = "$it")), cover = "c$it") }
            val groups = List(60) { Group("g$it", "分组 $it", "folder") }
            override suspend fun post(path: String, body: String): String = when (path) {
                "open" -> Json.encodeToString(Session("s", "v", 1, listOf(member), 12, strip,
                    List(12) { PageSize(width, height, 1) }))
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
                return ViewerBytes(data, "v", request.getString("page"), request.getString("operation"), "image/png")
            }
        }
        activity = test.startActivitySync(Intent(test.targetContext, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        val sandbox = object : ContextWrapper(activity) {
            override fun getSharedPreferences(name: String, mode: Int) = prefs
        }
        try {
            test.runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalContext provides sandbox) {
                        ViewerTheme(false) {
                            if (shelf) ShelfScreen(remote, false, {}, null)
                            else ReaderScreen(remote, false, ReadingStart("", member), {}, {})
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

    private fun await(text: String): AccessibilityNodeInfo {
        fun find(node: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
            if (node == null || !node.refresh()) return null
            if (node.text?.toString() == text || node.contentDescription?.toString() == text) return node
            return (0 until node.childCount).firstNotNullOfOrNull { find(node.getChild(it)) }
        }
        val end = now() + 4000
        while (now() < end) {
            find(test.uiAutomation.rootInActiveWindow)?.let { return it }
            SystemClock.sleep(40)
        }
        error("未显示 $text")
    }

    private fun gesture(dx: Float, dy: Float, steps: Int): LongRange {
        val start = now()
        var first = 0L
        var up = 0L
        fun send(action: Int, i: Int) {
            val x = (.5f + dx * (i.toFloat() / steps - .5f)) * view.width
            val y = (.5f + dy * (i.toFloat() / steps - .5f)) * view.height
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
        send(MotionEvent.ACTION_UP, steps)
        return first..up
    }

    private data class Sample(val firstMs: Long, val darkSamples: Int)

    // PixelCopy samples the last queued window buffer. Its callback time is
    // an upper bound on app feedback, not a physical display timestamp.
    private fun sample(label: String, dx: Float, dy: Float, count: Int = 1): Sample {
        val thread = HandlerThread("pixel-sampler").apply { start() }
        val handler = Handler(thread.looper)
        val frames = mutableListOf<Long>()
        val listener = Window.OnFrameMetricsAvailableListener { _, metrics, _ ->
            frames += metrics.getMetric(FrameMetrics.TOTAL_DURATION) / 1000
        }
        val pixels = mutableListOf<Pair<Long, Int>>()
        val line = IntArray(96)
        val edgeColors = mutableListOf<Int>()
        val probeEdge = label == "forward" || label == "backward"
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
                        pixels.add(now() to line.contentHashCode())
                        if (probeEdge || count > 1) edgeColors.add(line[if (dx < 0) 90 else 5])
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
        try {
            repeat(count) {
                if (it > 0) SystemClock.sleep(75)
                strokes += gesture(dx, dy, if (count == 1) 36 else 6)
            }
            SystemClock.sleep(when {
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
        // The synthetic page has a constant blue channel (145) and no black.
        val blue = edgeColors.map(Color::blue)
        val dark = blue.count { it < 24 }
        if (blue.isNotEmpty()) {
            val transition = blue.filter { it in 90..139 }.distinct()
            report("$label edgeSamples=${blue.size} black=$dark transition=$transition")
        }
        return Sample(feedback, dark)
    }

    @Test fun strip() = runScene(strip = true) {
        val first = sample("strip", 0f, -.55f).firstMs
        SystemClock.sleep(500)
        sample("seam", 0f, -.55f)
        if (lag >= 140) assertTrue("visible strip waited for network ($first ms)", first in 0 until lag)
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

    @Test fun neighbors() = runScene {
        val forward = sample("forward", -.62f, 0f)
        await("2 / 12")
        SystemClock.sleep(350 + lag)
        val backward = sample("backward", .62f, 0f)
        await("1 / 12")
        assertEquals("Black gap while dragging", 0, forward.darkSamples + backward.darkSamples)
    }

    @Test fun rapid() = runScene {
        val burst = sample("rapid", -.57f, 0f, count = 4)
        await("5 / 12")
        report("rapid delay=$lag turns=4 page=5")
        assertEquals("Black gap during rapid turns", 0, burst.darkSamples)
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
            SystemClock.sleep(600)
        }
        sample("drawer", .7f, 0f)
        await("最近阅读")
        SystemClock.sleep(450)
        sample("close", -.7f, 0f)
    }
}
