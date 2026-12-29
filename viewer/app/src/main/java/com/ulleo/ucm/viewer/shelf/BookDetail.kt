package com.ulleo.ucm.viewer.shelf

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.ulleo.ucm.viewer.ViewerFailure
import com.ulleo.ucm.viewer.ViewerRemote
import com.ulleo.ucm.viewer.reader.ReaderScreen
import kotlinx.coroutines.CancellationException

private fun Member.number() = when {
    special -> if (chapter.isBlank()) "特典" else "特典 $chapter"
    chapter.isNotEmpty() -> "第 ${chapter} 章"
    else -> title
}

private fun Member.statusName() = when (status) {
    "packed" -> "已入库"
    "pending" -> "待整理"
    "organized" -> "已整理"
    "error" -> "有错误"
    else -> "未入库"
}

@Composable
internal fun BookDetail(
    remote: ViewerRemote, shelf: Shelf, selected: Card, tv: Boolean, wide: Boolean, offline: Boolean,
    back: () -> Unit,
) {
    var detail by remember { mutableStateOf<Detail?>(null) }
    var retry by remember { mutableIntStateOf(0) }
    var message by remember { mutableStateOf("") }
    var reading by remember { mutableStateOf<ReadingStart?>(null) }
    var origin by remember { mutableStateOf("") }
    val chapters = rememberLazyGridState()

    LaunchedEffect(retry) {
        detail = null
        message = ""
        try {
            if (offline && retry == 0) {
                try {
                    detail = shelf.detail(selected.cardId, offline = true)
                    message = detail?.message.orEmpty()
                } catch (_: ViewerFailure) {
                    // Without a cached detail, try the computer again.
                }
            }
            val latest = shelf.detail(selected.cardId)
            detail = latest
            message = latest.message
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            detail = null
            message = when {
                e !is ViewerFailure -> "暂时无法取得详情"
                e.code == "gone" -> "这张卡片已失效，请返回书架刷新"
                else -> e.message
            }
        }
    }
    val active = reading
    if (active != null) {
        ReaderScreen(remote, tv, active, {
            if (reading === active) shelf.history.displayed(it)
        }) { reading = null }
        return
    }

    val card = detail?.card
    val inset = if (wide) 40.dp else 16.dp
    Column(Modifier.fillMaxSize().padding(horizontal = inset)) {
        Row(if (tv) Modifier.height(if (wide) 50.dp else 56.dp) else Modifier.heightIn(min = 56.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Tool(Symbol.Back, tv, action = back)
            val title = if (selected.seriesId.isEmpty()) "单本详情" else "系列详情"
            if (tv) Hint(title, Modifier.weight(1f))
            else Text(title, Modifier.weight(1f), style = MaterialTheme.typography.titleMedium)
            if (wide) Hint("确认  阅读       返回  书架")
        }
        if (message.isNotEmpty()) {
            Row(Modifier.fillMaxWidth().background(colors.surfaceVariant, corners).padding(start = 12.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Hint(message, Modifier.weight(1f))
                Tool(Symbol.Refresh, tv, request = tv) { retry++ }
            }
        }
        if (card == null) {
            if (message.isEmpty()) CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally)
                .padding(20.dp).then(if (tv) Modifier else Modifier.size(24.dp)))
            return@Column
        }
        val plan = shelf.history.plan(card)
        val first = card.members.first()
        var pending by remember(card) { mutableStateOf(tv && message.isEmpty()) }
        val target = origin.ifEmpty {
            when {
                plan.resume != null -> "resume"
                plan.start != null -> "start"
                else -> "chapter:" + first.bookId
            }
        }

        fun read(id: String, start: ReadingStart?) {
            if (start == null) return
            origin = id
            reading = start
        }

        val cover: @Composable (Modifier) -> Unit = { modifier ->
            val label = if (tv) modifier else modifier.semantics { contentDescription = "从头阅读《${card.title}》" }
            Cover(shelf, card.cover, card.title, message.isNotEmpty(), tv, label
                .press(tv, pending && target == "cover", plan.start != null, { pending = false }) {
                    read("cover", plan.start)
                })
        }
        val summary: @Composable (Modifier) -> Unit = { modifier ->
            Column(modifier, verticalArrangement = Arrangement.spacedBy(5.dp)) {
                if (tv) Text(if (card.seriesId.isEmpty()) "单本" else "系列", color = colors.primary,
                    fontSize = 13.sp, fontWeight = FontWeight.Bold)
                else if (card.seriesId.isNotEmpty()) Text("共 ${card.members.size} 章", color = colors.primary,
                    style = MaterialTheme.typography.bodySmall)
                Text(card.title, fontSize = if (wide) 26.sp else if (tv) 23.sp else 18.sp,
                    lineHeight = if (tv) 30.sp else 25.sp, fontWeight = FontWeight.Bold)
                val authors = card.members.flatMap(Member::authors).distinct().joinToString(" · ")
                if (authors.isNotEmpty()) Hint(authors)
                val groups = card.members.map(Member::group).distinct().filter(String::isNotEmpty)
                if (groups.isNotEmpty()) Hint(groups.joinToString(" · "))
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(32.dp)) {
            if (wide) cover(Modifier.fillMaxWidth(.245f).padding(top = 8.dp))
            LazyVerticalGrid(
                columns = GridCells.Fixed(if (wide && card.seriesId.isNotEmpty()) 3 else 1),
                state = chapters, modifier = Modifier.weight(1f),
                contentPadding = PaddingValues(top = 8.dp, bottom = 24.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                item(span = { GridItemSpan(maxLineSpan) }) {
                    Row(verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(if (tv) 18.dp else 14.dp)) {
                        if (!wide) cover(if (tv) Modifier.fillMaxWidth(.38f) else Modifier.width(108.dp))
                        summary(Modifier.weight(1f))
                    }
                }
                item(span = { GridItemSpan(maxLineSpan) }) {
                    val commands = Modifier.padding(vertical = 6.dp)
                    Row(if (tv) commands else commands.height(IntrinsicSize.Min),
                        horizontalArrangement = Arrangement.spacedBy(9.dp)) {
                        val seen = plan.lastRead != null
                        Command(tv, if (seen) "从头阅读" else "开始阅读", "",
                            Modifier.weight(1f), !seen, plan.start != null, pending && target == "start",
                            { pending = false }) { read("start", plan.start) }
                        if (seen) {
                            val next = plan.resume
                            val destination = when {
                                message.isNotEmpty() -> "暂时不可读"
                                next == null -> "等待更新"
                                card.seriesId.isEmpty() -> "第 ${next.page} 页"
                                else -> "${next.member.number()} · 第 ${next.page} 页"
                            }
                            Command(tv, "继续阅读", destination, Modifier.weight(1.6f), true,
                                next != null, pending && target == "resume", { pending = false }) {
                                read("resume", next)
                            }
                        }
                    }
                }
                item(span = { GridItemSpan(maxLineSpan) }) {
                    Text(if (card.seriesId.isEmpty()) "作品资料" else "章节",
                        fontSize = if (tv) 17.sp else 15.sp, fontWeight = FontWeight.Bold)
                }
                items(card.members, key = Member::bookId) { member ->
                    val id = "chapter:" + member.bookId
                    val isLast = member.registration == plan.lastRead?.registration
                    Row(Modifier.fillMaxWidth().press(tv, pending && target == id, enabled = tv || member.readable,
                        onFocus = { pending = false }) {
                        if (member.readable) read(id, ReadingStart(card.seriesId, member, manual = true))
                    }.background(when {
                        !tv -> if (isLast) colors.primaryContainer else colors.surface
                        wide || isLast -> colors.surfaceVariant
                        else -> Color.Transparent
                    }).padding(if (wide) 11.dp else if (tv) 8.dp else 12.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (!wide && card.seriesId.isNotEmpty()) {
                            Cover(shelf, member.cover, member.title, message.isNotEmpty(), tv, Modifier.width(44.dp))
                        }
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            Text(member.number(), fontWeight = FontWeight.Bold, fontSize = if (tv) 15.sp else 14.sp)
                            if (shelf.history.isRead(member)) {
                                val mark = if (isLast) "已读 · 上次阅读 · 第 ${plan.lastRead.page} 页" else "已读"
                                Text(mark, color = colors.primary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                            }
                            val names = listOf(member.title, member.subtitle).filter {
                                it.isNotBlank() && it != member.number() && it != card.title
                            }
                            if (names.isNotEmpty()) Hint(names.joinToString(" · "))
                            Hint(listOf(member.statusName(), member.group).filter { it.isNotBlank() }.joinToString(" · "))
                            if (!member.readable) {
                                Text(member.reason.ifEmpty { "暂时不可读" },
                                    color = if (tv) Color(0xFFFFD39C) else Color(0xFF92471D),
                                    fontSize = 13.sp, lineHeight = 18.sp)
                            }
                            if (member.series.isNotEmpty()) Hint(member.series.joinToString(" · "))
                            if (member.tags.isNotEmpty()) Hint(member.tags.joinToString("  ") { "#$it" })
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun Command(
    tv: Boolean, title: String, subtitle: String, modifier: Modifier,
    primary: Boolean, enabled: Boolean, focus: Boolean, onFocus: () -> Unit, action: () -> Unit,
) {
    val active = primary && enabled
    val background = if (active) colors.primary else colors.surfaceVariant
    val foreground = if (active) colors.onPrimary else if (enabled) colors.onSurface else colors.onSurfaceVariant
    val box = if (tv) modifier else modifier.fillMaxHeight()
    Column(box.press(tv, focus, enabled, onFocus, if (active) colors.onBackground else colors.primary, action)
        .background(background).heightIn(min = if (tv) 59.dp else 52.dp).padding(7.dp), verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally) {
        Text(title, color = foreground, fontWeight = FontWeight.Bold, fontSize = if (tv) 15.sp else 14.sp,
            textAlign = if (tv) TextAlign.Unspecified else TextAlign.Center)
        if (subtitle.isNotEmpty()) {
            Text(subtitle, color = foreground, fontSize = 12.sp, lineHeight = 17.sp, textAlign = TextAlign.Center)
        }
    }
}
