<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { recordView } from './bridge'
import { repackCandidates, searchByTag, searchManga, searchSorted, searchSource, type Page, type RepackSelection, type Tag, type TagKey } from './library'
import type { ListOrder } from './listView'
import { localSources, type LocalSource } from './local'
import { provideLibraryViews, tagHeading, tagLabel } from './editor'
import { packFilters, states } from './status'
import type { TreeFilters } from './tree'
import MangaTree from './MangaTree.vue'
import MangaDetail from './MangaDetail.vue'
import MangaList from './MangaList.vue'
import UiIcon from './UiIcon.vue'

defineEmits<{ sources: []; repack: [] }>()
const props = defineProps<{ initial: Page; noTarget?: boolean; disableWebp?: boolean; canAddSource?: boolean }>()
const page = ref(props.initial)
const status = ref<TreeFilters['status']>('')
const appliedStatus = ref(status.value)
const sources = shallowRef<LocalSource[]>([])
const sourceChoices = computed(() => {
  const counts = new Map<string, number>()
  for (const { name } of sources.value) counts.set(name, (counts.get(name) ?? 0) + 1)
  return [
    { id: '', label: '全部来源', icon: 'library', root: '' },
    { id: 'ehv', label: 'EhViewer', icon: 'network', root: '' },
    { id: 'local', label: '全部本地', icon: 'device', root: '' },
    ...sources.value.map(({ id, name, root }) => ({
      id, root, icon: 'folder' as const, label: '本地 · ' + name + (counts.get(name)! > 1 ? ' · ' + root : ''),
    })),
  ] as const
})
const source = ref('')
const currentSource = computed(() => source.value && sourceChoices.value.find(s => s.id === source.value))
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
const treePanel = ref<InstanceType<typeof MangaTree>>()
const treeFilters = ref<TreeFilters>({ keyword: '', status: '' })
const focusGid = ref('')
const selected = ref('')
const busy = ref(false)
const error = ref('')
const counters = { total: { label: '全部漫画' }, ...states }
function filterLabel(key: TreeFilters['status']) {
  return key === 'warning' || key === 'original' ? packFilters[key] : counters[key || 'total'].label
}
const errorHint = '这里显示扫描或打包失败的作品，以及手动标记的作品。打开详情查看原因，重试成功后自动清除对应错误。'
const searchHint = '完整 GID、原标题、日文标题、整理后标题，或作者、社团、Cosplayer 等标签的原名或译名'
let request = 0

let query = { number: page.value.page, keyword: '', keepDetail: true, order: appliedOrder.value }
const views = provideLibraryViews(!!props.initial.writable, () => search(query.number, query.keyword, query.keepDetail),
  () => !props.noTarget, () => !props.disableWebp)

defineExpose({ refresh: views.refresh, refreshSources, draftCount: views.draftCount, showDetail, loadRepack })

async function loadRepack(): Promise<RepackSelection> {
  if (tree.value) {
    if (!treePanel.value) throw new Error('请等待目录树加载完成。')
    return treePanel.value.repackSelection()
  }
  if (busy.value || changingTag.value || error.value || title.value !== appliedTitle.value || source.value !== appliedSource.value) {
    throw new Error('请先完成搜索，确认列表中的筛选结果后再重打。')
  }
  const label = [filterLabel(appliedStatus.value), currentSource.value && currentSource.value.label,
    tagFilter.value?.label, appliedTitle.value].filter(Boolean).join(' · ')
  const items = await repackCandidates(appliedTitle.value, appliedStatus.value, appliedSource.value, tagFilter.value?.key, appliedOrder.value)
  return { label, items }
}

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

function filter(key: keyof typeof counters | keyof typeof packFilters) {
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
  <section class="browser" :class="{ 'tree-view': tree }">
    <nav aria-label="浏览方式" class="view-switch">
      <button :aria-pressed="!tree" @click="tree = false"><UiIcon name="list" />漫画列表</button>
      <button :aria-pressed="tree" @click="showTree()"><UiIcon name="tree" />目录树</button>
    </nav>
    <div v-if="!tree" class="filters">
      <nav aria-label="仪表盘" title="全库统计，点击按状态筛选" class="counters">
        <h3>全库统计</h3>
        <button v-for="(item, key) in counters" :key="key" type="button"
                :title="key === 'error' ? errorHint : undefined"
                :aria-pressed="key === (status || 'total')" @click="filter(key)">
          <UiIcon :name="key === 'total' ? 'library' : key" :class="key" />
          {{ item.label }}
          <span class="tabular-nums">{{ page.stats[key] }}</span>
        </button>
        <h3>最近一次打包</h3>
        <button v-for="(label, key) in packFilters" :key="key" type="button" :aria-pressed="key === status"
                :title="key === 'original' ? '仅看转码时有页面保留原图的作品' : '有打包警告的作品仍可能已入库'"
                @click="filter(key)">
          <UiIcon :name="key" class="text-amber-700" />{{ label }}
          <span class="tabular-nums">{{ (key === 'original' ? page.original_count : page.warning_count) ?? 0 }}</span>
        </button>
      </nav>
      <nav class="sources" aria-label="按来源筛选">
        <h3>来源</h3>
        <button v-for="s in sourceChoices" :key="s.id" :aria-pressed="source === s.id" :title="s.root || s.label"
                @click="source = s.id; search()">
          <UiIcon :name="s.icon" /><span class="truncate">{{ s.label }}</span>
          <UiIcon v-if="source === s.id" name="tick" class="ml-auto size-4" />
        </button>
      </nav>
    </div>
    <form v-if="!tree" role="search" :aria-label="tagFilter ? '标签筛选' : '漫画筛选'"
          class="controls" @submit.prevent="search()">
      <h2>
        {{ filterLabel(status) }}
        <span v-if="currentSource" class="truncate" :title="currentSource.root || currentSource.label">{{ currentSource.label }}</span>
      </h2>
      <button v-if="tagFilter || title || status || source || appliedTitle || appliedSource" type="button" class="reset"
              @click="clearFilters"><UiIcon name="close" />清除筛选</button>
      <select v-model="source" aria-label="漫画来源" @change="search()">
        <option v-for="s in sourceChoices" :key="s.id" :value="s.id" :title="s.root || undefined">{{ s.label }}</option>
      </select>
      <span v-if="tagFilter" class="truncate rounded-lg bg-teal-50 px-3 py-2 text-sm font-medium text-teal-900"
            :title="tagFilter.label"><UiIcon name="tag" class="mr-1.5 inline" />{{ tagFilter.label }}</span>
      <div v-else class="search-box">
        <UiIcon name="search" />
        <input v-model="title" type="search" aria-label="搜索标题" placeholder="GID、标题、作者、社团或标签" :title="searchHint">
        <button type="submit">搜索</button>
      </div>
    </form>
    <div v-else role="search" aria-label="目录树筛选" class="controls">
      <button v-if="treeFilters.keyword || treeFilters.status" type="button" class="reset"
              @click="treeFilters = { keyword: '', status: '' }"><UiIcon name="close" />清除筛选</button>
      <div class="search-box">
        <UiIcon name="search" />
        <input v-model="treeFilters.keyword" type="search" aria-label="搜索目录树" placeholder="即时筛选目录、系列、GID 或标题"
               :title="'目录、系列、子标题、' + searchHint">
      </div>
      <select v-model="treeFilters.status" aria-label="目录树状态">
        <option value="">全部状态</option>
        <option v-for="(state, key) in states" :key="key" :value="key">{{ state.label }}</option>
        <option v-for="(label, key) in packFilters" :key="key" :value="key">{{ label }}</option>
      </select>
    </div>
    <div v-if="tree" class="tree-body flex min-h-0">
      <MangaTree ref="treePanel" v-model:filters="treeFilters" :focus-gid="focusGid" @search-tag="filterByTag" @repack="$emit('repack')" />
    </div>
    <div v-else class="results">
      <div v-if="error" role="alert" class="flex items-center gap-3 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-sm text-rose-900">
        <span class="max-h-16 flex-1 overflow-auto wrap-anywhere">{{ error }}</span>
        <button v-if="changingTag" class="secondary shrink-0" @click="search()">重试</button>
      </div>
      <div class="flex min-h-0 flex-1">
        <p v-if="changingTag && busy" class="m-auto text-sm text-slate-600" role="status">正在搜索…</p>
        <MangaList v-if="!changingTag" ref="list" :key="listKey" :data="page" :busy="busy" :selected="selected"
                   :empty-hint="appliedStatus === 'error' && !page.stats.error ? errorHint : undefined"
                   :order="appliedOrder" @sort="search(1, appliedTitle, true, $event)"
                   :filtered="!!(tagFilter || appliedStatus || appliedTitle || appliedSource)"
                   :can-add="views.canWrite.value && canAddSource" @sources="$emit('sources')" @change-page="search($event, appliedTitle)" @select="selected = $event" />
        <MangaDetail v-if="selected" :key="selected" :gid="selected" class="inspector" locate
                     :outside-page="!page.items?.some(item => item.gid === selected)"
                     @locate="showTree(selected)" @search-tag="filterByTag" @close="selected = ''" />
      </div>
    </div>
  </section>
</template>

<style scoped>
.browser {
  --sidebar: clamp(202px, 16.3vw, 226px);
  --bar-height: 66px;
  display: grid;
  grid-template-columns: var(--sidebar) minmax(0, 1fr);
  grid-template-rows: var(--bar-height) minmax(0, 1fr);
  flex: 1;
  min-height: 0;
}
.view-switch, .controls {
  display: flex;
  align-items: center;
  min-width: 0;
  grid-row: 1;
  border-bottom: 1px solid var(--line);
}
.view-switch { gap: 3px; justify-content: center; }
.view-switch button { padding: 7px 10px; color: var(--muted); font-size: 13px; white-space: nowrap; }
.view-switch button:hover { background: var(--soft); color: var(--ink); }
.view-switch button[aria-pressed=true] { background: var(--tint); color: var(--accent); font-weight: 620; }
.browser:not(.tree-view) .view-switch, .filters { background: var(--rail); border-right: 1px solid var(--line); }
.filters { grid-row: 2; padding: 0 12px 12px; overflow: auto; }
.filters h3 { margin: 18px 12px 8px; font-size: 12px; font-weight: 550; color: var(--muted); }
.filters button {
  justify-content: start;
  width: 100%;
  height: 38px;
  gap: 10px;
  padding: 0 12px;
  color: var(--color-slate-700);
  white-space: nowrap;
}
.filters button + button { margin-top: 3px; }
.filters svg { color: var(--muted); }
.filters .pending { color: #b9812d; }
.filters .organized { color: #4982b4; }
.filters .packed { color: #21846d; }
.filters .error { color: #c5545e; }
.counters span { margin-left: auto; font-size: 12px; font-weight: 460; color: var(--muted); }
.filters button:hover { background: var(--soft); }
.filters button[aria-pressed=true] { background: var(--tint); color: var(--accent); font-weight: 620; }
.filters button[aria-pressed=true] :is(svg,span) { color: inherit; }
.sources { margin-top: 16px; border-top: 1px solid var(--line); }
.sources button { height: 34px; font-size: 13px; }
.sources button[aria-pressed=true]:not(:hover) { background: transparent; }
.controls { grid-column: 2; justify-content: end; gap: 12px; padding-inline: var(--gutter); }
.controls h2 {
  display: flex;
  align-items: center;
  flex: none;
  max-width: 40%;
  margin-right: auto;
  gap: 12px;
  font-weight: 650;
  font-size: 20px;
  white-space: nowrap;
}
.controls h2 span { font-weight: 460; font-size: 13px; color: var(--muted); }
.controls select {
  max-width: 144px;
  height: 36px;
  border: 1px solid var(--line);
  border-radius: 8px;
  padding: 0 8px;
  font-size: 13px;
  text-overflow: ellipsis;
}
form.controls select { display: none; }
button.reset { flex: none; color: var(--accent); padding-inline: 6px; font-size: 13px; }
button.reset:hover { background: var(--soft); }
.search-box {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 220px;
  width: clamp(330px, 30vw, 430px);
  height: 36px;
  padding-left: 12px;
  border: 1px solid var(--line);
  border-radius: 9px;
  background: var(--rail);
  color: var(--muted);
}
.search-box:focus-within { border-color: #5886b8; background: white; box-shadow: 0 0 0 3px #5886b812; }
.search-box input[type=search] { flex: 1; min-width: 0; height: 100%; outline: none; color: var(--ink); font-size: 14px; }
.search-box input::placeholder { color: var(--muted); }
.search-box button { flex: none; border-left: 1px solid var(--line); border-radius: 0 8px 8px 0; color: var(--accent); }
.search-box button:hover { background: var(--tint); }
.results { display: flex; flex-direction: column; min-height: 0; grid-area: 2 / 2; }
.inspector { width: clamp(350px, 39vw, 640px); flex: none; border-left: 1px solid var(--line); }
.tree-body { grid-column: 1 / -1; }
@media (max-width: 1039px) {
  .browser:not(.tree-view) { grid-template-rows: var(--bar-height) auto minmax(0, 1fr); }
  .browser:not(.tree-view) .view-switch, .browser:not(.tree-view) .controls { border: 0; background: white; }
  .filters { grid-column: 1 / -1; padding: 0 var(--gutter) 10px; border: 0; border-bottom: 1px solid var(--line); background: white; }
  .counters { display: flex; flex-wrap: wrap; gap: 3px; }
  .counters button { width: auto; padding-inline: 8px; font-size: 13px; height: 32px; gap: 5px; }
  .counters button + button { margin-top: 0; }
  .filters h3, .sources, .controls h2 { display: none; }
  form.controls select { display: block; flex: none; }
  .controls { gap: 8px; padding-left: 0; }
  .results { grid-area: 3 / 1 / 4 / -1; }
  .inspector { width: max(350px, 42vw); }
}
@media (max-width: 905px) {
  .counters svg { display: none; }
}
@media (max-height: 640px) {
  .browser { --bar-height: 52px; }
  .filters { padding-bottom: 6px; }
  .filters h3 { margin-block: 10px 4px; }
  .filters button { height: 32px; }
}
</style>
