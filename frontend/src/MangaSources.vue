<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  localSources, pendingLocalPreview, previewLocalRemoval, removeLocalSource, saveLocalSource,
  type LocalPreviewRef, type LocalRemoval, type LocalSource,
} from './local'
import { configure, currentPaths, ehHistory, retryEHHistory, reveal, selectPath, type Paths } from './settings'
import ListPager from './ListPager.vue'
import ListSort from './ListSort.vue'
import { listPageSize, orderedItems, useListPage, type ListOrder } from './listView'
import LocalSourceForm from './LocalSourceForm.vue'
import { scanCleanup } from './status'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ paths: Paths; readySource?: string }>()
const emit = defineEmits<{
  close: []; scan: []; preview: [id: string]; review: []; configured: [paths: Paths]
  changed: [sources: LocalSource[], id: string]
  ready: [preview: LocalPreviewRef]
}>()
const dialog = ref<HTMLDialogElement>()
const sources = ref<LocalSource[]>([])
const fields = [
  { key: 'name', label: '来源名称' }, { key: 'root', label: '根目录' }, { key: 'disabled', label: '停用状态' },
  { key: 'rules', label: '目录规则数' }, { key: 'ignored', label: '已忽略单本数' },
]
const order = ref<ListOrder>({ key: '', descending: false })
const ordered = computed(() => orderedItems(sources.value, order.value, (source, key) => {
  switch (key) {
    case 'name': case 'root': case 'disabled': return source[key]
    case 'rules': case 'ignored': return source[key]?.length ?? 0
  }
}))
const { page, pages, visible, list } = useListPage(ordered, order)
const loaded = ref(false)
const local = ref<{ source?: LocalSource }>()
const eh = ref<Paths>()
const originalExport = ref('')
const previousExport = ref<{ path: string; key: string }>()
const rollbackKey = ref('')
const historyLoading = ref(false)
const staleRollback = computed(() => !!rollbackKey.value &&
  (rollbackKey.value !== previousExport.value?.key || eh.value?.ehviewer_database !== previousExport.value.path))
const historyRefresh = ref(0)
const historyKey = ref('')
const historyUnavailable = ref(false)
const exportUpdated = ref(false)
const exportConflict = computed(() => !!eh.value && originalExport.value !== (props.paths.ehviewer_database ?? ''))
const showRollbackWarning = computed(() => !!eh.value && staleRollback.value && !historyLoading.value && !exportConflict.value)
const removal = ref<LocalRemoval & { source: LocalSource }>()
const message = ref('')
const busy = ref('')
const error = ref('')
const heading = computed(() => {
  if (local.value) return local.value.source ? '编辑本地目录' : '添加本地目录'
  if (eh.value) return '设置 EhViewer'
  if (removal.value) return '移除来源'
  return '漫画来源'
})

watch(heading, async () => {
  error.value = ''
  await nextTick()
  dialog.value?.querySelector<HTMLElement>('h2')?.focus()
})

async function run(label: string, action: () => Promise<void>) {
  if (busy.value) return
  busy.value = label
  error.value = ''
  message.value = ''
  try { await action() }
  catch (cause) { error.value = cause instanceof Error ? cause.message : '操作失败，请重试。' }
  finally { busy.value = '' }
}

function showSourcePage(id: string) {
  const index = ordered.value.findIndex(s => s.id === id)
  if (index >= 0) page.value = Math.floor(index / listPageSize) + 1
}

function load() {
  run('正在读取来源…', async () => {
    sources.value = await localSources()
    if (props.readySource) showSourcePage(props.readySource)
    else {
      const ready = await pendingLocalPreview().catch(() => null)
      if (ready && sources.value.some(s => !s.disabled && s.id === ready.source)) {
        showSourcePage(ready.source)
        emit('ready', ready)
      }
    }
    loaded.value = true
  })
}
onMounted(() => {
  dialog.value?.showModal()
  load()
})
onBeforeUnmount(() => dialog.value?.close())

function back() {
  if (busy.value) return
  if (local.value) local.value = undefined
  else if (eh.value) eh.value = undefined
  else if (removal.value) removal.value = undefined
  else emit('close')
  message.value = ''
}

function editEh() {
  run('正在读取配置…', async () => {
    const previous = props.paths
    const latest = await currentPaths()
    if (latest.database !== previous.database) throw new Error('当前工作库已变化，请重新打开漫画来源。')
    const saved = props.paths === previous ? latest : props.paths
    if (saved.ehviewer_database !== props.paths.ehviewer_database) emit('configured', saved)
    originalExport.value = saved.ehviewer_database ?? ''
    rollbackKey.value = ''
    eh.value = { ...saved, ehviewer_database: originalExport.value }
    exportUpdated.value = false
  })
}

function useExport(path: string, key = '') {
  if (!eh.value) return
  eh.value.ehviewer_database = path
  rollbackKey.value = key
  originalExport.value = props.paths.ehviewer_database ?? ''
  error.value = ''
}

function manualExport() {
  if (rollbackKey.value) error.value = ''
  rollbackKey.value = ''
}

watch([() => !!eh.value, () => props.paths, historyRefresh], async ([editing, paths], _, onCleanup) => {
  previousExport.value = undefined
  historyKey.value = ''
  historyUnavailable.value = false
  historyLoading.value = editing
  if (!editing || !eh.value) return
  const path = paths.ehviewer_database
  if (exportConflict.value) {
    exportUpdated.value = true
    // Adopt a phone update only if this field is untouched. Explicit local
    // edits remain visible until the user decides which path to keep.
    if (!rollbackKey.value && (eh.value.ehviewer_database === originalExport.value || eh.value.ehviewer_database === path)) {
      useExport(path ?? '')
    }
  }
  let active = true
  onCleanup(() => { active = false })
  // Retrieve the path and its receipt together. A later refresh never
  // rebinds an existing draft to a new receipt, even at the same path.
  const history = await ehHistory().catch(() => null)
  if (!active) return
  historyLoading.value = false
  if (history?.key && history.previous && history.previous !== path) {
    previousExport.value = { path: history.previous, key: history.key }
  }
  if (!history || ((history.pending || history.previous) && !history.key)) historyUnavailable.value = true
  else if (history.pending) historyKey.value = history.key
})

function retryHistory(key: string) {
  if (!key) return
  run('正在清理旧导出库…', async () => {
    try {
      await retryEHHistory(key)
      message.value = '旧导出库清理完成。'
    } finally {
      // A new phone receipt can supersede this key even if the path stays unchanged.
      historyRefresh.value++
    }
  })
}

function chooseEh(key: 'ehviewer_download' | 'ehviewer_database') {
  run('正在选择…', async () => {
    const path = await selectPath(key === 'ehviewer_download' ? 'directory' : 'file')
    if (path && eh.value) {
      if (key === 'ehviewer_database') manualExport()
      eh.value[key] = path
    }
  })
}

function saveEh(draft: Paths) {
  if (exportConflict.value || staleRollback.value) return
  run('正在保存…', async () => {
    try {
      await configure({ mode: 'save', legacy_config: '', legacy_database: '',
        expected_ehviewer_database: originalExport.value, paths: { ...draft },
        ...(rollbackKey.value ? { ehviewer_rollback_key: rollbackKey.value } : {}) })
    } catch (cause) {
      if (rollbackKey.value) {
        const latest = await currentPaths().catch(() => null)
        if (latest?.database === draft.database && latest.ehviewer_database !== props.paths.ehviewer_database) {
          emit('configured', latest)
        }
        historyRefresh.value++
      }
      throw cause
    }
    // Configure resolves relative paths and home-directory aliases.
    const saved = await currentPaths().catch(() => draft)
    emit('configured', saved)
    eh.value = undefined
    message.value = saved.ehviewer_download ? '已保存。点击「快速扫描」同步下载记录。' : '已保存。未设置下载目录，无法扫描 EhViewer。'
  })
}

function save(source: LocalSource, scan = false) {
  run('正在保存…', async () => {
    const saved = await saveLocalSource(source)
    const index = sources.value.findIndex(s => s.id === saved.id)
    if (index === -1) sources.value.unshift(saved)
    else sources.value[index] = saved
    showSourcePage(saved.id)
    local.value = undefined
    emit('changed', sources.value, saved.id)
    message.value = saved.disabled ? '已停用，保留原有记录。' : '已保存「' + saved.name + '」。点击「快速扫描并预览」检查漫画。'
    if (scan) emit('preview', saved.id)
  })
}

function askToRemove(source: LocalSource) {
  run('正在核对登记…', async () => {
    removal.value = { source, ...await previewLocalRemoval(source.id) }
  })
}

function remove() {
  if (!removal.value) return
  const { source, token } = removal.value
  run('正在移除…', async () => {
    await removeLocalSource(source.id, token)
    sources.value = sources.value.filter(s => s.id !== source.id)
    removal.value = undefined
    emit('changed', sources.value, source.id)
  })
}
</script>

<template>
  <dialog ref="dialog" role="dialog" aria-labelledby="sources-heading" @cancel.prevent="back"
          class="m-auto w-full max-w-3xl rounded-2xl bg-white text-sm text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <div class="flex max-h-[calc(100dvh-3rem)] flex-col">
      <header class="flex shrink-0 items-center gap-2 border-b border-slate-200 px-6 py-4">
        <UiIcon name="folder" class="size-5 text-teal-700" />
        <h2 id="sources-heading" tabindex="-1" class="text-lg font-semibold outline-none!">{{ heading }}</h2>
      </header>
      <fieldset ref="list" :key="heading" :disabled="!!busy" class="min-h-0 min-w-0 overflow-auto px-6 py-5">
        <LocalSourceForm v-if="local" :source="local.source" @save="save" @choose="run('正在选择…', $event)" />
        <form v-else-if="eh" id="eh-form" class="space-y-5" @submit.prevent="saveEh(eh)">
          <div>
            <label for="downloads" class="font-medium">EhViewer 下载目录</label>
            <div class="mt-1 flex gap-2">
              <input id="downloads" v-model="eh.ehviewer_download" placeholder="选择「编号-标题」或纯编号目录的上一级">
              <button type="button" class="secondary" @click="chooseEh('ehviewer_download')">选择目录</button>
              <button v-if="eh.ehviewer_download" type="button" class="secondary" aria-label="打开下载源目录"
                      @click="run('正在打开…', () => reveal(eh!.ehviewer_download))">打开</button>
            </div>
            <p class="hint">例如原件在 EhViewer/123456-四季，请选择 EhViewer。也可选空目录接收手机同步，每批在电脑确认后只追加整本新目录。</p>
          </div>
          <div>
            <label for="export" class="font-medium">EhViewer 导出库（可选）</label>
            <div class="mt-1 flex gap-2">
              <input id="export" v-model="eh.ehviewer_database" placeholder="选择 EhViewer 导出的数据库文件" @input="manualExport">
              <button type="button" class="secondary" @click="chooseEh('ehviewer_database')">选择文件</button>
            </div>
            <p class="hint">有导出库时会同步标题、标签等资料。留空时，新书按文件夹名称建档。</p>
            <div v-if="exportConflict" role="alert" class="mt-2 rounded-lg bg-amber-50 p-3 text-amber-900 wrap-anywhere">
              <p>电脑的导出库已切换。当前路径 · {{ paths.ehviewer_database || '未设置' }}</p>
              <p class="mt-1 flex gap-2">
                <button type="button" class="secondary" @click="useExport(paths.ehviewer_database)">使用当前路径</button>
                <button type="button" class="secondary" @click="useExport(eh.ehviewer_database, rollbackKey)">保留我的输入</button>
              </p>
            </div>
            <div v-else-if="showRollbackWarning" class="mt-2 rounded-lg bg-amber-50 p-3 text-amber-900 wrap-anywhere">
              <p role="alert">{{ error || '原先选定的回退版本已变化或不可用。请重新选择上一份，或手动选择导出库。' }}</p>
              <button type="button" class="secondary mt-2" @click="useExport(paths.ehviewer_database)">使用当前路径</button>
            </div>
            <p v-else-if="exportUpdated" class="hint" role="status">手机同步更新了导出库，请核对路径后保存。</p>
            <div v-if="previousExport" class="mt-2 rounded-lg bg-slate-50 p-3">
              <p class="select-text wrap-anywhere">上一份导出库 · {{ previousExport.path }}</p>
              <p class="hint">回退只切换路径，保存后生效。不会改写原文件或自动扫描。</p>
              <button type="button" class="secondary mt-2" :disabled="rollbackKey === previousExport.key && !staleRollback"
                      @click="useExport(previousExport.path, previousExport.key)">改用上一份</button>
            </div>
            <div v-if="historyKey || historyUnavailable" class="mt-2 rounded-lg bg-amber-50 p-3 text-amber-900">
              <template v-if="historyKey">
                <p v-if="previousExport">当前工作库有更早的导出库副本待清理。</p>
                <p v-else>暂时无法核实旧导出库，相关文件会保留。</p>
                <p>请检查磁盘连接和文件占用。重试只清理已核实的更早副本，保留当前和上一份导出库，不会保存表单修改。</p>
                <button type="button" class="secondary mt-2" @click="retryHistory(historyKey)">重试清理旧导出库</button>
              </template>
              <template v-else>
                <p>暂时无法核实当前工作库的旧导出库。请确认磁盘已连接后重试。</p>
                <button type="button" class="secondary mt-2" @click="historyRefresh++">重新检查旧导出库</button>
              </template>
            </div>
            <p v-else-if="message" role="status" class="mt-2 text-teal-800">{{ message }}</p>
          </div>
          <p v-if="paths.ehviewer_download && !eh.ehviewer_download" class="text-amber-800">保存后会解除下载目录关联，保留漫画记录和原件。</p>
          <p class="rounded-lg bg-slate-50 p-3 text-slate-600">保存只更新路径。返回「漫画来源」后，点击「快速扫描」开始同步。</p>
        </form>
        <div v-else-if="removal" class="space-y-3 leading-6 wrap-anywhere">
          <h3 class="font-semibold">{{ removal.source.name }} · {{ removal.source.root }}</h3>
          <p>保留 {{ removal.keep }} 本有入库登记的作品，解除来源关联。待重打的作品也会保留。</p>
          <p class="font-medium text-rose-800">删除 {{ removal.remove }} 本无入库登记的作品记录及其专属关联。</p>
          <p>原件与 CBZ 均保留。若只是暂时离线，建议停用来源以保留设置和全部记录。</p>
        </div>
        <div v-else-if="loaded" class="space-y-4">
          <section aria-label="EhViewer">
            <div class="flex items-center justify-between gap-4">
              <div class="min-w-0 flex-1 wrap-anywhere">
                <h3 class="font-semibold">EhViewer</h3>
                <p v-if="paths.ehviewer_download" class="hint select-text">下载目录 · {{ paths.ehviewer_download }}</p>
                <p v-else class="hint">识别「编号-标题」或纯编号文件夹，也可接收手机 Viewer 同步。</p>
                <p v-if="paths.ehviewer_database" class="hint select-text">导出库 · {{ paths.ehviewer_database }}</p>
              </div>
              <button v-if="paths.ehviewer_download" class="primary shrink-0" @click="emit('scan')"><UiIcon name="scan" />快速扫描</button>
              <button class="secondary" @click="editEh">{{ paths.ehviewer_download ? '编辑 EhViewer' : '设置 EhViewer' }}</button>
            </div>
            <p v-if="paths.ehviewer_download" class="hint">
              快速扫描会直接同步工作库<template v-if="paths.kavita_library">，并核验 EhViewer 已登记的 CBZ</template>。{{ scanCleanup }}
            </p>
          </section>
          <section aria-label="本地目录" class="border-t border-slate-200 pt-4">
            <div class="flex items-center justify-between gap-4">
              <div>
                <h3 class="font-semibold">本地目录</h3>
                <p class="hint">存放图片或 ZIP 的文件夹。支持多个目录，后台扫描完成后查看预览，确认才导入。</p>
                <p v-if="paths.kavita_library && sources.length" class="hint">快速扫描会核验本来源已登记的 CBZ，直接更新入库状态。</p>
                <p v-if="readySource" class="hint">仅保留最近完成的一次预览，切换工作库或退出后需重新扫描。</p>
              </div>
              <button :class="sources.length ? 'secondary' : 'primary'" @click="local = {}">
                <UiIcon name="plus" />添加本地目录
              </button>
            </div>
            <div v-if="sources.length" class="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs">
              <ListSort v-model="order" :fields="fields" />
              <ListPager v-if="pages > 1" label="本地目录" :page="page" :pages="pages" :disabled="!!busy" @change="page = $event" />
            </div>
            <div v-if="sources.length" class="mt-3 divide-y divide-slate-200 rounded-xl border border-slate-200">
              <article v-for="s in visible" :key="s.id" class="flex flex-wrap items-center gap-2 px-3 py-3">
                <div class="min-w-0 flex-1 basis-48 wrap-anywhere">
                  <h4 class="font-medium">{{ s.name }} <span v-if="s.disabled" class="text-xs text-amber-800">已停用</span></h4>
                  <p class="hint select-text">{{ s.root }}</p>
                  <p v-if="s.rules?.length || s.ignored?.length" class="hint">目录规则 {{ s.rules?.length ?? 0 }} · 已忽略单本 {{ s.ignored?.length ?? 0 }}</p>
                </div>
                <button v-if="readySource === s.id" class="primary" @click="emit('review')">查看预览</button>
                <button :class="readySource === s.id ? 'secondary' : 'primary'" :disabled="s.disabled" @click="emit('preview', s.id)">
                  <UiIcon name="scan" />{{ readySource === s.id ? '重新快速扫描' : '快速扫描并预览' }}
                </button>
                <button class="secondary" @click="local = { source: s }">编辑</button>
                <button class="text-slate-600 hover:bg-slate-100" @click="save({ ...s, disabled: !s.disabled })">{{ s.disabled ? '启用' : '停用' }}</button>
                <button class="text-rose-800 hover:bg-rose-50" @click="askToRemove(s)">移除</button>
              </article>
            </div>
          </section>
        </div>
        <button v-else-if="error" class="secondary" @click="load">重新读取来源</button>
      </fieldset>
      <p v-if="error && !showRollbackWarning" role="alert" class="max-h-24 shrink-0 overflow-auto px-6 pb-3 whitespace-pre-wrap text-rose-800 wrap-anywhere">{{ error }}</p>
      <footer class="flex shrink-0 items-center justify-end gap-3 border-t border-slate-200 bg-slate-50 px-6 py-3">
        <span v-if="busy" class="mr-auto text-slate-600" role="status">{{ busy }}</span>
        <span v-else-if="message && !local && !eh && !removal" class="mr-auto truncate text-teal-800" role="status" :title="message">{{ message }}</span>
        <button class="secondary" :disabled="!!busy" @click="back">{{ local || eh || removal ? '取消' : '关闭' }}</button>
        <template v-if="local">
          <button :class="local.source?.disabled ? 'primary' : 'secondary'" :disabled="!!busy" type="submit" form="source-form">保存来源</button>
          <button v-if="!local.source?.disabled" class="primary" :disabled="!!busy" type="submit" form="source-form" value="preview">保存并预览</button>
        </template>
        <button v-else-if="eh" class="primary" :disabled="!!busy || exportConflict || staleRollback || !(eh.ehviewer_download || eh.ehviewer_database || paths.ehviewer_download || paths.ehviewer_database)"
                type="submit" form="eh-form">保存来源</button>
        <button v-else-if="removal" class="bg-rose-700 text-white" :disabled="!!busy" @click="remove">确认移除</button>
      </footer>
    </div>
  </dialog>
</template>

<style scoped>
@reference "./style.css";
.hint { @apply mt-1 text-xs leading-5 text-slate-600; }
input { @apply min-w-0 flex-1 rounded-lg border border-slate-300 bg-white px-2 py-1.5 text-sm outline-teal-700; }
</style>
