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
  filtered: boolean
  treeUnavailable: boolean
  applyTags: (gids: string[], edit: BatchTagEdit) => Promise<void>
}>()
const emit = defineEmits<{ openTags: []; repack: [] }>()
const grouped = computed(() => props.node.name !== '待整理' && props.node.name !== '_unknown')
const selected = shallowRef<string[]>([])
defineExpose({ selected })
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
  <header class="directory-head grid shrink-0 items-center gap-3">
    <section aria-label="目录统计" class="min-w-0">
      <div class="flex items-start justify-between gap-2">
        <h2 class="flex min-w-0 items-start gap-2 text-base font-semibold">
          <UiIcon name="folder" class="mt-0.5 size-5 text-teal-700" />
          <span class="line-clamp-2" :title="node.name">{{ node.name === '_unknown' ? '未分组' : node.name }}</span>
        </h2>
        <span class="shrink-0 text-sm leading-6 text-slate-600 tabular-nums">共 {{ works.size }} 本</span>
      </div>
      <dl class="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-600">
        <div v-for="(state, key) in states" :key="key"
             class="flex items-center gap-1">
          <dt class="flex items-center gap-1">
            <span aria-hidden="true" class="size-1.5 rounded-full bg-current! opacity-75" :class="state.color"></span>
            {{ state.label }}
          </dt>
          <dd class="font-semibold text-slate-800 tabular-nums">{{ summary.counts[key] }}</dd>
        </div>
      </dl>
    </section>
    <section v-if="writable && tasks && (downloads.length || grouped && works.size)"
             aria-labelledby="directory-actions" aria-describedby="directory-scope" class="directory-actions">
      <div class="flex flex-wrap items-center gap-1.5">
        <h3 id="directory-actions" class="mr-auto text-xs font-semibold text-slate-600">整个目录</h3>
        <FetchTagsButton v-if="downloads.length" :gids="downloads">刷新目录标签</FetchTagsButton>
        <button v-if="works.size && grouped" class="secondary" :disabled="tasks.running.value || !hasTarget()"
                :title="hasTarget() ? '按已保存的信息打包目录内全部漫画' : '请先在设置中选择目标目录'" @click="tasks.start(() => startBatchPack([...works.keys()]))">
          <UiIcon name="box" class="size-4" />打包整个目录
        </button>
      </div>
      <p id="directory-scope" class="mt-1 text-xs text-slate-600">
        不受目录树筛选和下方勾选影响。<template v-if="downloads.length">标签仅限 EhViewer。</template>
      </p>
    </section>
  </header>
  <template v-if="writable">
    <div class="selection-bar flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-y border-slate-200 bg-(--rail) py-1.5 text-xs">
      <h3 class="mr-auto font-semibold text-slate-700">目录内漫画</h3>
      <ListSort v-if="works.size" v-model="order" :fields="fields" label="目录内漫画" />
      <div class="selection relative flex flex-wrap items-center">
        <span aria-live="polite" class="mr-1 font-semibold tabular-nums" :class="selected.length ? 'text-teal-800' : 'text-slate-600'">
          已选 {{ selected.length }} 本
        </span>
        <template v-if="works.size">
          <button :aria-describedby="pages > 1 || filtered ? 'directory-selection-scope' : undefined"
                  :disabled="selected.length === works.size" @click="selected = [...works.keys()]">全选</button>
          <button :disabled="!selected.length" @click="selected = []">清除选择</button>
          <span v-if="pages > 1 || filtered" id="directory-selection-scope" class="ml-auto pl-1.5 text-slate-500">
            全选<template v-if="pages > 1">覆盖全部 {{ pages }} 页</template><template v-if="filtered">{{ pages > 1 ? '，' : '' }}含树中隐藏项</template>
          </span>
          <button class="sr-only focus:not-sr-only focus:absolute focus:right-0 focus:bg-white focus:whitespace-nowrap"
                  @click="batchActions?.focus()">跳到批量操作</button>
        </template>
      </div>
    </div>
    <div ref="list" class="min-h-20 flex-1 overflow-auto px-2 py-1 [@media(max-height:640px)]:min-h-11" role="group" aria-label="目录内漫画">
      <label v-for="[gid, item] in visible" :key="gid"
             class="flex cursor-pointer items-start gap-2.5 rounded-md px-2 py-2 hover:bg-slate-50 has-checked:bg-(--tint) has-checked:text-teal-950">
        <input type="checkbox" :checked="selectedGIDs.has(gid)" :value="gid" @change="select(gid, $event)"
               :aria-label="'选择' + item.label" class="mt-0.5 size-4 shrink-0 accent-teal-700">
        {{ item.label }}
      </label>
    </div>
    <ListPager v-if="pages > 1" :page="page" :pages="pages" label="目录内漫画"
               class="shrink-0 border-t border-slate-200 px-2 py-1" @change="page = $event" />
    <footer ref="batchActions" tabindex="-1" aria-label="批量操作"
            class="flex max-h-[45%] shrink-0 flex-wrap items-center gap-1.5 overflow-auto border-t border-slate-200 bg-(--rail) py-2.5 focus-visible:-outline-offset-2">
      <button v-if="tasks" :class="selected.length ? 'primary' : 'secondary'" :disabled="!works.size || tasks.running.value" @click="organize">
        {{ selected.length ? '整理所选' : '整理目录' }}
      </button>
      <button v-if="tasks && selected.length" class="secondary" aria-haspopup="dialog" :disabled="treeUnavailable || !canWrite || !hasTarget()"
              :title="hasTarget() ? '只重打所选中符合目录树筛选的漫画' : '请先选择目标目录'" @click="emit('repack')">重打所选</button>
      <BatchTags :count="selected.length" :disabled="!canWrite" :apply="edit => applyTags([...selected], edit)" @open="emit('openTags')" />
      <div v-if="grouped" class="series-actions flex min-w-0 flex-wrap items-center gap-1.5">
        <SeriesDetection :gids="selected.length ? selected : [...works.keys()]" :selected="!!selected.length" @done="selected = []" />
        <DirectorySeries :folder="node.name" :gids="selected" @done="selected = []" />
      </div>
    </footer>
  </template>
</template>

<style scoped>
.directory-head, .selection-bar, footer { padding-inline: 1rem; }
.directory-head { padding-block: 1rem; }
.selection { border-left: 1px solid var(--color-slate-200); padding-left: 0.75rem; }
.selection button { padding: 0.25rem 0.375rem; font-size: inherit; color: var(--color-teal-800); }
.selection button:enabled:hover { background: var(--tint); }
.series-actions { margin-left: auto; }
.series-actions:has(> fieldset :is(input, select)) { display: contents; }
.directory-actions :deep(button), footer :deep(button:not(dialog *)) {
  font-size: 0.8125rem;
  padding-inline: 0.625rem;
}
@container (width >= 660px) {
  .directory-head { grid-template-columns: minmax(0, 1fr) auto; gap: 1.25rem; }
  .directory-actions { border-left: 1px solid var(--color-slate-200); padding-left: 1.25rem; }
}
@container (width < 620px) {
  .selection:has(#directory-selection-scope) { width: 100%; border: 0; padding: 0; }
}
@container (width < 450px) {
  .selection { width: 100%; border: 0; padding: 0; }
}
@container (width < 550px) {
  .series-actions { width: 100%; }
}
@container (width < 425px) {
  .directory-head, .selection-bar, footer { padding-inline: 0.75rem; }
  .directory-head dl { column-gap: 0.625rem; }
  .directory-actions :deep(button), footer :deep(button:not(dialog *)) {
    font-size: 0.75rem;
    padding-inline: 0.4375rem;
  }
}
@media (max-height: 640px) {
  .directory-head { padding-block: 0.5rem; row-gap: 0.375rem; }
  .directory-head dl { margin-top: 0.25rem; }
  .selection-bar { padding-block: 0.25rem; row-gap: 0; }
  .directory-actions :deep(button), footer :deep(button:not(dialog *)) { min-height: 1.875rem; padding-block: 0.25rem; }
  footer { padding-block: 0.375rem; }
}
</style>
