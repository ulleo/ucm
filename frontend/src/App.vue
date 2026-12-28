<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { openLibrary, type Page } from './library'
import LibraryBrowser from './LibraryBrowser.vue'
import TaskBar from './TaskBar.vue'
import LibraryTools from './LibraryTools.vue'
import { scanCleanup } from './status'
import UiIcon from './UiIcon.vue'
import { provideTasks } from './tasks'
import { startDeepScan, startPackAll, startScan, startTargetScan } from './taskApi'
import Settings from './Settings.vue'
import MangaSources from './MangaSources.vue'
import LocalPreviewDialog from './LocalPreviewDialog.vue'
import WebPDialog from './WebPDialog.vue'
import { startWebPInventory, startWebPRestore } from './webp'
import { startLocalPreview, type LocalPreviewRef, type LocalSource } from './local'
import { currentPaths, resume, selectPath, type Paths } from './settings'

const browser = ref<InstanceType<typeof LibraryBrowser>>()
const { start, progress, running, restoreTasks } = provideTasks(() => browser.value?.refresh())
const generation = ref(0)
const settings = ref(false)
const sources = ref(false)
const review = ref<InstanceType<typeof LocalPreviewDialog>>()
const ready = ref<LocalPreviewRef>()
const webp = ref<InstanceType<typeof WebPDialog>>()
const inventory = ref('')
const paths = shallowRef<Paths>()
const target = computed(() => paths.value?.kavita_library)
const pathError = ref(false)
const libraryChanged = ref(false)
const confirmations = {
  pack: {
    title: '全库打包',
    label: '开始打包',
    get details() {
      return [
        ...(target.value ? ['目标目录 · ' + target.value] : []),
        '按已保存的整理信息打包全部已分组漫画，不受当前筛选影响。包括已分组的待整理作品。已入库且路径和元数据核验通过的作品会自动跳过。',
      ]
    },
    launch: () => start(startPackAll),
  },
  verify: {
    title: '深度校验',
    label: '开始校验',
    details: [
      '将同步 EhViewer 下载记录，并逐页校验对应 CBZ 的 CRC。不会扫描本地目录。耗时较长，期间可继续浏览。',
      scanCleanup,
      '发现损坏的 CBZ 时，会在工作库中将对应作品标记为待重打，不会修改下载源或 CBZ 文件。',
    ],
    launch: () => start(startDeepScan),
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

// Closing the task notice shouldn't require another scan of a large source.
watch(progress, task => {
  if (task?.status !== 'completed') return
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
async function readPaths() {
  const id = ++pathRequest
  paths.value = undefined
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

function opened(result: Page) {
  generation.value++
  inventory.value = ''
  ready.value = undefined
  restoreTasks(!!result.writable)
  page.value = result
  readPaths()
  settings.value = false
  libraryChanged.value = false
  error.value = ''
}

function saved(changed: boolean) {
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

onMounted(() => load(true))

async function askToStart(task: Confirmation) {
  confirmTask.value = task
  await nextTick()
  taskDialog.value?.showModal()
}

function startConfirmedTask() {
  if (!confirmTask.value || busy.value || running.value) return
  const task = confirmTask.value
  taskDialog.value?.close()
  if (task === confirmations.pack && !target.value) return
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
    error.value = cause instanceof Error ? cause.message : '无法读取整理库，请重新选择。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <main class="flex h-screen flex-col" :aria-busy="busy">
    <header class="app-bar flex shrink-0 items-center gap-3 border-b border-slate-200 bg-white">
      <div class="flex min-w-0 items-center gap-3">
        <img src="/ucm.svg" alt="" class="size-9 shrink-0 scale-[calc(1024/824)]">
        <span class="shrink-0 text-lg font-semibold tracking-tight" :class="{ 'max-[1030px]:hidden': page }">ucm</span>
        <div v-if="page" class="min-w-0 min-[1031px]:ml-1 min-[1031px]:border-l min-[1031px]:border-slate-200 min-[1031px]:pl-4">
          <div class="flex items-center gap-1.5 whitespace-nowrap text-xs text-slate-600">
            <span class="truncate text-sm font-semibold text-slate-800" :title="page.name">{{ page.name }}</span>
            <span class="size-1.5 shrink-0 rounded-full" :class="!page.writable ? 'bg-slate-400' : running ? 'bg-amber-500' : 'bg-emerald-600'"></span>
            <span class="shrink-0">{{ !page.writable ? '只读模式' : running ? '工作库 · 暂停写入' : '工作库 · 可写' }}</span>
          </div>
          <p v-if="target" :title="target" class="truncate text-xs text-slate-600">目标目录 · {{ target }}</p>
          <button v-else-if="pathError" class="p-0! text-xs! text-rose-800" @click="readPaths">无法读取路径，点击重试</button>
          <p v-else-if="!target && paths" class="text-xs text-amber-800">打包前请在「设置」中选择目标目录</p>
        </div>
      </div>
      <div class="ml-auto flex shrink-0 items-center gap-2">
        <template v-if="page?.writable">
          <button class="secondary" :disabled="busy || running || !paths" aria-haspopup="dialog"
                  title="添加和扫描本地目录或 EhViewer 下载目录" @click="sources = true">
            <UiIcon name="folder" />漫画来源
          </button>
          <LibraryTools :no-target="!target" :no-download="!paths?.ehviewer_download" :disabled="busy || running"
                        @verify="askToStart(confirmations.verify)" @open="openReadOnly" @restore="scanTarget"
                        @webp="convertWebP" @restore-webp="restoreWebP" />
          <button class="primary" :disabled="busy || running || !target" aria-haspopup="dialog" @click="askToStart(confirmations.pack)">
            <UiIcon name="box" />全库打包
          </button>
        </template>
        <button v-else-if="page" class="secondary" :disabled="busy || running" @click="load()"><UiIcon name="folder" />只读打开…</button>
        <span v-if="page" class="mx-1 h-5 border-l border-slate-200"></span>
        <button class="hover:bg-slate-100" aria-haspopup="dialog" :disabled="busy || running" @click="settings = true">
          <UiIcon name="settings" />设置
        </button>
      </div>
    </header>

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
             @review="openReview" @connected="browser?.refresh()" />
    <p v-if="error" role="alert" class="max-h-20 overflow-auto bg-rose-50 px-6 py-2 text-center text-sm wrap-anywhere text-rose-800">{{ error }}</p>
    <LibraryBrowser v-if="page" ref="browser" :key="generation" :initial="page" :no-target="!target" :can-add-source="!!paths" @sources="sources = true" />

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
          {{ busy ? '正在打开…' : '只读打开…' }}
        </button>
        <button class="primary px-5! py-2.5!" :disabled="busy || running" @click="settings = true">打开、新建或导入工作库</button>
      </div>
    </section>
  </main>
  <MangaSources v-if="sources && paths" :paths="paths" :ready-source="ready?.source" @configured="paths = $event"
                @changed="changeSources" @close="sources = false" @preview="preview" @review="openReview" @ready="ready = $event"
                @scan="sources = false; start(startScan)" />
  <LocalPreviewDialog v-if="ready" :key="ready.task" ref="review" :task="ready.task" />
  <WebPDialog v-if="inventory && target" :key="inventory" ref="webp" :task="inventory" :target="target" @rescan="convertWebP(true)" />
  <Settings v-if="settings" :writable="!!page?.writable" :draft-count="browser?.draftCount" @opened="opened" @synced="browser?.refresh()"
            @saved="saved" @cancel="settings = false" />
  <dialog v-if="confirmTask" ref="taskDialog" role="dialog" aria-labelledby="task-heading" aria-describedby="task-description"
          class="m-auto w-full max-w-md rounded-2xl bg-white p-6 text-slate-800 shadow-xl backdrop:bg-slate-950/30"
          @close="confirmTask = undefined">
    <h2 id="task-heading" class="text-xl font-semibold">{{ confirmTask.title }}</h2>
    <div id="task-description" class="my-4 wrap-anywhere space-y-2 text-sm leading-6 text-slate-600">
      <p v-for="line in confirmTask.details" :key="line">{{ line }}</p>
    </div>
    <div class="flex justify-end gap-3">
      <button class="secondary" autofocus @click="taskDialog?.close()">取消</button>
      <button class="primary" :disabled="busy || running" @click="startConfirmedTask">
        {{ confirmTask.label }}
      </button>
    </div>
  </dialog>
</template>

<style scoped>
.app-bar { padding: 0.8rem var(--gutter); }
@media (max-height: 640px) {
  .app-bar { padding-block: 0.5rem; }
}
@media (max-width: 960px) {
  .app-bar :deep(button) { padding-inline: 0.55rem; font-size: 0.8125rem; }
}
</style>
