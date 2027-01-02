<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { openLibrary, type Page, type RepackSelection } from './library'
import BatchPackDialog from './BatchPackDialog.vue'
import DesktopToolbar from './DesktopToolbar.vue'
import LibraryBrowser from './LibraryBrowser.vue'
import TaskBar from './TaskBar.vue'
import LibraryTools from './LibraryTools.vue'
import { scanCleanup } from './status'
import UiIcon from './UiIcon.vue'
import { provideTasks } from './tasks'
import { startDeepScan, startDeepScanWithWebP, startScan, startTargetScan } from './taskApi'
import Settings from './Settings.vue'
import MangaSources from './MangaSources.vue'
import LocalPreviewDialog from './LocalPreviewDialog.vue'
import WebPDialog from './WebPDialog.vue'
import { startWebPInventory, startWebPRestore } from './webp'
import { startLocalPreview, type LocalPreviewRef, type LocalSource } from './local'
import { currentPaths, resume, selectPath, type Paths } from './settings'

const emit = defineEmits<{ restored: [opened: boolean]; workspace: []; published: [] }>()

const browser = ref<InstanceType<typeof LibraryBrowser>>()
const { start, progress, running, restoreTasks } = provideTasks(() => browser.value?.refresh())
defineExpose({ refreshSynced: () => browser.value?.refresh(), refreshExport: () => readPaths(true) })
const generation = ref(0)
const settings = ref(false)
const sources = ref(false)
const review = ref<InstanceType<typeof LocalPreviewDialog>>()
const ready = ref<LocalPreviewRef>()
const webp = ref<InstanceType<typeof WebPDialog>>()
const inventory = ref('')
const paths = shallowRef<Paths>()
const target = computed(() => paths.value?.kavita_library)
const workspaceName = computed(() => {
  const name = page.value?.name ?? ''
  return /^workspace(?:-\d{8}-\d{6}(?:-\d+)?)?\.db$/i.test(name) && page.value?.writable ? '我的漫画' : name
})
const pathError = ref(false)
const libraryChanged = ref(false)
const checkSourceWebP = ref(true)
const packMode = ref<'all' | 'selected'>()

async function loadRepack(): Promise<RepackSelection> {
  if (!browser.value) throw new Error('工作库暂不可用。')
  return browser.value.loadRepack()
}

const confirmations = {
  verify: {
    title: '深度扫描',
    label: '开始扫描',
    get details() {
      return [
        target.value
          ? '逐本核验 EhViewer 和本地漫画已登记的 CBZ，逐页校验 CRC。耗时较长，期间可继续浏览。'
          : '未设置目标目录，跳过 CBZ 核验。',
        paths.value?.ehviewer_download
          ? 'EhViewer 下载目录可用时会同步下载记录。' + scanCleanup
          : '未设置 EhViewer 下载目录，跳过下载同步和缺源清理。',
        ...(target.value ? ['缺包或损坏的已入库作品将退回「已整理」，标记为待重打。核验通过可恢复「已入库」。'] : []),
        '不会修改原件或 CBZ 文件，也不会清理本地漫画记录或导入本地新书。',
      ]
    },
    launch: () => start(checkSourceWebP.value ? startDeepScanWithWebP : startDeepScan),
  },
  readOnly: {
    title: '只读打开其他工作库？',
    label: '仍然打开',
    get details() { return [`有 ${browser.value?.draftCount} 本漫画的编辑尚未保存。打开其他工作库后，这些修改会丢失。`] },
    launch: () => load(),
  },
}
interface Confirmation {
  title: string
  label: string
  details: string[]
  launch: () => void
}
const confirmTask = shallowRef<Confirmation>()
const taskDialog = ref<HTMLDialogElement>()
const page = ref<Page>()
const busy = ref(false)
const error = ref('')
const resumeError = ref('')

// Closing the task notice shouldn't require another scan of a large source.
watch(progress, task => {
  if (task?.status !== 'completed') return
  emit('published')
  if (task.phase === 'webp_inventory') inventory.value = task.task_id
  else if (task.phase !== 'webp_trial') inventory.value = ''
  if (task.phase === 'local_preview' && task.result?.source_id) {
    ready.value = { task: task.task_id, source: task.result.source_id }
  }
  if (task.phase === 'local_apply') ready.value = undefined
})

function convertWebP(rescan = false) {
  if (!target.value || busy.value || running.value) return
  if (webp.value && !rescan) webp.value.open()
  else {
    inventory.value = ''
    start(startWebPInventory)
  }
}

async function restoreWebP() {
  if (!target.value || busy.value || running.value) return
  busy.value = true
  error.value = ''
  try {
    const path = await selectPath('file')
    if (!path) return
    if (!path.toLowerCase().endsWith('.cbz.bak')) throw new Error('请选择完整的 .cbz.bak 备份文件。')
    await askToStart({
      title: '还原 WebP 转换备份',
      label: '确认还原',
      details: [
        '备份文件 · ' + path,
        '目标书库 · ' + target.value,
        '核验通过后会替换对应的 CBZ、恢复工作库登记并保留备份。若转换后文件或整理资料有变化，将停止还原。',
      ],
      launch: () => start(() => startWebPRestore(path)),
    })
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '无法选择备份文件。'
  } finally {
    busy.value = false
  }
}

function changeSources(list: LocalSource[], id: string) {
  if (ready.value?.source === id) {
    if (progress.value?.task_id === ready.value.task) progress.value = undefined
    ready.value = undefined
  }
  browser.value?.refreshSources(list)
}

function preview(id: string) {
  sources.value = false
  start(() => startLocalPreview(id))
}

async function openReview() {
  sources.value = false
  await nextTick()
  review.value?.open()
}

let pathRequest = 0
async function readPaths(keepEditor = false) {
  const id = ++pathRequest
  if (!keepEditor) paths.value = undefined
  pathError.value = false
  if (!page.value?.writable) return
  try {
    const saved = await currentPaths()
    if (id !== pathRequest) return
    paths.value = saved
    if (!saved.kavita_library) libraryChanged.value = false
  } catch {
    if (id === pathRequest) pathError.value = true
  }
}

function configured(saved: Paths) {
  ++pathRequest
  paths.value = saved
  pathError.value = false
}

function opened(result: Page) {
  emit('workspace')
  packMode.value = undefined
  generation.value++
  inventory.value = ''
  ready.value = undefined
  restoreTasks(!!result.writable)
  page.value = result
  readPaths()
  settings.value = false
  libraryChanged.value = false
  resumeError.value = ''
  error.value = ''
}

function saved(changed: boolean) {
  if (changed) emit('workspace')
  settings.value = false
  inventory.value = ''
  if (progress.value?.phase === 'webp_inventory') progress.value = undefined
  if (changed) libraryChanged.value = true
  readPaths()
  browser.value?.refresh()
}

function scanTarget() {
  if (!target.value) return
  start(async () => {
    const id = await startTargetScan()
    libraryChanged.value = false
    return id
  })
}

onMounted(async () => {
  await load(true)
  emit('restored', !!page.value)
})

async function askToStart(task: Confirmation) {
  if (task === confirmations.verify) checkSourceWebP.value = true
  confirmTask.value = task
  await nextTick()
  taskDialog.value?.showModal()
}

function startConfirmedTask() {
  if (!confirmTask.value || busy.value || running.value) return
  const task = confirmTask.value
  taskDialog.value?.close()
  task.launch()
}

function openReadOnly() {
  if (browser.value?.draftCount) askToStart(confirmations.readOnly)
  else load()
}

async function load(restore = false) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await (restore ? resume() : openLibrary())
    if (result) opened(result)
  } catch (cause) {
    const message = cause instanceof Error ? cause.message : '无法读取整理库，请重新选择。'
    if (restore) resumeError.value = message
    else error.value = message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <main class="organizer flex h-screen flex-col" :aria-busy="busy">
    <DesktopToolbar>
      <slot name="navigation">
        <img src="/ucm.svg" alt="" class="size-9 shrink-0 scale-[calc(1024/824)]">
        <span class="shrink-0 text-lg font-semibold tracking-tight" :class="{ 'max-[1030px]:hidden': page }">ucm</span>
      </slot>
      <div v-if="page" class="toolbar-context">
        <div class="flex items-center gap-1.5 whitespace-nowrap text-xs text-slate-600">
          <span class="truncate text-sm font-semibold text-slate-800" :title="workspaceName">{{ workspaceName }}</span>
          <span class="size-1.5 shrink-0 rounded-full" :class="!page.writable ? 'bg-slate-400' : running ? 'bg-amber-500' : 'bg-emerald-600'"></span>
          <span class="shrink-0">{{ !page.writable ? '只读模式' : running ? '暂停写入' : '可写' }}</span>
        </div>
        <button v-if="pathError" class="block! max-w-full truncate p-0! text-xs! text-rose-800" title="无法读取路径，点击重试" @click="readPaths()">无法读取路径，点击重试</button>
        <p v-else-if="target" :title="target" class="truncate text-xs text-slate-600">目标目录 · {{ target }}</p>
        <button v-else-if="paths && page.writable" class="choose-target" :disabled="busy || running" aria-haspopup="dialog"
                title="打开工作库与打包设置，选择存放 CBZ 的目标目录" @click="settings = true">
          选择目标目录<UiIcon name="next" class="size-3.5" />
        </button>
      </div>
      <div class="organize-actions ml-auto flex shrink-0 items-center gap-2">
        <template v-if="page?.writable">
          <button class="primary" :disabled="busy || running || !paths" aria-haspopup="dialog"
                  title="添加和扫描本地目录或 EhViewer 下载目录" @click="sources = true">
            <UiIcon name="folder" />漫画来源
          </button>
          <button class="secondary" :disabled="busy || running || !target" aria-haspopup="dialog"
                  :title="target ? '全库打包，或从筛选结果中勾选漫画重打' : '请先选择目标目录'" @click="packMode = 'all'">
            <UiIcon name="box" />批量打包
          </button>
          <LibraryTools :no-target="!target" :no-download="!paths?.ehviewer_download" :disabled="busy || running"
                        @verify="askToStart(confirmations.verify)" @open="openReadOnly" @restore="scanTarget"
                        @webp="convertWebP" @restore-webp="restoreWebP" />
        </template>
        <button v-else-if="page" class="secondary" :disabled="busy || running" @click="load()"><UiIcon name="folder" />只读打开…</button>
        <span v-if="page" class="mx-1 h-5 border-l border-slate-200"></span>
        <button class="hover:bg-slate-100" aria-haspopup="dialog" :disabled="busy" @click="settings = true">
          <UiIcon name="settings" />设置
        </button>
      </div>
    </DesktopToolbar>

    <section v-if="libraryChanged && target" aria-label="书库变更提醒"
             class="flex shrink-0 items-center gap-3 border-b border-teal-200 bg-teal-50 px-(--gutter) py-3 text-teal-950">
      <UiIcon name="library" class="size-5 text-teal-700" />
      <div role="status" class="min-w-0 flex-1">
        <p class="text-sm font-semibold">书库位置已更改，新目录尚未扫描</p>
        <p class="mt-0.5 text-xs leading-5">登记在其他书库的作品会从「已入库」退回「已整理」，保留原路径和 CBZ。扫描通过后恢复「已入库」。</p>
      </div>
      <button class="primary" :disabled="busy || running" @click="scanTarget">从 CBZ 恢复</button>
      <button class="text-teal-900 hover:bg-teal-100" @click="libraryChanged = false">关闭</button>
    </section>
    <TaskBar :can-review="!!ready" :has-target="!!target" :has-inventory="!!inventory" @webp="convertWebP"
             @review="openReview" @connected="browser?.refresh()" @detail="browser?.showDetail($event)" />
    <p v-if="error" role="alert" class="max-h-20 overflow-auto bg-rose-50 px-6 py-2 text-center text-sm wrap-anywhere text-rose-800">{{ error }}</p>
    <div v-else-if="resumeError && !busy" role="alert" class="flex shrink-0 items-center justify-center gap-3 bg-rose-50 px-6 py-2 text-sm text-rose-800">
      <span class="max-h-20 overflow-auto wrap-anywhere">{{ resumeError }}</span>
      <button class="secondary shrink-0" :disabled="running" @click="load(true)">重试打开</button>
    </div>
    <LibraryBrowser v-if="page" ref="browser" :key="generation" :initial="page" :no-target="!target"
                    :disable-webp="paths?.disable_webp" :can-add-source="!!paths" @sources="sources = true" @repack="packMode = 'selected'" />

    <p v-else-if="busy" role="status" class="m-auto text-sm text-slate-600">正在打开漫画…</p>
    <section v-else class="m-auto flex min-h-0 flex-col items-center overflow-auto px-6 py-6 text-center">
      <svg aria-hidden="true" width="208" height="128" viewBox="0 0 208 128">
        <circle cx="104" cy="63" r="62" fill="#ddf2ee" />
        <g stroke="#134e4a" stroke-width="2.5" stroke-linejoin="round">
          <rect x="48" y="37" width="22" height="62" rx="3" fill="#5bc7b4" />
          <rect x="70" y="20" width="27" height="79" rx="3" fill="#fff" />
          <rect x="97" y="32" width="19" height="67" rx="3" fill="#0f766e" />
          <g transform="rotate(-19 118 38)">
            <rect x="118" y="38" width="23" height="64" rx="3" fill="#ffc572" />
            <path d="M118 48h23m-23 44h23" />
          </g>
          <path d="M48 48h22M48 86h22M70 32h27M70 86h27M84 42v22M24 99h160" />
          <path stroke="white" d="M107 43v17M107 80v7" />
        </g>
      </svg>
      <h1 class="mt-5 text-2xl font-semibold">打开工作库</h1>
      <p class="mt-3 text-sm leading-6 text-slate-600">
        工作库保存漫画资料和整理进度。<br>打开后，在「漫画来源」添加本地图片、ZIP 或 EhViewer 下载目录。
      </p>
      <div class="mt-7 flex gap-3">
        <button class="secondary px-5! py-2.5!" :disabled="busy || running" @click="load()">
          <UiIcon name="folder" />
          只读打开…
        </button>
        <button class="primary px-5! py-2.5!" :disabled="busy || running" @click="settings = true">打开、新建或导入工作库</button>
      </div>
    </section>
  </main>
  <BatchPackDialog v-if="packMode && target && page?.writable" :target="target" :disabled="busy || running" :webp-enabled="!paths?.disable_webp"
                   :selected-only="packMode === 'selected'" :load="loadRepack" @close="packMode = undefined" />
  <MangaSources v-if="sources && paths" :paths="paths" :ready-source="ready?.source" @configured="configured"
                @changed="changeSources" @close="sources = false" @preview="preview" @review="openReview" @ready="ready = $event"
                @scan="sources = false; start(startScan)" />
  <LocalPreviewDialog v-if="ready" :key="ready.task" ref="review" :task="ready.task" @detail="browser?.showDetail($event)" />
  <WebPDialog v-if="inventory && target" :key="inventory" ref="webp" :task="inventory" :target="target"
              @rescan="convertWebP(true)" @detail="browser?.showDetail($event)" />
  <Settings v-if="settings" :writable="!!page?.writable" :running="running" :draft-count="browser?.draftCount" @opened="opened" @synced="browser?.refresh()"
            @saved="saved" @cancel="settings = false" />
  <dialog v-if="confirmTask" ref="taskDialog" role="dialog" aria-labelledby="task-heading" aria-describedby="task-description"
          class="m-auto w-full max-w-md rounded-2xl bg-white p-6 text-slate-800 shadow-xl backdrop:bg-slate-950/30"
          @close="confirmTask = undefined">
    <h2 id="task-heading" class="text-xl font-semibold">{{ confirmTask.title }}</h2>
    <div id="task-description" class="my-4 wrap-anywhere space-y-2 text-sm leading-6 text-slate-600">
      <p v-for="line in confirmTask.details" :key="line">{{ line }}</p>
    </div>
    <label v-if="confirmTask === confirmations.verify" class="mb-4 flex cursor-pointer items-start gap-2 text-sm">
      <input v-model="checkSourceWebP" type="checkbox" aria-label="检查原件 WebP 能否解码" aria-describedby="source-webp-hint"
             class="mt-0.5 size-4 shrink-0 accent-teal-700">
      <span>检查原件 WebP 能否解码
        <span id="source-webp-hint" class="mt-1 block text-xs leading-5 text-slate-600">
          只读检查已登记的 EhViewer 和本地原件，按阅读器限制逐页解码 WebP，耗时较长。超出限制时提示未核验。取消勾选后，本次跳过原件解码。
        </span>
      </span>
    </label>
    <div class="flex justify-end gap-3">
      <button class="secondary" autofocus @click="taskDialog?.close()">取消</button>
      <button class="primary" :disabled="busy || running" @click="startConfirmedTask">
        {{ confirmTask.label }}
      </button>
    </div>
  </dialog>
</template>

<style scoped>
.organizer { color: var(--ink); background: var(--surface); }
.organizer :deep(:focus-visible) { outline-color: #5988bd; }
.organizer :deep(input:focus-visible:not([type=checkbox], [type=radio])),
.organizer :deep(textarea:focus-visible) { outline-width: 1px; }
.toolbar-context { display: flex; flex-direction: column; justify-content: center; }
button.choose-target {
  align-self: start;
  padding: 0;
  gap: 2px;
  font-size: 12px;
  color: var(--color-amber-800);
}
.choose-target:enabled:hover { text-decoration: underline; }
.organize-actions > button,
.organize-actions :deep([aria-controls="library-tools"]) { height: 34px; white-space: nowrap; }
@media (max-width: 960px) {
  .organize-actions { gap: 6px; }
  .organize-actions > button,
  .organize-actions :deep([aria-controls="library-tools"]) { padding-inline: 8px; font-size: 13px; }
}
</style>
