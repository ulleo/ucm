<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import type { BatchTagEdit, TreeNode } from './library'
import BatchTags from './BatchTags.vue'
import DirectorySeries from './DirectorySeries.vue'
import ListPager from './ListPager.vue'
import ListSort from './ListSort.vue'
import { orderedItems, useListPage, type ListOrder } from './listView'
import SeriesDetection from './SeriesDetection.vue'
import FetchTagsButton from './FetchTagsButton.vue'
import UiIcon from './UiIcon.vue'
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
const batchActions = shallowRef<HTMLElement>()
// Keep submission order without scanning the entire selection for each checkbox.
const selectedGIDs = computed(() => new Set(selected.value))

function select(gid: string, event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  if (checked === selectedGIDs.value.has(gid)) return
  selected.value = checked ? [...selected.value, gid] : selected.value.filter(id => id !== gid)
}

const summary = computed(() => {
  const counts = { pending: 0, organized: 0, packed: 0, error: 0 }
  const titles = new Map<string, { title: string; series: string; label: string }>()
  const titleCounts = new Map<string, number>()
  directorySize(props.node, (gid, book, parent) => {
    if (book.status) counts[book.status]++
    const series = parent === props.node ? '' : parent.name
    const label = series ? series + ' · ' + book.name : book.name
    titles.set(gid, { title: book.name, series, label })
    titleCounts.set(label, (titleCounts.get(label) ?? 0) + 1)
  })
  for (const [gid, item] of titles) {
    if (titleCounts.get(item.label)! > 1) item.label += ' · ' + gid
  }
  return { counts, titles }
})
const works = computed(() => summary.value.titles)
const fields = [
  { key: 'title', label: '显示名称' }, { key: 'series', label: '系列名称' },
  { key: 'gid', label: 'GID' }, { key: 'selected', label: '勾选状态' },
]
const order = ref<ListOrder>({ key: '', descending: false })
const ordered = computed(() => orderedItems([...works.value], order.value, ([gid, item], key) => {
  if (key === 'selected') return selectedGIDs.value.has(gid)
  if (key === 'gid') return gid
  return key === 'series' ? item.series : item.title
}))
const { page, pages, visible, list } = useListPage(ordered, order)
const downloads = computed(() => [...works.value.keys()].filter(gid => !gid.startsWith('local:')))
function organize() {
  const gids = selected.value.length ? [...selected.value] : [...works.value.keys()]
  tasks?.start(() => startOrganize(gids))
}

watch(works, current => { selected.value = selected.value.filter(gid => current.has(gid)) })
</script>

<template>
  <header class="shrink-0 space-y-2.5 px-4 py-3 [@media(max-height:640px)]:py-2">
    <section aria-label="目录统计">
      <div class="flex items-start justify-between gap-2">
        <h2 class="flex min-w-0 items-start gap-2 text-base font-semibold">
          <UiIcon name="folder" class="mt-0.5 size-5 text-teal-700" />
          <span class="line-clamp-2" :title="node.name">{{ node.name === '_unknown' ? '未分组' : node.name }}</span>
        </h2>
        <span class="shrink-0 text-sm leading-6 text-slate-600 tabular-nums">共 {{ works.size }} 本</span>
      </div>
      <dl class="mt-2 grid grid-cols-4 gap-1.5 text-xs">
        <div v-for="(state, key) in states" :key="key"
             class="flex flex-wrap items-center justify-center gap-x-1.5 rounded-md px-1 py-1.5" :class="state.color">
          <dt>{{ state.label }}</dt>
          <dd class="font-semibold tabular-nums">{{ summary.counts[key] }}</dd>
        </div>
      </dl>
    </section>
    <section v-if="writable && tasks && (downloads.length || grouped && works.size)"
             aria-labelledby="directory-actions" aria-describedby="directory-scope" class="directory-actions">
      <div class="flex flex-wrap items-center gap-1.5">
        <h3 id="directory-actions" class="mr-auto font-semibold">整个目录</h3>
        <FetchTagsButton v-if="downloads.length" :gids="downloads">刷新目录标签</FetchTagsButton>
        <button v-if="works.size && grouped" class="secondary" :disabled="tasks.running.value || !hasTarget()"
                :title="hasTarget() ? '按已保存的信息打包目录内全部漫画' : '请先在设置中选择目标目录'" @click="tasks.start(() => startBatchPack([...works.keys()]))">
          打包整个目录
        </button>
      </div>
      <p id="directory-scope" class="mt-1 text-xs leading-5 text-slate-600">
        不受目录树筛选和下方勾选影响。<template v-if="downloads.length">标签仅限 EhViewer。</template>
      </p>
    </section>
  </header>
  <template v-if="writable">
    <div class="flex shrink-0 flex-wrap items-center gap-2 border-y border-slate-200 bg-slate-50 px-4 py-1.5 text-xs">
      <h3 class="mr-auto font-semibold text-slate-700">目录内漫画</h3>
      <ListSort v-if="works.size" v-model="order" :fields="fields" label="目录内漫画" />
      <span aria-live="polite" class="font-medium tabular-nums" :class="selected.length ? 'text-teal-800' : 'text-slate-600'">
        已选 {{ selected.length }} 本
      </span>
      <div v-if="works.size" class="selection relative flex items-center border-l border-slate-200 pl-1">
        <button :disabled="selected.length === works.size" @click="selected = [...works.keys()]">全选</button>
        <button :disabled="!selected.length" @click="selected = []">清除选择</button>
        <button class="sr-only focus:not-sr-only focus:absolute focus:right-0 focus:bg-white focus:whitespace-nowrap"
                @click="batchActions?.focus()">跳到批量操作</button>
      </div>
    </div>
    <div ref="list" class="min-h-20 flex-1 overflow-auto px-2 py-1" role="group" aria-label="目录内漫画">
      <label v-for="[gid, item] in visible" :key="gid"
             class="flex cursor-pointer items-start gap-2.5 rounded-md px-2 py-2 hover:bg-slate-50 has-checked:bg-teal-50 has-checked:text-teal-950">
        <input type="checkbox" :checked="selectedGIDs.has(gid)" :value="gid" @change="select(gid, $event)"
               :aria-label="'选择' + item.label" class="mt-0.5 size-4 shrink-0 accent-teal-700">
        {{ item.label }}
      </label>
    </div>
    <ListPager v-if="pages > 1" :page="page" :pages="pages" label="目录内漫画"
               class="shrink-0 border-t border-slate-200 px-2 py-1" @change="page = $event" />
    <footer ref="batchActions" tabindex="-1" aria-label="批量操作"
            class="flex max-h-[45%] shrink-0 flex-wrap items-center gap-1.5 overflow-auto border-t border-slate-200 bg-slate-50 px-3 py-2.5 focus-visible:-outline-offset-2">
      <button v-if="tasks" :class="selected.length ? 'primary' : 'secondary'" :disabled="!works.size || tasks.running.value" @click="organize">
        {{ selected.length ? '整理所选' : '整理目录' }}
      </button>
      <BatchTags :count="selected.length" :disabled="!canWrite" :apply="edit => applyTags([...selected], edit)" @open="emit('openTags')" />
      <SeriesDetection v-if="grouped" :gids="selected.length ? selected : [...works.keys()]" :selected="!!selected.length" @done="selected = []" />
      <DirectorySeries v-if="grouped" :folder="node.name" :gids="selected" @done="selected = []" />
    </footer>
  </template>
</template>

<style scoped>
.selection button { padding: 0.25rem 0.375rem; font-size: inherit; color: var(--color-teal-800); }
.selection button:enabled:hover { background: var(--color-teal-100); }
.directory-actions :deep(button), footer :deep(button:not(dialog *)) {
  font-size: 0.8125rem;
  padding-inline: 0.625rem;
}
@container (width < 425px) {
  .directory-actions :deep(button), footer :deep(button:not(dialog *)) {
    font-size: 0.75rem;
    padding-inline: 0.4375rem;
  }
}
</style>
