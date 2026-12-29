<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { recordView } from './bridge'
import { searchByTag, searchManga, searchSorted, searchSource, type Page, type Tag, type TagKey } from './library'
import type { ListOrder } from './listView'
import { localSources, type LocalSource } from './local'
import { provideLibraryViews, tagHeading, tagLabel } from './editor'
import { states } from './status'
import type { TreeFilters } from './tree'
import MangaTree from './MangaTree.vue'
import MangaDetail from './MangaDetail.vue'
import MangaList from './MangaList.vue'
import UiIcon from './UiIcon.vue'

defineEmits<{ sources: [] }>()
const props = defineProps<{ initial: Page; noTarget?: boolean; disableWebp?: boolean; canAddSource?: boolean }>()
const page = ref(props.initial)
const status = ref<keyof typeof states | ''>('')
const appliedStatus = ref(status.value)
const sources = shallowRef<LocalSource[]>([])
const sourceChoices = computed(() => {
  const counts = new Map<string, number>()
  for (const { name } of sources.value) counts.set(name, (counts.get(name) ?? 0) + 1)
  return sources.value.map(({ id, name, root }) => ({
    id, root, label: '本地 · ' + name + (counts.get(name)! > 1 ? ' · ' + root : ''),
  }))
})
const source = ref('')
const appliedSource = ref('')
const title = ref('')
const appliedTitle = ref('')
const appliedOrder = shallowRef<ListOrder>({ key: '', descending: false })
const listKey = computed(() => JSON.stringify([page.value.page, appliedSource.value, appliedStatus.value, appliedTitle.value, appliedOrder.value]))
const list = ref<InstanceType<typeof MangaList>>()
let listPosition = 0
const tagFilter = ref<{ key: TagKey; label: string }>()
const changingTag = ref(false)
const tree = ref(false)
const treeFilters = ref<TreeFilters>({ keyword: '', status: '' })
const focusGid = ref('')
const selected = ref('')
const busy = ref(false)
const error = ref('')
const counters = {
  total: { label: '全部漫画', color: 'text-slate-800' },
  ...states,
}
const searchHint = '完整 GID、原标题、日文标题、整理后标题，或作者、社团、Cosplayer 等标签的原名或译名'
let request = 0

let query = { number: page.value.page, keyword: '', keepDetail: true, order: appliedOrder.value }
const views = provideLibraryViews(!!props.initial.writable, () => search(query.number, query.keyword, query.keepDetail),
  () => !props.noTarget, () => !props.disableWebp)

defineExpose({ refresh: views.refresh, refreshSources, draftCount: views.draftCount, showDetail })

onMounted(async () => {
  if (!props.initial.writable && !props.initial.total) return
  const initial = sources.value
  try {
    const loaded = await localSources()
    if (sources.value === initial) sources.value = loaded
  } catch {
    // A legacy read-only library may lack configuration. Type filters still work.
  }
})

function availableSource(id: string) {
  return !id || id === 'local' || id === 'ehv' || sources.value.some(s => s.id === id) ? id : ''
}

function refreshSources(next: LocalSource[]) {
  sources.value = next
  source.value = availableSource(source.value)
  return views.refresh()
}

watch([listKey, tagFilter], () => { listPosition = 0 })
watch(tree, active => {
  recordView(active ? 'TreeView' : 'ListView')
  const scroller = list.value?.scroller
  if (!active && scroller) scroller.scrollTop = listPosition
}, { flush: 'post' })
watch(treeFilters, (_, __, onCleanup) => {
  const timer = window.setTimeout(() => recordView('TreeFilter'), 300)
  onCleanup(() => window.clearTimeout(timer))
}, { deep: true })

function loadPage(number: number, keyword: string, order: ListOrder) {
  const tag = tagFilter.value?.key
  if (order.key) return searchSorted(number, keyword, status.value, source.value, tag, order)
  if (source.value) return searchSource(number, keyword, status.value, source.value, tag)
  if (tag) return searchByTag(number, tag, status.value)
  return searchManga(number, keyword, status.value)
}

async function search(requestedPage = 1, keyword = title.value, keepDetail = false, order = query.order) {
  // A removed source can leave the previous page visible until a refresh succeeds.
  const number = source.value === appliedSource.value ? requestedPage : 1
  query = { number, keyword, keepDetail, order }
  const current = ++request
  busy.value = true
  error.value = ''
  try {
    const result = await loadPage(number, keyword, order)
    if (current !== request) return
    if (!query.keepDetail) selected.value = ''
    query = { number: result.page, keyword, keepDetail: true, order }
    page.value = result
    appliedOrder.value = order
    appliedStatus.value = status.value
    appliedSource.value = source.value
    appliedTitle.value = keyword
    changingTag.value = false
  } catch (cause) {
    if (current !== request) return
    if (!changingTag.value) {
      status.value = appliedStatus.value
      source.value = availableSource(appliedSource.value)
      if (!keyword && !title.value) title.value = appliedTitle.value
      query = { number: page.value.page, keyword: appliedTitle.value, keepDetail: true, order: appliedOrder.value }
    }
    error.value = cause instanceof Error ? cause.message : '无法搜索，请重试。'
  } finally {
    if (current === request) busy.value = false
  }
}

function filter(key: keyof typeof counters) {
  tree.value = false
  status.value = key === 'total' ? '' : key
  search()
}

function filterByTag(tag?: Tag) {
  // Don't show an earlier result under the new tag if the request is slow or fails.
  changingTag.value = true
  selected.value = ''
  if (!tag || tree.value) source.value = ''
  title.value = appliedTitle.value = ''
  tagFilter.value = tag && {
    key: { namespace: tag.namespace, name: tag.name },
    label: tagHeading(tag.namespace) + ' · ' + tagLabel(tag),
  }
  filter('total')
}

function clearFilters() {
  if (tagFilter.value) return filterByTag()
  title.value = source.value = ''
  filter('total')
}

function showDetail(gid: string) {
  tree.value = false
  selected.value = gid
  // A list search started before this jump should not close the new detail.
  query.keepDetail = true
}

function showTree(gid = '') {
  if (tree.value) return
  listPosition = list.value?.scroller?.scrollTop ?? 0
  focusGid.value = gid
  tree.value = true
}
</script>

<template>
  <section class="browser flex min-h-0 flex-1 flex-col">
    <div class="controls">
      <nav aria-label="浏览方式" class="view-switch flex shrink-0 items-center gap-0.5 rounded-[10px] p-0.5">
        <button :aria-pressed="!tree" @click="tree = false"><UiIcon name="list" />漫画列表</button>
        <button :aria-pressed="tree" @click="showTree()"><UiIcon name="tree" />目录树</button>
      </nav>
      <nav v-if="!tree" aria-label="仪表盘" title="全库统计，点击按状态筛选" class="counters flex items-center">
        <button v-for="(item, key) in counters" :key="key" type="button"
                class="counter" :aria-pressed="key === (status || 'total')" @click="filter(key)">
          <span>{{ item.label }}</span>
          <strong class="tabular-nums" :class="item.color">{{ page.stats[key] }}</strong>
        </button>
      </nav>
      <form v-if="!tree" role="search" :aria-label="tagFilter ? '标签筛选' : '漫画筛选'"
            class="ml-auto flex min-w-0 items-center gap-2" @submit.prevent="search()">
        <button v-if="tagFilter || title || status || source || appliedTitle || appliedSource" type="button" class="reset"
                @click="clearFilters"><UiIcon name="close" />清除筛选</button>
        <select v-model="source" aria-label="漫画来源" @change="search()"
                class="h-9 max-w-36 shrink-0 truncate rounded-lg border border-slate-200 bg-white px-2 text-sm">
          <option value="">全部来源</option>
          <option value="ehv">EhViewer</option>
          <option value="local">全部本地</option>
          <option v-for="s in sourceChoices" :key="s.id" :value="s.id" :title="s.root">{{ s.label }}</option>
        </select>
        <span v-if="tagFilter" class="truncate rounded-lg border border-teal-200 bg-teal-50 px-3 py-1.5 text-sm font-medium text-teal-900"
              :title="tagFilter.label">{{ tagFilter.label }}</span>
        <div v-else class="search-box">
          <UiIcon name="search" />
          <input v-model="title" type="search" aria-label="搜索标题" placeholder="GID、标题、作者、社团或标签" :title="searchHint">
          <button type="submit" class="shrink-0 text-teal-800 hover:bg-teal-50">搜索</button>
        </div>
      </form>
      <div v-else role="search" aria-label="目录树筛选" class="ml-auto flex min-w-0 flex-1 items-center justify-end gap-2">
        <button v-if="treeFilters.keyword || treeFilters.status" type="button" class="reset"
                @click="treeFilters = { keyword: '', status: '' }">清除筛选</button>
        <div class="search-box">
          <UiIcon name="search" />
          <input v-model="treeFilters.keyword" type="search" aria-label="搜索目录树" placeholder="即时筛选目录、系列、GID 或标题"
                 :title="'目录、系列、子标题、' + searchHint">
        </div>
        <select v-model="treeFilters.status" aria-label="目录树状态"
                class="h-9 shrink-0 rounded-lg border border-slate-200 bg-white px-2 text-sm">
          <option value="">全部状态</option>
          <option v-for="(state, key) in states" :key="key" :value="key">{{ state.label }}</option>
        </select>
      </div>
    </div>
    <div v-if="tree" class="flex min-h-0 flex-1">
      <MangaTree v-model:filters="treeFilters" :focus-gid="focusGid" @search-tag="filterByTag" />
    </div>
    <div v-if="!tree && error" role="alert" class="flex items-center gap-3 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-sm text-rose-900">
      <span class="max-h-16 flex-1 overflow-auto wrap-anywhere">{{ error }}</span>
      <button v-if="changingTag" class="secondary shrink-0" @click="search()">重试</button>
    </div>
    <div v-if="!tree" class="flex min-h-0 flex-1 gap-3">
      <p v-if="changingTag && busy" class="m-auto text-sm text-slate-600" role="status">正在搜索…</p>
      <MangaList v-if="!changingTag" ref="list" :key="listKey" :data="page" :busy="busy" :selected="selected"
                 :order="appliedOrder" @sort="search(1, appliedTitle, true, $event)"
                 :filtered="!!(tagFilter || appliedStatus || appliedTitle || appliedSource)"
                 :can-add="views.canWrite.value && canAddSource" @sources="$emit('sources')" @change-page="search($event, appliedTitle)" @select="selected = $event" />
      <MangaDetail v-if="selected" :key="selected" :gid="selected" class="w-[clamp(350px,42%,640px)]" locate
                   @locate="showTree(selected)" @search-tag="filterByTag" @close="selected = ''" />
    </div>
  </section>
</template>

<style scoped>
.browser {
  gap: 0.875rem;
  padding: 0.875rem var(--gutter) 1rem;
}
.controls { display: flex; gap: 0.625rem; align-items: center; }
.view-switch { background: #e6ebf0; }
.view-switch button {
  color: var(--color-slate-600);
  padding-inline: 0.65rem;
  white-space: nowrap;
}
.view-switch button[aria-pressed="true"] {
  color: var(--color-teal-800);
  font-weight: 600;
  background: white;
  box-shadow: 0 1px 3px #142d451f;
}
.view-switch button:hover { color: var(--color-teal-800); }
.counters {
  gap: 0.25rem;
  padding-left: 0.625rem;
  border-left: 1px solid var(--color-slate-300);
}
.counter {
  color: var(--color-slate-600);
  padding: 0.25rem 0.5rem;
  font-size: 0.8125rem;
  white-space: nowrap;
}
.counter[aria-pressed="true"] {
  background: var(--color-teal-800);
  color: white;
  font-weight: 600;
}
.counter[aria-pressed="false"]:hover { background: var(--color-slate-200); }
.counter strong { min-width: 1.375rem; padding-inline: 0.375rem; border-radius: 0.375rem; font-size: 0.75rem; font-weight: 600; line-height: 1.25rem; }
.counter[aria-pressed="true"] strong { background: #ffffff26; color: white; }
button.reset { flex-shrink: 0; padding-inline: 0.25rem; color: var(--color-teal-800); font-size: 0.8125rem; }
button.reset:hover { text-decoration: underline; }
.search-box {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
  width: 21rem;
  height: 2.25rem;
  padding-left: 0.65rem;
  border: 1px solid var(--color-slate-200);
  border-radius: 0.55rem;
  background: white;
  color: var(--color-slate-500);
}
.search-box:focus-within { border-color: var(--color-teal-600); box-shadow: 0 0 0 2px #0d94881a; }
.search-box input {
  width: 100%;
  min-width: 0;
  height: 100%;
  outline: none;
  color: var(--color-slate-800);
  font-size: 0.875rem;
}
.search-box input::placeholder { color: var(--color-slate-500); }
.search-box button { border-left: 1px solid var(--color-slate-200); border-radius: 0 0.5rem 0.5rem 0; }
@media (max-width: 1439px) {
  .controls { flex-wrap: wrap; gap: 0.5rem; }
  .counters { order: 1; width: 100%; padding: 0; border: 0; }
}
@media (max-height: 640px) {
  .browser { padding-block: 0.5rem; gap: 0.5rem; }
}
</style>
