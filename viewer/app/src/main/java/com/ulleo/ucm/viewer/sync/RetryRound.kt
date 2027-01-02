package com.ulleo.ucm.viewer.sync

// The desktop returns cumulative receipts. A former failure is pending
// until this round gets a direct response, even if its reason is unchanged.
internal data class RetryRound(val single: String?, val gids: Set<String>, val failed: Set<String> = emptySet()) {
    fun pending(gid: String) = gid in gids && gid !in failed

    fun failure(result: SyncResult?): String? =
        result?.gid?.takeIf { !result.ok && pending(it) }

    fun failure(report: SyncReport, attempted: String?) = failure(report.results.singleOrNull()?.takeIf {
        report.state == "ready" && it.gid == attempted
    })

    fun recorded(gid: String?) = if (gid == null) this else copy(failed = failed + gid)
}

internal data class BookProgress(val total: Int, val succeeded: Int, val failed: Int, val retry: Boolean) {
    val processed get() = succeeded + failed
    val fraction get() = processed.toFloat() / total.coerceAtLeast(1)
    val label get() = if (retry) "本次重试" else "已处理"
    val detail get() = "$label $processed / $total 本 · 成功 $succeeded 本 · 失败 $failed 本"
}

internal fun SyncState.bookProgress(): BookProgress {
    val round = activeRetry
    if (round == null) {
        val done = success
        return BookProgress(books.size, done, results.size - done, false)
    }
    var done = 0
    var failures = 0
    for (gid in round.gids) {
        if (results[gid]?.ok == true) done++
        else if (gid in round.failed) failures++
    }
    return BookProgress(round.gids.size, done, failures, true)
}
