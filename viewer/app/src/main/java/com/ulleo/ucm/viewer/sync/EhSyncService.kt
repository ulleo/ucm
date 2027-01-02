package com.ulleo.ucm.viewer.sync

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.PowerManager
import com.ulleo.ucm.viewer.MainActivity
import com.ulleo.ucm.viewer.R
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

internal fun SyncState.notificationCommand(): String? = when {
    stopPending -> null
    phase == SyncPhase.Preparing -> "cancel"
    running -> "pause"
    unfinished -> "resume"
    else -> null
}

internal suspend fun StateFlow<SyncState>.clearEndedActions(clear: () -> Unit) {
    map { it.ended }.distinctUntilChanged().collect { if (it && value.ended) clear() }
}

class EhSyncControl : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        EhSync.get(context).notificationAction(intent.getStringExtra("batch"), intent.action)
    }
}

class EhSyncService : Service() {
    internal companion object {
        private const val id = 3201
        private const val channel = "eh-sync"
        fun dismiss(context: Context) = context.getSystemService(NotificationManager::class.java).cancel(id)

        // Pausing detaches the notification and stops this service. If an
        // idle reconciliation later ends the batch, the controller still
        // owns the now-obsolete resume action. Leave final receipts alone.
        fun removeIdleAction(context: Context) {
            val manager = context.getSystemService(NotificationManager::class.java)
            if (manager.activeNotifications.any { it.id == id && !it.notification.actions.isNullOrEmpty() })
                manager.cancel(id)
        }
    }

    private val scope = CoroutineScope(Dispatchers.Main.immediate + SupervisorJob())
    private val sync by lazy { EhSync.get(this) }
    private val manager by lazy { getSystemService(NotificationManager::class.java) }
    private lateinit var wake: PowerManager.WakeLock

    override fun onBind(intent: Intent?) = null

    override fun onCreate() {
        super.onCreate()
        manager.createNotificationChannel(NotificationChannel(channel, "EhViewer 同步", NotificationManager.IMPORTANCE_LOW))
        wake = getSystemService(PowerManager::class.java)
            .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "ucm:EhSync")
        wake.acquire(6 * 60 * 60 * 1000L)
        startForeground(id, notification(sync.state.value))
        scope.launch {
            sync.state.collect { state ->
                if (state.running) {
                    if (manager.areNotificationsEnabled()) manager.notify(id, notification(state))
                    // StateFlow conflates progress for fast metadata-only batches.
                    // Leave headroom for a pause or the final notification.
                    delay(750)
                } else {
                    // Leave a quiet progress/result notification with a user
                    // resume action, without keeping an idle dataSync service.
                    stopForeground(STOP_FOREGROUND_DETACH)
                    if (manager.areNotificationsEnabled() && (state.unfinished || state.ended)) manager.notify(id, notification(state))
                    else manager.cancel(id)
                    stopSelf()
                }
            }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int) = START_NOT_STICKY

    override fun onTimeout(startId: Int, fgsType: Int) {
        sync.pause()
        stopSelf()
    }

    override fun onDestroy() {
        scope.cancel()
        if (wake.isHeld) wake.release()
        super.onDestroy()
    }

    private fun notification(state: SyncState): Notification {
        val open = PendingIntent.getActivity(this, 0,
            Intent(this, MainActivity::class.java).setAction(EhSync.openAction).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_IMMUTABLE)
        val preparing = state.phase == SyncPhase.Preparing
        val books = state.bookProgress()
        val progress = if (preparing) state.prepared else books.processed
        val total = if (preparing) state.selected.size else books.total
        val action = state.notificationCommand()
        val title = when (state.phase) {
            SyncPhase.Preparing, SyncPhase.Sending -> state.action.ifEmpty { "同步中" }
            SyncPhase.Waiting -> if (books.retry) "核对重试清单" else "等待确认"
            SyncPhase.Offline -> "等待重新连接"
            SyncPhase.Paused -> if (state.stopPending) "终止待保存" else "已暂停"
            SyncPhase.Stopped -> "已终止"
            SyncPhase.Done -> "已结束"
            else -> "准备中"
        }
        val exporting = state.phase == SyncPhase.Sending && !state.exportReady && state.databaseBytes > 0
        val detail = when {
            preparing -> "已核对 $progress / $total 本 · 已读取 ${byteLabel(state.preparedBytes)}"
            exporting -> "导出库 ${byteLabel(state.exportUploading)} / ${byteLabel(state.databaseBytes)}"
            state.stopPending -> "传输已停止，点击重试保存终止记录"
            total == 0 -> if (state.exportReady) "导出库已更新" else "仅更新导出库"
            else -> books.detail
        }
        val builder = Notification.Builder(this, channel)
            .setSmallIcon(R.drawable.viewer_mark)
            .setContentIntent(open)
            .setContentTitle("EhViewer 同步 · $title")
            .setContentText(detail)
            .setOnlyAlertOnce(true)
            .setOngoing(state.running)
            .setAutoCancel(!state.running)
        if (state.running && Build.VERSION.SDK_INT >= Build.VERSION_CODES.S)
            builder.setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE)
        if (action != null) {
            val batch = sync.currentBatch
            val control = PendingIntent.getBroadcast(this, batch.hashCode(),
                Intent(this, EhSyncControl::class.java).setAction(action).putExtra("batch", batch),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            if (exporting) builder.setProgress(100, (state.exportUploading * 100 / state.databaseBytes).toInt(), false)
            else builder.setProgress(total, progress, state.phase == SyncPhase.Waiting && !books.retry || total == 0)
            val label = when (action) {
                "cancel" -> "取消准备"
                "pause" -> "暂停"
                else -> "继续"
            }
            builder.addAction(Notification.Action.Builder(null, label, control).build())
        }
        return builder.build()
    }
}
