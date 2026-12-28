<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import type { BatchTagEdit, TreeNode } from './library'
import BatchTags from './BatchTags.vue'
import DirectorySeries from './DirectorySeries.vue'
import SeriesDetection from './SeriesDetection.vue'
import FetchTagsButton from './FetchTagsButton.vue'
import { startBatchPack, startOrganize } from './taskApi'
import { useTasks } from './tasks'
import { useLibraryViews } from './editor'
import { states } from './status'
import { directorySize } from './tree'

const tasks = useTasks()
const { writable, canWrite, hasTarget } = useLibraryViews()
const props = defineProps<{
  node: TreeNode
  applyTags: (gids: string[], edit: BatchTagEdit) => Promise<void>
}>()
const emit = defineEmits<{ openTags: [] }>()
const grouped = computed(() => props.node.name !== '待整理' && props.node.name !== '_unknown')
const selected = shallowRef<string[]>([])
// Keep submission order without scanning the entire selection for each checkbox.
const selectedGIDs = computed(() => new Set(selected.value))

function select(gid: string, event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  if (checked === selectedGIDs.value.has(gid)) return
  selected.value = checked ? [...selected.value, gid] : selected.value.filter(id => id !== gid)
}

const summary = computed(() => {
  const counts = { pending: 0, organized: 0, packed: 0, error: 0 }
  const titles = new Map<string, string>()
  const titleCounts = new Map<string, number>()
  directorySize(props.node, (gid, book, parent) => {
    if (book.status) counts[book.status]++
    const title = parent === props.node ? book.name : parent.name + ' · ' + book.name
    titles.set(gid, title)
    titleCounts.set(title, (titleCounts.get(title) ?? 0) + 1)
  })
  for (const [gid, title] of titles) {
    if (titleCounts.get(title)! > 1) titles.set(gid, title + ' · ' + gid)
  }
  return { counts, titles }
})
const works = computed(() => summary.value.titles)
const downloads = computed(() => [...works.value.keys()].filter(gid => !gid.startsWith('local:')))
function organize() {
  const gids = selected.value.length ? [...selected.value] : [...works.value.keys()]
  tasks?.start(() => startOrganize(gids))
}

watch(works, current => { selected.value = selected.value.filter(gid => current.has(gid)) })
</script>

<template>
  <section aria-label="目录统计" class="@container mt-3 flex flex-wrap items-center gap-2 text-sm text-slate-600">
    <p class="shrink-0 tabular-nums">共 {{ works.size }} 本</p>
    <dl class="grid grow basis-52 grid-cols-4 gap-1.5 text-center">
      <div v-for="(state, key) in states" :key="key"
           class="flex flex-col items-center justify-center rounded-lg py-1.5 @md:flex-row @md:gap-1.5" :class="state.color">
        <dt class="text-xs">{{ state.label }}</dt>
        <dd class="font-semibold tabular-nums">{{ summary.counts[key] }}</dd>
      </div>
    </dl>
  </section>
  <div v-if="writable" class="mt-4 text-sm">
    <section v-if="tasks && (downloads.length || grouped && works.size)" aria-labelledby="directory-actions" aria-describedby="directory-scope"
             class="rounded-lg border border-slate-200 bg-slate-50 p-3">
      <h3 id="directory-actions" class="font-semibold">整个目录</h3>
      <p id="directory-scope" class="mt-1 text-xs leading-5 text-slate-600">
        目录操作不受目录树筛选和下方勾选影响。<template v-if="downloads.length">只刷新 EhViewer 标签。</template>
      </p>
      <div class="mt-2 flex flex-wrap gap-2">
        <FetchTagsButton v-if="downloads.length" :gids="downloads">刷新目录标签</FetchTagsButton>
        <button v-if="works.size && grouped" class="secondary" :disabled="tasks.running.value || !hasTarget()"
                :title="hasTarget() ? '按已保存的信息打包目录内全部漫画' : '请先在设置中选择目标目录'" @click="tasks.start(() => startBatchPack([...works.keys()]))">
          打包整个目录
        </button>
      </div>
    </section>
    <div class="mt-3 flex flex-wrap items-center gap-2">
      <h3 class="mr-auto font-semibold">目录内漫画</h3>
      <span aria-live="polite" class="tabular-nums" :class="selected.length ? 'text-teal-700' : 'text-slate-600'">
        已选 {{ selected.length }} 本
      </span>
      <button v-if="works.size" class="text-teal-800" @click="selected = selected.length ? [] : [...works.keys()]">
        {{ selected.length ? '清除选择' : '全选' }}
      </button>
    </div>
    <div class="my-2 flex flex-wrap items-center gap-2">
      <button v-if="tasks" :class="selected.length ? 'primary' : 'secondary'" :disabled="!works.size || tasks.running.value" @click="organize">
        {{ selected.length ? '整理所选' : '整理目录' }}
      </button>
      <BatchTags :count="selected.length" :disabled="!canWrite" :apply="edit => applyTags([...selected], edit)" @open="emit('openTags')" />
      <SeriesDetection v-if="grouped" :gids="selected.length ? selected : [...works.keys()]" :selected="!!selected.length" @done="selected = []" />
      <DirectorySeries v-if="grouped" :folder="node.name" :gids="selected" @done="selected = []" />
    </div>
    <label v-for="[gid, title] in works" :key="gid"
           class="flex cursor-pointer items-center gap-2.5 border-t border-slate-100 px-2 py-2.5 wrap-anywhere hover:bg-slate-50 has-checked:bg-teal-50">
      <input type="checkbox" :checked="selectedGIDs.has(gid)" :value="gid" @change="select(gid, $event)"
             :aria-label="'选择' + title" class="size-4 shrink-0 accent-teal-700">
      {{ title }}
    </label>
  </div>
</template>
