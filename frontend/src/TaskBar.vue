<script setup lang="ts">
import { computed } from 'vue'
import { useTasks } from './tasks'
import PackProgressBar from './PackProgressBar.vue'
import SourceCandidates from './SourceCandidates.vue'

defineProps<{ canReview?: boolean }>()
defineEmits<{ connected: []; review: [] }>()
const { progress, error, running } = useTasks()!
const numbers = new Intl.NumberFormat('zh-CN')
const scanLabel = computed(() => {
  if (progress.value?.phase === 'scanning') return '扫描 EhViewer'
  if (progress.value?.phase === 'deep_scanning') return '深度校验'
  if (progress.value?.phase === 'target_scanning') return '扫描目标书库'
  if (progress.value?.phase === 'local_preview') return '扫描本地目录'
  if (progress.value?.phase === 'local_apply') return '处理本地漫画'
})
const scanCount = computed(() => {
  const task = progress.value
  if (!task) return
  if (task.total > 0) return `当前 ${numbers.format(task.current)} / ${numbers.format(task.total)} 项`
  if (task.phase === 'target_scanning' && task.current > 0) return `第 ${numbers.format(task.current)} 个 CBZ · 总数统计中`
})
</script>

<template>
  <section v-if="progress || error" aria-label="后台任务" class="flex shrink-0 items-start gap-3 border-b border-slate-200 bg-white px-(--gutter) py-2 text-[13px]">
    <div class="max-h-[min(25vh,11rem)] min-w-0 flex-1 overflow-auto wrap-anywhere">
      <p v-if="error" role="alert" class="text-rose-800">{{ error }}</p>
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
        </div>
      </div>
      <div v-else-if="progress?.status === 'running'" role="status" class="flex items-center gap-3 text-teal-800">
        <progress class="h-2 w-32 shrink-0 accent-teal-700" :value="progress.total && progress.phase !== 'packing' ? progress.current : undefined"
                  :max="progress.total || 1" aria-label="任务进度" />
        <span v-if="progress.total && (progress.phase !== 'packing' || progress.current < progress.total)" class="tabular-nums">{{ progress.current }} / {{ progress.total }}</span>
        <span class="truncate">{{ progress.message || '正在准备…' }}</span>
        <span class="ml-auto shrink-0 text-xs text-slate-500">退出前会等待任务完成</span>
      </div>
      <p v-else-if="progress?.status === 'failed'" role="alert" class="text-rose-800">
        <template v-if="scanLabel">{{ scanLabel }}{{ progress.phase === 'scanning' ? ' ' : '' }}失败 · </template>{{ progress.message }}
      </p>
      <div v-else-if="progress?.result" role="status" :class="{ 'py-1.5': progress.phase === 'local_preview' }">
        <p v-if="progress.phase === 'local_preview'" class="text-teal-800">
          「{{ progress.result.source_name }}」扫描完成 · 候选 {{ progress.result.total }} 本 · 新书 {{ progress.result.new }} 本
          <span v-if="progress.result.preview_warnings" class="text-amber-800"> · {{ progress.result.preview_warnings }} 条提示</span>
          · 尚未导入
        </p>
        <p v-else-if="progress.phase === 'local_apply'" class="text-teal-800">
          「{{ progress.result.source_name }}」已处理 {{ progress.result.total }} 本<template v-if="progress.result.new">，其中 {{ progress.result.new }} 本新书已加入「待整理」</template>。
        </p>
        <p v-else-if="progress.phase === 'packing'" :class="progress.result.failed ? 'text-rose-800' : 'text-teal-800'">
          打包 {{ progress.result.total }} 本 · 成功 {{ progress.result.success }} · 未变化跳过 {{ progress.result.skipped }} · 失败 {{ progress.result.failed }}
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
          <template v-if="progress.phase === 'deep_scanning'">深度校验完成 · CBZ 校验通过 {{ progress.result.verified ?? 0 }} 本 ·</template>
          扫描 EhViewer {{ progress.result.total }} 本 · 新增 {{ progress.result.new }} · 更新 {{ progress.result.updated }}
          · 清理 {{ progress.result.removed }} · 待重打 {{ progress.result.stale_packed }} · 恢复已入库 {{ progress.result.restored_packed }}
          <strong v-if="progress.result.source_conflicts" class="text-amber-900">
            · 因来源冲突跳过 {{ progress.result.source_conflicts }} 本，展开提示查看目录
          </strong>
        </p>
        <SourceCandidates v-if="progress.result.source_candidates?.length" :candidates="progress.result.source_candidates"
                          :disabled="running" @connected="$emit('connected')" />
        <details v-if="progress.result.errors?.length" class="mt-1 text-rose-800">
          <summary class="cursor-pointer">查看 {{ progress.result.errors.length }} 条失败原因</summary>
          <ul class="max-h-24 overflow-auto text-xs leading-5 wrap-anywhere">
            <li v-for="(message, i) in progress.result.errors" :key="i">{{ message }}</li>
          </ul>
        </details>
        <details v-if="progress.result.warnings?.length" class="mt-1 text-amber-900">
          <summary class="cursor-pointer">查看 {{ progress.result.warnings.length }} 条{{ progress.phase === 'packing' ? '警告' : '提示' }}</summary>
          <ul class="max-h-24 overflow-auto text-xs leading-5 wrap-anywhere"
              :class="{ 'whitespace-pre-wrap': scanLabel }">
            <li v-for="(warning, i) in progress.result.warnings" :key="i">{{ warning }}</li>
          </ul>
        </details>
      </div>
    </div>
    <button v-if="canReview && !running && progress?.phase === 'local_preview' && progress.status === 'completed'"
            class="primary shrink-0" aria-haspopup="dialog" @click="$emit('review')">查看预览</button>
    <button v-if="canReview && !running && progress?.phase === 'local_apply' && progress.status === 'failed'"
            class="secondary shrink-0" aria-haspopup="dialog" @click="$emit('review')">返回预览</button>
    <button v-if="!running" class="shrink-0 text-slate-600 hover:bg-slate-100" @click="progress = undefined; error = ''">关闭提示</button>
  </section>
</template>
