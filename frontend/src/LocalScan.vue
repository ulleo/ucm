<script setup lang="ts">
import { computed, reactive, ref, shallowReactive, watch } from 'vue'
import BatchTags from './BatchTags.vue'
import type { BatchTagEdit } from './library'
import { batchTagHeading } from './editor'
import ListPager from './ListPager.vue'
import ListSort from './ListSort.vue'
import { orderedItems, useListPage, type ListOrder } from './listView'
import LocalMetadata from './LocalMetadata.vue'
import TaskMessage from './TaskMessage.vue'
import { kinds, type LocalCandidate, type LocalChoice, type LocalPreview, type Metadata } from './local'

const props = defineProps<{ preview: LocalPreview; busy: string; error: string }>()
const emit = defineEmits<{ cancel: []; apply: [choices: LocalChoice[]]; detail: [gid: string] }>()
type Action = LocalChoice['action']
const actions: Record<Action, string> = {
  import: '作为新书导入', ignore: '持续忽略', replace: '接受替换', reapply: '重用资料规则',
  move: '更新位置', reconnect: '接回原件', cleanup: '清理记录',
}

type State = LocalCandidate['state']
const states: Record<State, string> = {
  new: '新书', duplicate: '疑似重复', same: '原件未变', changed: '原件变化',
  moved: '原件移动', reconnect: '可接回', missing: '原件缺失',
}
const optionsByState: Record<State, Action[]> = {
  new: ['import', 'ignore'], same: ['reapply'], changed: ['replace', 'import'],
  duplicate: ['import', 'ignore'], moved: ['move'], reconnect: ['reconnect'], missing: ['cleanup'],
}

function review(c: LocalCandidate) {
  const options = optionsByState[c.state]
  const choice = reactive<LocalChoice>({ path: c.item.path, action: options[0], gid: c.gid })
  const unique = (c.state === 'moved' || c.state === 'reconnect') && !!c.gid
  const initiallySelected = !c.item.mixed && (c.state === 'new' || unique)
  return { ...c, options, choice, initiallySelected, selected: initiallySelected }
}

const rows = props.preview.items.map(c => shallowReactive(review(c)))
const counts = new Map<State, number>()
for (const row of rows) counts.set(row.state, (counts.get(row.state) ?? 0) + 1)
const keyword = ref('')
const filter = ref<State | ''>('')
const results = computed(() => {
  const key = keyword.value.trim().toLowerCase()
  const matches = (value: string) => value.toLowerCase().includes(key)
  return rows.filter(row => (!filter.value || row.state === filter.value)
    && (!key || matches(row.item.path) || matches(row.item.metadata.title) || matches(row.gid) || row.matches?.some(matches)))
})
const changed = computed(() => results.value.filter(r => r.state === 'changed'))
const ordinary = computed(() => results.value.filter(r => r.state === 'new' && !r.item.mixed && r.choice.action === 'import'))
const fields = [
  { key: 'title', label: '标题' }, { key: 'state', label: '候选状态' }, { key: 'kind', label: '原件类型' },
  { key: 'pages', label: '页数' }, { key: 'mixed', label: '混放状态' }, { key: 'path', label: '原件路径' },
  { key: 'gid', label: 'GID' }, { key: 'matches', label: '匹配编号' }, { key: 'warnings', label: '警告' },
  { key: 'category', label: '分类' }, { key: 'language', label: '语言' }, { key: 'folder', label: '建议分组' },
  { key: 'series', label: '原始系列' }, { key: 'volume', label: '卷号' }, { key: 'number', label: '章节号' },
  { key: 'url', label: '网址' }, { key: 'notes', label: '备注' }, { key: 'tags', label: '标签' },
  { key: 'tagCount', label: '标签数' }, { key: 'action', label: '处理方式' },
  { key: 'batch', label: '批量设置' }, { key: 'selected', label: '勾选状态' },
]
const order = ref<ListOrder>({ key: '', descending: false })
const ordered = computed(() => orderedItems(results.value, order.value, (row, key) => {
  const { item, choice } = row
  switch (key) {
    case 'state': return states[row.state]
    case 'kind': return kinds[item.kind]
    case 'pages': return item.pages || undefined
    case 'mixed': case 'path': return item[key]
    case 'gid': return choice.gid
    case 'matches': return row.matches?.join('、')
    case 'warnings': return item.warnings?.join('、')
    case 'tags': return item.metadata.tags?.map(tag => tag.namespace + ':' + tag.name).join('、')
    case 'tagCount': return item.metadata.tags?.length ?? 0
    case 'action': return actions[choice.action]
    case 'batch': return editable(choice.action) ? choice.batch?.map(describeBatch).join('、') : undefined
    case 'selected': return row.selected
    case 'volume': return row.volume_rank
    case 'number': return row.number_rank
    case 'title': case 'category': case 'language': case 'folder': case 'series':
    case 'url': case 'notes': return item.metadata[key]
  }
}))
const { page, pages, visible, list } = useListPage(ordered, order, results)

function replace() {
  for (const row of changed.value) {
    row.choice.action = 'replace'
    row.selected = true
  }
}

function editable(action: Action) {
  return action === 'import' || action === 'reapply'
}

const targets = computed(() => results.value.filter(row => row.selected && editable(row.choice.action)))

function stageTags(edit: BatchTagEdit) {
  for (const { choice } of targets.value) {
    (choice.batch ??= []).push(edit)
  }
}

function describeBatch(edit: BatchTagEdit) {
  const values = edit.tags.map(tag => batchTagHeading(tag.namespace) + ' · ' + tag.name)
  if (edit.language) values.push('语言 · ' + edit.language)
  if (edit.category) values.push('分类 · ' + edit.category)
  return (edit.replace ? '替换' : '追加') + '　' + values.join('、')
}

const selected = computed(() => rows.filter(r => r.selected).map(({ choice }) => {
  const { path, action, gid, metadata, batch } = choice
  const item: LocalChoice = { path, action, gid }
  if (editable(action)) {
    if (metadata) item.metadata = metadata
    if (batch?.length) item.batch = batch
  }
  return item
}))
const summary = computed(() => {
  const counts = new Map<Action, number>()
  for (const c of selected.value) counts.set(c.action, (counts.get(c.action) ?? 0) + 1)
  const outside = selected.value.length - results.value.filter(r => r.selected).length
  const totals = Array.from(counts, ([key, count]) => actions[key] + ' ' + count).join(' · ')
  return outside ? totals + '（含筛选外 ' + outside + ' 本）' : totals
})
const newOnly = computed(() => selected.value.length > 0 && selected.value.every(c => c.action === 'import'))
const conflict = computed(() => {
  const seen = new Set<string>()
  for (const c of selected.value) {
    if (c.action !== 'reconnect') continue
    if (!c.gid) return '请为 ' + c.path + ' 选择接回编号。'
    if (seen.has(c.gid)) return c.gid + ' 只能接回一份原件，请调整勾选。'
    seen.add(c.gid)
  }
})
const cleanup = computed(() => selected.value.filter(c => c.action === 'cleanup'))
const confirming = ref(false)
watch(selected, () => { confirming.value = false })

const discard = ref<HTMLDialogElement>()

function metadataChanged(detected: Metadata, edit?: Metadata) {
  if (!edit) return false
  const { tags, ...fields } = detected
  if ((Object.keys(fields) as (keyof typeof fields)[]).some(key => fields[key] !== edit[key])) return true
  const before = tags ?? []
  const after = edit.tags ?? []
  return before.length !== after.length || before.some((tag, i) =>
    tag.namespace !== after[i].namespace || tag.name !== after[i].name)
}

function cancel() {
  if (props.busy) return
  if (confirming.value) {
    confirming.value = false
    return
  }
  const edited = rows.some(row => row.selected !== row.initiallySelected || row.choice.action !== row.options[0]
    || row.choice.gid !== row.gid || row.choice.batch?.length || metadataChanged(row.item.metadata, row.choice.metadata))
  if (edited) discard.value?.showModal()
  else emit('cancel')
}

defineExpose({ cancel })

function submit() {
  if (cleanup.value.length && !confirming.value) {
    confirming.value = true
    return
  }
  confirming.value = false
  emit('apply', selected.value)
}
</script>

<template>
  <section class="flex max-h-[calc(100dvh-3rem)] flex-col">
    <header class="shrink-0 border-b border-slate-200">
      <div class="px-5 py-3">
        <div class="flex items-baseline gap-3">
          <h2 id="local-heading" tabindex="-1" class="max-w-2/3 truncate text-lg font-semibold outline-none!"
              :title="preview.source.name">扫描预览 · {{ preview.source.name }}</h2>
          <p class="truncate text-xs text-slate-500" :title="preview.source.root">{{ preview.source.root }}</p>
        </div>
        <p class="mt-1 text-xs leading-5 text-slate-600">确认后后台复核原件，新书导入后为「待整理」、未分组。取消勾选只跳过本次，「持续忽略」会跳过直到图片内容改变。</p>
      </div>
      <fieldset v-if="rows.length" :disabled="!!busy" class="filters flex min-w-0 flex-wrap items-center gap-2 border-t border-slate-100 bg-slate-50 px-5 py-2 text-xs">
        <input v-model="keyword" type="search" aria-label="筛选候选" placeholder="原件路径、标题或 GID"
               class="min-w-36 flex-1 rounded-lg border border-slate-300 bg-white px-2 py-2">
        <select v-model="filter" aria-label="候选状态" class="rounded-lg border border-slate-300 bg-white px-2 py-2">
          <option value="">全部 {{ rows.length }}</option>
          <option v-for="[key, count] in counts" :key="key" :value="key">{{ states[key] }} {{ count }}</option>
        </select>
        <ListSort v-model="order" :fields="fields" />
        <span>筛选出 {{ results.length }} 本</span>
        <button v-if="ordinary.length" class="secondary" title="勾选筛选范围内未混放、未设为忽略的新书"
                @click="ordinary.forEach(row => row.selected = true)">勾选普通新书</button>
        <button v-if="changed.length" class="secondary" @click="replace">接受筛选中的替换</button>
        <button class="secondary" @click="results.forEach(row => row.selected = false)">取消筛选内勾选</button>
        <BatchTags preview :count="targets.length" :disabled="!!busy" :apply="stageTags" />
      </fieldset>
    </header>
    <fieldset ref="list" :disabled="!!busy" class="min-h-0 min-w-0 overflow-auto px-6">
      <ul v-if="preview.warnings?.length" class="my-3 max-h-28 overflow-auto rounded-lg bg-amber-50 p-3 text-xs leading-5 text-amber-900 wrap-anywhere">
        <li v-for="(warning, i) in preview.warnings" :key="i">
          <TaskMessage :message="warning" @detail="emit('detail', $event)" />
        </li>
      </ul>
      <p v-if="!results.length" class="py-8 text-center text-slate-600">{{ rows.length ? '没有匹配的候选。' : '没有可处理的原件。' }}</p>
      <article v-for="row in visible" :key="row.item.path" class="flex items-start gap-3 border-b border-slate-200 py-3 last:border-b-0">
        <input v-model="row.selected" type="checkbox" :aria-label="'选择 ' + row.item.path"
               class="mt-1 size-4 shrink-0 accent-teal-700">
        <div class="min-w-0 flex-1 space-y-1 text-xs leading-5 text-slate-600 wrap-anywhere">
          <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
            <strong class="text-sm font-semibold text-slate-900">{{ row.item.metadata.title }}</strong>
            <span class="rounded bg-slate-100 px-1.5">{{ states[row.state] }}</span>
            <span>{{ kinds[row.item.kind] }}<template v-if="row.item.pages"> · {{ row.item.pages }} 页</template></span>
            <span v-if="row.item.mixed" class="rounded bg-amber-50 px-1.5 text-amber-900">混放 · 请确认范围</span>
          </div>
          <p class="select-text">{{ row.item.path }}</p>
          <p v-if="row.gid" class="font-mono select-text">{{ row.gid }}</p>
          <p v-if="row.state === 'duplicate'" class="text-amber-800">
            图片与其他原件相同，导入将保留独立副本。{{ row.matches?.join('、') }}
          </p>
          <select v-if="row.state === 'reconnect' && !row.gid" v-model="row.choice.gid"
                  class="max-w-full rounded-lg border border-amber-300 px-2 py-1.5"
                  :aria-label="'接回编号 ' + row.item.path" @change="row.selected = !!row.choice.gid">
            <option value="">有多个匹配，请选择接回编号</option>
            <option v-for="gid in row.matches" :key="gid" :value="gid">{{ gid }}</option>
          </select>
          <p v-for="(warning, i) in row.item.warnings" :key="i" class="text-amber-800">{{ warning }}</p>
          <p v-if="row.state === 'same'">勾选才重用规则。保留手工修改和排除的标签，本次明确修正的资料优先。</p>
          <p v-if="row.state === 'missing'" class="text-rose-800">无入库登记，勾选将清理工作库记录。</p>
          <p v-if="row.state === 'changed'" class="text-amber-800">
            {{ row.choice.action === 'import' ? '保留旧记录与旧包，解除原关联并另建新书。' : '替换后保留编号、整理资料与旧包，需重新打包。' }}
          </p>
          <LocalMetadata v-model="row.choice.metadata" :detected="row.item.metadata" :current="row.current"
                         :editable="editable(row.choice.action)" />
          <div v-if="editable(row.choice.action) && row.choice.batch?.length" class="rounded-lg bg-teal-50 px-3 py-1.5 text-teal-900">
            <p class="font-medium">批量设置 · 修正资料后依次应用</p>
            <div v-for="(edit, i) in row.choice.batch" :key="i" class="flex items-center justify-between gap-2">
              <span>{{ describeBatch(edit) }}</span>
              <button class="shrink-0 px-1! py-0.5! text-xs! text-teal-800" :aria-label="'撤销 ' + row.item.path + ' 的第 ' + (i + 1) + ' 次批量设置'"
                      @click="row.choice.batch.splice(i, 1)">撤销</button>
            </div>
          </div>
        </div>
        <select v-if="row.options.length > 1" v-model="row.choice.action" :aria-label="'处理 ' + row.item.path"
                class="shrink-0 rounded-lg border border-slate-300 px-2 py-1.5" @change="row.selected = true">
          <option v-for="action in row.options" :key="action" :value="action">{{ actions[action] }}</option>
        </select>
        <span v-else class="shrink-0 text-teal-800">{{ actions[row.choice.action] }}</span>
      </article>
    </fieldset>
    <div v-if="confirming" class="max-h-28 shrink-0 overflow-auto bg-rose-50 px-6 py-2 text-rose-800 wrap-anywhere">
      <p>将删除 {{ cleanup.length }} 本无入库登记的作品记录和专属关联，同时处理其他勾选项。原件与 CBZ 均保留。</p>
      <p v-for="book in cleanup" :key="book.gid" class="text-xs">{{ book.path }} · {{ book.gid }}</p>
    </div>
    <p v-if="conflict || error" role="alert" class="max-h-24 shrink-0 overflow-auto px-6 py-2 text-rose-800 wrap-anywhere">{{ conflict || error }}</p>
    <footer class="flex shrink-0 flex-wrap items-center justify-end gap-3 border-t border-slate-200 bg-slate-50 px-6 py-3">
      <span class="mr-auto text-xs text-slate-600" role="status">{{ busy || summary || '尚未勾选' }}</span>
      <ListPager v-if="pages > 1" label="预览" :page="page" :pages="pages" :disabled="!!busy" @change="page = $event" />
      <button class="secondary shrink-0" :disabled="!!busy" @click="cancel">{{ confirming ? '返回选择' : '取消' }}</button>
      <button class="shrink-0" :class="confirming ? 'bg-rose-700 text-white' : 'primary'"
              :disabled="!!busy || !!conflict || !selected.length" @click="submit">
        {{ confirming ? '确认清理并处理' : newOnly ? '导入 ' + selected.length + ' 本' : '确认处理' }}
      </button>
    </footer>
  </section>
  <dialog ref="discard" aria-labelledby="discard-heading" @cancel.stop
          class="m-auto max-w-sm rounded-2xl bg-white p-6 text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <h2 id="discard-heading" class="text-lg font-semibold">放弃本次预览更改？</h2>
    <p class="my-3 leading-6 text-slate-600">关闭后不会导入漫画。再次打开预览时，勾选、处理方式和资料会恢复到扫描时的状态。</p>
    <div class="flex justify-end gap-3">
      <button class="secondary" autofocus @click="discard?.close()">继续核对</button>
      <button class="bg-rose-700 text-white hover:bg-rose-800" @click="discard?.close(); emit('cancel')">放弃更改</button>
    </div>
  </dialog>
</template>

<style scoped>
@media (max-width: 960px) {
  .filters { gap: 0.375rem; padding-inline: 1rem; }
  .filters :deep(button.secondary) { padding-inline: 0.5rem; font-size: 0.75rem; }
}
</style>
