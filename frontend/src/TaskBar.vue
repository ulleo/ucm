<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { scanLabels, useTasks } from './tasks'
import PackProgressBar from './PackProgressBar.vue'
import TaskIssues from './TaskIssues.vue'
import TaskRemaining from './TaskRemaining.vue'
import SourceCandidates from './SourceCandidates.vue'
import { size, sizeChange, stopWebPTask } from './webp'

const props = defineProps<{ canReview?: boolean; hasTarget?: boolean; hasInventory?: boolean }>()
defineEmits<{ connected: []; review: []; webp: []; detail: [gid: string] }>()
const { progress, running, issues, alerts } = useTasks()!
const webp = computed(() => progress.value?.result?.webp)
const sourceWebP = computed(() => progress.value?.result?.source_webp)
const webPAction = computed(() => {
  if (!props.hasTarget || running.value) return
  const phase = progress.value?.phase
  if (phase === 'webp_inventory') return props.hasInventory ? '查看盘点' : '重新盘点'
  if (phase === 'webp_trial' || phase === 'webp_convert') return props.hasInventory ? '返回选择' : '重新盘点'
})
const net = computed(() => {
  const summary = webp.value
  if (!summary) return ''
  const saved = summary.before_bytes - summary.after_bytes - summary.backup_bytes
  if (!saved) return '净占用不变'
  return (saved > 0 ? '净节省 ' : '净增加 ') + size(Math.abs(saved))
})
const stopping = ref(false)
const stoppable = computed(() => {
  const task = progress.value
  if (task?.status === 'running' && ['webp_trial', 'webp_convert'].includes(task.phase)) return task.task_id
})
watch(stoppable, () => {
  stopping.value = !!progress.value?.stopping
}, { immediate: true })
async function stop() {
  const id = stoppable.value
  if (!id || stopping.value) return
  stopping.value = true
  try {
    if (!await stopWebPTask(id)) throw new Error('未能停止，请核对最新进度。')
  } catch (cause) {
    if (stoppable.value !== id) return
    stopping.value = false
    alerts.add(`${scanLabel.value}停止失败 · ` + (cause instanceof Error ? cause.message : '请重试。'))
  }
}
const numbers = new Intl.NumberFormat('zh-CN')
const scanLabel = computed(() => progress.value && scanLabels[progress.value.phase])
const returnToPreview = computed(() => props.canReview && progress.value?.phase === 'local_apply' && progress.value.status === 'failed')
const hasCurrent = computed(() => progress.value && (progress.value.status !== 'failed' || !!webPAction.value || returnToPreview.value))
const scanCount = computed(() => {
  const task = progress.value
  if (!task) return
  if (task.total > 0) return `当前 ${numbers.format(task.current)} / ${numbers.format(task.total)} 项`
  if ((task.phase === 'target_scanning' || task.phase.startsWith('webp_')) && task.current > 0) return `第 ${numbers.format(task.current)} 个 CBZ · 总数统计中`
})
const archiveSummary = computed(() => {
  const task = progress.value
  if (!task?.result || !['scanning', 'deep_scanning', 'local_preview'].includes(task.phase)) return
  const result = task.result
  const counts: string[] = []
  if (task.phase === 'deep_scanning' && (result.ehv_archives !== undefined || result.local_archives !== undefined)) {
    counts.push(`已登记 EhViewer ${result.ehv_archives ?? 0} 本、本地 ${result.local_archives ?? 0} 本`)
  }
  if (task.phase === 'deep_scanning' || result.verified) counts.push(`完整校验通过 ${result.verified ?? 0} 本`)
  if (result.missing) counts.push(`缺包 ${result.missing} 本`)
  if (result.stale_packed) counts.push(`退回「已整理」${result.stale_packed} 本`)
  if (result.restored_packed) counts.push(`恢复「已入库」${result.restored_packed} 本`)
  if (result.unverified) counts.push(`未核验 ${result.unverified} 本`)
  return counts.join(' · ')
})
</script>

<template>
  <section v-if="hasCurrent || issues.size || alerts.size" aria-label="后台任务" class="flex shrink-0 items-start gap-3 border-b border-slate-200 bg-white px-(--gutter) py-2 text-[13px]">
    <div class="max-h-[min(25vh,11rem)] min-w-0 flex-1 overflow-auto wrap-anywhere">
      <PackProgressBar v-if="progress?.status === 'running' && progress.packing"
                       :pack="progress.packing" :total="progress.total" />
      <div v-else-if="progress?.status === 'running' && scanLabel"
           role="status" class="space-y-1.5 text-teal-800">
        <div class="flex items-center gap-3">
          <strong class="shrink-0">{{ scanLabel }}</strong>
          <span class="min-w-0 truncate" :title="progress.message">{{ progress.message || '正在准备…' }}</span>
          <span class="ml-auto shrink-0 text-xs text-slate-500">可继续浏览 · 退出前会等待任务完成</span>
        </div>
        <div class="flex min-h-4 items-center gap-3">
          <progress aria-label="任务进度" :aria-valuetext="scanCount" class="h-2 min-w-0 flex-1 accent-teal-700"
                    :value="progress.total ? progress.current : undefined" :max="progress.total || 1" />
          <span v-if="scanCount" class="shrink-0 text-xs font-medium whitespace-nowrap tabular-nums">{{ scanCount }}</span>
          <TaskRemaining v-if="!stopping" :end="progress.estimated_end_ms" />
        </div>
      </div>
      <div v-else-if="progress?.status === 'running'" role="status" class="flex items-center gap-3 text-teal-800">
        <progress class="h-2 w-32 shrink-0 accent-teal-700" :value="progress.total && progress.phase !== 'packing' ? progress.current : undefined"
                  :max="progress.total || 1" aria-label="任务进度" />
        <span v-if="progress.total && (progress.phase !== 'packing' || progress.current < progress.total)" class="shrink-0 tabular-nums">{{ progress.current }} / {{ progress.total }}</span>
        <TaskRemaining :end="progress.estimated_end_ms" />
        <span class="truncate">{{ progress.message || '正在准备…' }}</span>
        <span class="ml-auto shrink-0 text-xs text-slate-500">退出前会等待任务完成</span>
      </div>
      <div v-else-if="progress?.status === 'completed' && progress.result" role="status" :class="{ 'py-1.5': progress.phase === 'local_preview' }">
        <p v-if="progress.phase === 'webp_inventory'" class="py-1.5 text-teal-800">
          WebP 盘点完成 · 已检查 {{ progress.result.total }} 本已入库作品
        </p>
        <p v-else-if="webp && progress.phase === 'webp_restore'" class="text-teal-800">
          还原 WebP 转换备份完成 · 已恢复 CBZ 和工作库登记 · 备份已保留 · 用时 {{ webp.elapsed_ms / 1000 }} 秒
        </p>
        <div v-else-if="webp" class="space-y-1 tabular-nums">
          <p :class="progress.result.errors?.length ? 'text-rose-800' : 'text-teal-800'">
            <strong>{{ scanLabel }}{{ webp.stopped ? '已停止' : '完成' }}</strong>
            · 成功 {{ progress.result.success }} · 跳过 {{ progress.result.skipped }} · 失败 {{ progress.result.failed }}
            <span v-if="webp.stopped"> · 未处理 {{ progress.result.total - progress.result.success - progress.result.skipped - progress.result.failed }}</span>
            · 保留原图 {{ webp.retained_pages }} 页 · 用时 {{ webp.elapsed_ms / 1000 }} 秒
          </p>
          <p class="text-slate-600">
            <span v-if="webp.before_bytes">
              包体 {{ size(webp.before_bytes) }} → {{ size(webp.after_bytes) }}（{{ sizeChange(webp.before_bytes, webp.after_bytes) }}）
            </span>
            <span v-if="progress.phase === 'webp_trial'">仅试转，未写入书库</span>
            <span v-if="progress.phase === 'webp_convert'">新增备份 {{ size(webp.backup_bytes) }} · {{ net }}</span>
          </p>
          <p v-if="webp.backup_dir" class="select-text text-slate-600">备份位置 · {{ webp.backup_dir }}</p>
        </div>
        <p v-else-if="progress.phase === 'local_preview'" class="text-teal-800">
          「{{ progress.result.source_name }}」快速扫描完成 · 候选 {{ progress.result.total }} 本 · 新书 {{ progress.result.new }} 本 · 尚未导入
          <span v-if="progress.result.preview_warnings" class="text-amber-800"> · 预览中有 {{ progress.result.preview_warnings }} 条提示</span>
        </p>
        <p v-else-if="progress.phase === 'local_apply'" class="text-teal-800">
          「{{ progress.result.source_name }}」已处理 {{ progress.result.total }} 本<template v-if="progress.result.new">，其中 {{ progress.result.new }} 本新书已加入「待整理」</template>。
        </p>
        <p v-else-if="progress.phase === 'packing'" :class="progress.result.failed ? 'text-rose-800' : 'text-teal-800'">
          打包 {{ progress.result.total }} 本 · 成功 {{ progress.result.success }} · 未变化跳过 {{ progress.result.skipped }} · 失败 {{ progress.result.failed }}
          <span v-if="progress.result.force_color"> · 强制转换 {{ progress.result.forced_color_pages ?? 0 }} 页</span>
        </p>
        <p v-else-if="progress.phase === 'fetching_tags'" class="text-teal-800">
          拉取标签 {{ progress.result.total }} 本 · 成功 {{ progress.result.fetched }} · 跳过 {{ progress.result.skipped }}
        </p>
        <p v-else-if="progress.phase === 'organizing'" class="text-teal-800">
          整理 {{ progress.result.total }} 本 · 成功 {{ progress.result.success }} · 失败 {{ progress.result.failed }}
        </p>
        <p v-else-if="progress.phase === 'target_scanning'" class="text-teal-800">
          扫描目标书库完成 · 发现 {{ progress.result.total }} 个 CBZ · 完整校验通过 {{ progress.result.verified ?? 0 }}
          · 恢复或补录 {{ progress.result.new }} · 跟随移动 {{ progress.result.moved ?? 0 }}
          · 缺包 {{ progress.result.missing ?? 0 }} · 未核验 {{ progress.result.unverified ?? 0 }} 处 · 需核对 {{ progress.result.review ?? 0 }}
        </p>
        <p v-else class="text-teal-800">
          {{ progress.phase === 'deep_scanning' ? '深度扫描' : '快速扫描' }}完成 · 同步 EhViewer {{ progress.result.total }} 本
          · 新增 {{ progress.result.new }} · 更新 {{ progress.result.updated }} · 清理 {{ progress.result.removed }}
          <strong v-if="progress.result.source_conflicts" class="text-amber-900">
            · 因来源冲突跳过 {{ progress.result.source_conflicts }} 本<template v-if="issues.get(progress.phase)?.warnings.size">，展开提示查看目录</template>
          </strong>
        </p>
        <p v-if="archiveSummary" :class="progress.result.stale_packed || progress.result.unverified || progress.result.missing ? 'text-amber-800' : 'text-teal-800'">
          CBZ 核验 · {{ archiveSummary }}
        </p>
        <p v-if="sourceWebP" :class="sourceWebP.damaged || sourceWebP.unverified ? 'text-amber-800' : 'text-teal-800'">
          原件 WebP · 已检查 {{ sourceWebP.checked }} 页 · 损坏 {{ sourceWebP.damaged }} 页 · 未核验 {{ sourceWebP.unverified }} 项
        </p>
        <SourceCandidates v-if="progress.result.source_candidates?.length" :candidates="progress.result.source_candidates"
                          :disabled="running" @connected="$emit('connected')" />
      </div>
      <TaskIssues v-if="issues.size || alerts.size" @detail="$emit('detail', $event)" />
    </div>
    <button v-if="stoppable" class="secondary shrink-0" :disabled="stopping"
            title="当前一本完成后停止，已完成的作品不会撤回" @click="stop">
      {{ stopping ? '当前一本完成后停止' : '安全停止' }}
    </button>
    <button v-if="webPAction" class="secondary shrink-0" :aria-haspopup="hasInventory ? 'dialog' : undefined"
            @click="$emit('webp')">{{ webPAction }}</button>
    <button v-if="canReview && !running && progress?.phase === 'local_preview' && progress.status === 'completed'"
            class="primary shrink-0" aria-haspopup="dialog" @click="$emit('review')">查看预览</button>
    <button v-if="!running && returnToPreview"
            class="secondary shrink-0" aria-haspopup="dialog" @click="$emit('review')">返回预览</button>
    <button v-if="!running && hasCurrent" class="shrink-0 text-slate-600 hover:bg-slate-100" @click="progress = undefined">关闭提示</button>
  </section>
</template>
