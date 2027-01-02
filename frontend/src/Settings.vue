<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { appVersion, configure, importTranslations, currentNetwork, currentPaths, preview, reveal, revealLogs, selectPath, syncTags, type NetworkSettings, type Paths, type Setup, type TagSyncResult } from './settings'
import UiIcon from './UiIcon.vue'
import { saveStartupMode, startupMode } from './desktopMode'
import BackupSettings from './BackupSettings.vue'
import AboutDialog from './AboutDialog.vue'
import RemoteSettings from './RemoteSettings.vue'
import type { Page } from './library'

const props = defineProps<{ writable: boolean; running?: boolean; draftCount?: number }>()
const emit = defineEmits<{ opened: [page: Page]; saved: [libraryChanged: boolean]; synced: []; cancel: [] }>()
const startup = ref(startupMode())
const startupFailed = ref(false)
function changeStartup() {
  try {
    saveStartupMode(startup.value)
    startupFailed.value = false
  } catch {
    startup.value = startupMode()
    startupFailed.value = true
  }
}

const actions = { open: '打开工作库', create: '新建工作库', import: '从旧库导入' }
const library = ['kavita_library', '书库', 'directory', '选择存放整理后 CBZ 的目标目录'] as const
const translation = ['translations', '标签翻译', 'file', '标签翻译文件（可选）'] as const
const ehviewer = [
  ['ehviewer_download', '下载源', 'directory', 'EhViewer 下载目录（可选）'],
  ['ehviewer_database', '导出库', 'file', 'EhViewer 导出文件（可选）'],
] as const

interface Draft {
  setup: Setup
  network: { cookie: string; proxy: string; delay: number | '' }
  savedNetwork?: NetworkSettings
}

function blank(mode: Setup['mode']): Draft {
  return {
    setup: { mode, legacy_config: '', legacy_database: '', paths: {
      database: '', ehviewer_download: '', ehviewer_database: '', kavita_library: '', translations: '',
    } },
    network: { cookie: '', proxy: '', delay: mode === 'create' ? 1.5 : '' },
  }
}

const currentDraft = reactive(blank('save'))
const draft = ref(props.writable ? currentDraft : blank('create'))
const setup = computed(() => draft.value.setup)
const convertWebP = computed({
  get: () => !setup.value.paths.disable_webp,
  set: enabled => { setup.value.paths.disable_webp = !enabled },
})
const network = computed(() => draft.value.network)
const networkFields = [['proxy', '代理地址'], ['cookie', 'Cookie']] as const
const busy = ref(false)
const panelBusy = ref(false)
const locked = computed(() => busy.value || panelBusy.value)
const error = ref('')
const savedPaths = ref<Paths>()
const savedLibrary = computed(() => savedPaths.value && ({
  database: savedPaths.value.database, target: savedPaths.value.kavita_library,
}))
const syncResult = ref<TagSyncResult & { file: string; action: string }>()
const syncing = ref<'导入' | '同步'>()
const current = computed(() => props.writable && setup.value.mode === 'save')

const tabs = computed(() => [
  { key: 'library', title: current.value ? '工作库与打包' : '工作库', icon: 'library' },
  { key: 'tags', title: '标签翻译', icon: 'tag' },
  { key: 'network', title: '网络与代理', icon: 'network' },
  { key: 'remote', title: '远程阅读', icon: 'read' },
  { key: 'viewer', title: 'Viewer 安装与更新', icon: 'device' },
  { key: 'backup', title: '备份与恢复', icon: 'restore' },
] as const)
type Tab = typeof tabs.value[number]['key']
const tab = ref<Tab>(props.running ? 'remote' : 'library')
const active = computed(() => tabs.value.find(t => t.key === tab.value)!)
const immediate = computed(() => tab.value === 'remote' || tab.value === 'viewer')
const switching = computed(() => props.writable && !current.value)
const scroll = ref<HTMLElement>()
const dialog = ref<HTMLDialogElement>()
const libraryDirty = computed(() => {
  const paths = savedPaths.value
  const next = currentDraft.setup.paths
  return !!paths && (paths.kavita_library !== next.kavita_library || !!paths.disable_webp !== !!next.disable_webp)
})
const networkDirty = computed(() => {
  const { network, savedNetwork } = currentDraft
  return !!savedNetwork && (networkFields.some(([key]) => network[key].trim() !== savedNetwork[key].trim())
    || network.delay !== '' && network.delay !== savedNetwork.delay)
})
const dirty = computed(() => libraryDirty.value || networkDirty.value)
const lastEditor = ref<'library' | 'network'>('library')
const editTab = computed(() => {
  if (switching.value || !networkDirty.value) return 'library'
  return libraryDirty.value ? lastEditor.value : 'network'
})
const pendingLabel = computed(() => {
  if (switching.value) return '正在切换工作库，原设置尚未保存'
  if (libraryDirty.value && networkDirty.value) return '工作库和网络设置有未保存的更改'
  return (networkDirty.value ? '网络与代理' : '工作库与打包') + '有未保存的更改'
})
const unsaved = ref(false)
const pathRows = computed(() => {
  return setup.value.mode === 'open' || setup.value.mode === 'import' ? [library, ...ehviewer, translation] : [library]
})
function disabled(key: Tab) {
  return (key === 'tags' && !current.value) || !!props.running && key !== 'remote' && key !== 'viewer'
}
function selectTab(key: Tab) {
  if (locked.value || disabled(key)) return
  if (tab.value === 'library' || tab.value === 'network') lastEditor.value = tab.value
  error.value = ''
  unsaved.value = false
  tab.value = key
  if (key === 'network') showNetwork()
}
async function move(event: KeyboardEvent) {
  if (locked.value || !['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const available = tabs.value.filter(t => !disabled(t.key))
  const index = available.findIndex(t => t.key === tab.value)
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? available.length - 1
    : (index + (event.key === 'ArrowUp' ? -1 : 1) + available.length) % available.length
  selectTab(available[next].key)
  await nextTick()
  dialog.value?.querySelector<HTMLButtonElement>('[aria-selected=true]')?.focus()
}
watch([tab, () => setup.value.mode], () => {
  if (scroll.value) scroll.value.scrollTop = 0
}, { flush: 'post' })
watch(() => props.running, running => {
  if (!running && current.value && !savedPaths.value) loadPaths()
})
const discardDrafts = ref(false)
const confirmDiscard = computed(() => !current.value && (props.draftCount ?? 0) > 0)
watch([() => props.draftCount, () => setup.value.mode, () => setup.value.paths.database], () => {
  discardDrafts.value = false
})
const canSubmit = computed(() => !!setup.value.paths.database.trim()
  && (setup.value.mode !== 'import' || !!setup.value.legacy_database.trim())
  && (!confirmDiscard.value || discardDrafts.value))
const submitLabel = computed(() => {
  const mode = setup.value.mode
  if (mode === 'save') return '保存设置'
  return mode === 'import' ? '备份并导入' : actions[mode]
})

async function run(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try { await action() }
  catch (cause) { error.value = cause instanceof Error ? cause.message : '操作失败，请检查路径后重试。' }
  finally { busy.value = false }
}

function change(mode: Setup['mode']) {
  if (mode === setup.value.mode) return
  draft.value = mode === 'save' ? currentDraft : blank(mode)
  error.value = ''
}

function cancel() {
  if (locked.value) return
  if (unsaved.value) {
    unsaved.value = false
    return
  }
  if (switching.value) {
    change('save')
    tab.value = 'library'
  } else if (dirty.value) unsaved.value = true
  else emit('cancel')
}

const version = ref('…')
const about = ref<HTMLButtonElement>()
onBeforeUnmount(() => dialog.value?.close())
onMounted(async () => {
  dialog.value?.showModal()
  if (current.value && !props.running) loadPaths()
  try { version.value = await appVersion() }
  catch { version.value = '未知' }
})

function loadPaths() {
  run(async () => {
    const paths = await currentPaths()
    if (!paths.database?.trim()) throw new Error('无法读取当前工作库设置。')
    setup.value.paths = paths
    savedPaths.value = { ...paths }
  })
}

function showNetwork() {
  if (!current.value || draft.value.savedNetwork) return
  run(async () => {
    const values = await currentNetwork()
    draft.value.savedNetwork = values
    draft.value.network = { ...values }
  })
}

function syncTranslations(pick: boolean) {
  if (!current.value) return
  run(async () => {
    const file = pick ? await selectPath('file') : savedPaths.value?.translations
    if (!file) return
    const action = pick ? '导入' : '同步'
    syncing.value = action
    syncResult.value = undefined
    try {
      const result = pick ? await importTranslations(file) : await syncTags()
      syncResult.value = { ...result, file, action }
      if (result.imported || result.updated) emit('synced')
    } finally {
      syncing.value = undefined
    }
  })
}

function choose(field: Exclude<keyof Paths, 'disable_webp'> | 'legacy_database' | 'legacy_config', kind: string) {
  run(async () => {
    const path = await selectPath(kind)
    if (!path) return
    if (field === 'legacy_config') {
      const target = setup.value.paths.database
      draft.value.setup = await preview(path)
      setup.value.paths.database = target
    } else if (field === 'legacy_database') setup.value.legacy_database = path
    else setup.value.paths[field] = path
  })
}

function submit() {
  if (locked.value || props.running || unsaved.value || (tab.value !== 'library' && tab.value !== 'network')) return
  if (!canSubmit.value) {
    selectTab('library')
    return
  }
  if (network.value.delay !== '' && network.value.delay < 0) {
    selectTab('network')
    error.value = '请求延迟不能为负数。'
    return
  }
  run(async () => {
    const request: Setup = { ...setup.value }
    if (request.mode === 'save') {
      // An approved phone batch can switch this hidden setting while the
      // user edits network or packing preferences. Keep their visible draft.
      const active = await currentPaths()
      if (active.database !== request.paths.database) throw new Error('当前工作库已变化，请重新打开设置。')
      request.expected_ehviewer_database = active.ehviewer_database ?? ''
      request.paths = { ...request.paths, ehviewer_database: request.expected_ehviewer_database }
    }
    const { savedNetwork } = draft.value
    // Sending even an unchanged Cookie would detach a legacy Cookie file.
    for (const [key] of networkFields) {
      const value = network.value[key].trim()
      if (value !== (savedNetwork?.[key] ?? '').trim()) request[key] = value
    }
    const { delay } = network.value
    if (delay !== '' && delay !== savedNetwork?.delay) request.delay = delay
    let page
    try { page = await configure(request) }
    catch (cause) {
      if (request.proxy && cause instanceof Error && cause.message.includes('代理配置无效')) {
        tab.value = 'network'
      }
      throw cause
    }
    if (setup.value.mode === 'save') emit('saved', !!page.library_changed)
    else emit('opened', page)
  })
}
</script>

<template>
  <dialog ref="dialog" role="dialog" aria-labelledby="settings-heading" @cancel.prevent="cancel"
          class="m-0 h-dvh max-h-none w-screen max-w-none overflow-hidden bg-slate-50 p-0 text-slate-800">
    <div class="flex h-full text-sm">
      <aside class="flex w-52 shrink-0 flex-col border-r border-slate-200 bg-white">
        <h1 id="settings-heading" autofocus tabindex="-1"
            class="flex h-19 shrink-0 items-center gap-2.5 px-6 text-lg font-semibold outline-none!">
          <UiIcon name="settings" class="size-5 text-teal-700" />设置
        </h1>
        <div role="tablist" aria-label="设置分类" aria-orientation="vertical"
             class="min-h-0 grow space-y-1 overflow-auto px-3 pb-3" @keydown="move">
          <button v-for="item in tabs" :id="'tab-' + item.key" :key="item.key" type="button" role="tab"
                  :aria-selected="tab === item.key" :tabindex="tab === item.key ? 0 : -1"
                  aria-controls="settings-panel" :disabled="disabled(item.key) || panelBusy"
                  :aria-disabled="locked || disabled(item.key)"
                  class="nav-item" @click="selectTab(item.key)">
            <UiIcon :name="item.icon" />{{ item.title }}
            <span v-if="current && (item.key === 'library' && libraryDirty || item.key === 'network' && networkDirty)"
                  title="有未保存的更改" aria-hidden="true" class="ml-auto size-1.5 rounded-full bg-amber-600"></span>
          </button>
        </div>
        <div class="mx-4 mb-4 shrink-0 border-t border-slate-100 pt-3">
          <div class="mb-2 px-2">
            <div class="mb-1.5 flex items-center justify-between text-xs text-slate-500">
              <label for="startup-mode" class="font-medium text-slate-700">启动时显示</label>
              <span>自动保存</span>
            </div>
            <select id="startup-mode" v-model="startup" :disabled="locked || unsaved" @change="changeStartup"
                    class="h-9 w-full cursor-pointer rounded-lg border border-slate-200 bg-white px-2 text-sm hover:border-slate-300 disabled:opacity-50">
              <option value="last">上次使用的界面</option>
              <option value="shelf">书架</option>
              <option value="organize">整理</option>
            </select>
            <p v-if="startupFailed" role="alert" class="mt-1 text-xs text-rose-700">无法保存启动偏好，请重试。</p>
          </div>
          <button type="button" class="gap-2! px-2! text-slate-600 hover:text-teal-700" :disabled="locked"
                  title="日志仅保存在本机，不记录搜索词、路径、标题或凭据。" @click="run(revealLogs)">
            <UiIcon name="folder" />打开日志目录
          </button>
          <button type="button" class="w-full justify-between! px-2! text-slate-600 hover:bg-slate-100 hover:text-teal-700"
                  aria-haspopup="dialog" @click="about = $event.currentTarget as HTMLButtonElement">
            关于 UCM <UiIcon name="next" class="size-4" />
          </button>
          <p class="mt-1 select-text px-2 text-xs text-slate-500 wrap-anywhere">版本 {{ version }}</p>
        </div>
      </aside>
      <section id="settings-panel" class="flex min-w-0 grow flex-col" role="tabpanel" :aria-labelledby="'tab-' + tab">
        <header class="flex h-19 shrink-0 items-center gap-4 px-7 max-[950px]:px-5">
          <h2 class="text-xl font-semibold">{{ active.title }}</h2>
          <span v-if="immediate || tab === 'tags'" class="text-xs text-slate-500">{{ tab === 'tags' ? '导入后立即生效' : '更改立即生效' }}</span>
          <button type="button" :disabled="locked" aria-label="关闭设置" title="关闭设置 (Esc)"
                  class="ml-auto size-9 p-0! text-slate-500 hover:bg-slate-200" @click="cancel"><UiIcon name="close" class="size-5" /></button>
        </header>
        <div ref="scroll" :inert="unsaved" class="min-h-0 grow overflow-auto px-7 pb-6 max-[950px]:px-5">
          <div class="mx-auto max-w-5xl space-y-4">
            <p v-if="running" class="hint">任务进行中，工作库设置暂不可用。仍可管理远程阅读和 Viewer。</p>
            <RemoteSettings v-if="tab === 'remote' || tab === 'viewer'" :panel="tab" :running="running"
                            :library="savedLibrary" @busy="panelBusy = $event" />
            <KeepAlive>
              <BackupSettings v-if="tab === 'backup'" :writable="writable" :draft-count="draftCount" :dirty="dirty"
                              @busy="panelBusy = $event" @opened="emit('opened', $event)" />
            </KeepAlive>
            <form v-if="!immediate && tab !== 'backup'" id="settings-form" @submit.prevent="submit">
              <fieldset class="min-w-0 space-y-4" :disabled="busy || running">
                <div v-if="current && !savedPaths" class="card">
                  <button type="button" class="secondary" @click="loadPaths">{{ busy ? '正在读取…' : '重新读取设置' }}</button>
                </div>

                <template v-else-if="tab === 'library'">
                  <section v-if="!current" class="card">
                    <div class="flex gap-1 rounded-xl bg-slate-100 p-1">
                      <button v-for="(title, mode) in actions" :key="mode" type="button" class="grow"
                              :aria-pressed="setup.mode === mode"
                              :class="setup.mode === mode ? 'bg-white text-teal-800 shadow-sm' : 'text-slate-600'"
                              @click="change(mode)">{{ title }}</button>
                    </div>
                    <template v-if="setup.mode === 'import'">
                      <p class="text-amber-900">请先关闭旧版。保留 .backup 备份，只升级核验后的副本。试用时请选择书库副本。</p>
                      <div class="field">
                        <span>旧版配置</span>
                        <span class="min-w-0 grow truncate text-slate-500" :title="setup.legacy_config">
                          {{ setup.legacy_config || '可选，也可以直接选择旧版整理库' }}
                        </span>
                        <button type="button" class="secondary" @click="choose('legacy_config', 'file')">选择 YAML</button>
                      </div>
                      <div class="field">
                        <span>旧版整理库</span>
                        <input v-model="setup.legacy_database" required placeholder="旧版 organizer.db" aria-label="旧版整理库">
                        <button type="button" class="secondary" @click="choose('legacy_database', 'file')">选择</button>
                      </div>
                    </template>
                    <div class="field">
                      <span>{{ setup.mode === 'open' ? '工作库' : '新工作库' }}</span>
                      <input v-model="setup.paths.database" required aria-label="工作库" :title="setup.paths.database"
                             :placeholder="setup.mode === 'open' ? '选择已有的 .db 文件' : '选择目录后可修改文件名'">
                      <button type="button" class="secondary" @click="choose('database', setup.mode === 'open' ? 'file' : 'new')">
                        {{ setup.mode === 'open' ? '选择' : '选择目录' }}
                      </button>
                    </div>
                    <p class="hint">工作库存放整理记录，请放在漫画来源之外。打开时会读取该库的目录和打包设置，Cookie 和代理由本机管理。</p>
                    <p v-if="dirty" class="text-amber-800">切换后将放弃当前未保存的设置，可先返回设置保存。</p>
                  </section>
                  <component :is="setup.mode === 'open' ? 'details' : 'section'" :key="setup.mode" class="card">
                    <summary v-if="setup.mode === 'open'">覆盖书库、EhViewer 和标签翻译路径</summary>
                    <h3 v-else>目标书库</h3>
                    <p v-if="setup.mode === 'open'" class="text-amber-900">
                      全部留空会沿用该库保存的路径。填写任一项后，其余留空的路径将被清除。
                    </p>
                    <p v-else class="hint">打包后的 CBZ 保存在这里。只整理漫画时可留空。</p>
                    <div v-for="[key, title, kind, hint] of pathRows" :key="key" class="field">
                      <span v-if="pathRows.length > 1">{{ title }}</span>
                      <input v-model="setup.paths[key]" :title="setup.paths[key]" :aria-label="title" :placeholder="hint">
                      <button type="button" class="secondary" :aria-label="'选择' + title" @click="choose(key, kind)">选择</button>
                      <button v-if="kind === 'directory'" type="button" class="secondary" :disabled="!setup.paths[key]"
                              :aria-label="'打开' + title + '目录'" @click="run(() => reveal(setup.paths[key]))">打开</button>
                    </div>
                  </component>
                  <template v-if="current">
                    <section class="card">
                      <h3>打包图片</h3>
                      <label class="flex cursor-pointer items-center gap-2">
                        <input v-model="convertWebP" type="checkbox" aria-label="转换图片为 WebP" aria-describedby="webp-hint">
                        转换图片为 WebP
                      </label>
                      <p id="webp-hint" class="hint">从原件打包时转换并编号，可能有损或增大体积。转换已有 CBZ 时，在「更多工具」中按需选择备份目录。</p>
                    </section>
                    <details class="card">
                      <summary>高级选项</summary>
                      <div class="flex items-center justify-between gap-3">
                        <p class="hint">UCM 自动管理工作库。仅在手动打开、新建或导入旧版整理库时切换。</p>
                        <button type="button" class="secondary shrink-0" @click="change('open')">切换工作库</button>
                      </div>
                      <p class="hint">在「漫画来源」添加原件。迁移整理记录请用「备份与恢复」。</p>
                    </details>
                  </template>
                </template>

                <template v-else-if="tab === 'tags'">
                  <section class="card">
                    <div class="flex flex-wrap items-center justify-between gap-3">
                      <h3>标签译名</h3>
                      <button class="primary" type="button" @click="syncTranslations(true)">{{ syncing === '导入' ? '正在导入…' : '导入标签翻译' }}</button>
                    </div>
                    <p class="hint">选择 JSON 文件更新译名。译名随工作库备份，恢复后无需重新导入。影响入库资料的修改需要重新打包。</p>
                    <div v-if="savedPaths?.translations" class="space-y-2 border-t border-slate-100 pt-4">
                      <div class="flex items-center gap-3">
                        <span class="min-w-0 grow truncate text-slate-600" :title="savedPaths.translations">已配置文件 · {{ savedPaths.translations.split(/[\\/]/).pop() }}</span>
                        <button type="button" class="secondary shrink-0" @click="syncTranslations(false)">{{ syncing === '同步' ? '正在同步…' : '同步标签翻译' }}</button>
                      </div>
                      <p class="hint">导入其他文件会保留上方的同步路径。再次同步会用上方文件覆盖同名标签的译名。</p>
                    </div>
                  </section>
                  <section v-if="syncResult" :role="syncResult.errors.length ? 'alert' : 'status'" class="card">
                    <h3 class="truncate" :title="syncResult.file">{{ syncResult.action }}结果 · {{ syncResult.file.split(/[\\/]/).pop() }}</h3>
                    <p v-if="!syncResult.errors.length" class="text-teal-800">
                      共 {{ syncResult.total }} 条，新增 {{ syncResult.imported }} 条，更新 {{ syncResult.updated }} 条。
                    </p>
                    <template v-else>
                      <p class="text-rose-800">出现 {{ syncResult.errors.length }} 个错误。共 {{ syncResult.total }} 条，尝试新增 {{ syncResult.imported }} 条，尝试更新 {{ syncResult.updated }} 条。</p>
                      <ul class="text-rose-800 wrap-anywhere">
                        <li v-for="(message, i) in syncResult.errors" :key="i">{{ message }}</li>
                      </ul>
                    </template>
                  </section>
                </template>

                <template v-else-if="tab === 'network'">
                  <p v-if="!current" class="hint">这些选项会在{{ submitLabel }}时保存。留空可沿用对应工作库或旧版配置中的值。</p>
                  <button v-if="current && !draft.savedNetwork" type="button" class="secondary"
                          @click="showNetwork">{{ busy ? '正在读取…' : '重新读取网络设置' }}</button>
                  <template v-else>
                    <section v-for="[key, label] of networkFields" :key="key" class="card">
                      <h3>{{ key === 'proxy' ? '代理服务器' : 'ExHentai 标签补全' }}</h3>
                      <p v-if="key === 'proxy'" id="proxy-help" class="hint">
                        用于联网补全标签。Viewer 更新可单独启用代理，局域网阅读不经过代理。
                      </p>
                      <p v-else class="hint">仅联网补全 EhViewer 漫画的标签时需要 Cookie。请求间隔设为 0 可取消等待。</p>
                      <div class="field">
                        <span>{{ label }}</span>
                        <div class="relative flex min-w-0 grow">
                          <input v-model="network[key]" :aria-label="label" :aria-describedby="key === 'proxy' ? 'proxy-help' : undefined"
                                 :type="key === 'cookie' ? 'password' : 'text'" autocomplete="off" autocapitalize="off"
                                 autocorrect="off" spellcheck="false" class="w-full pr-10!"
                                 :placeholder="key === 'proxy' ? '例如 socks5://127.0.0.1:1080' : '可选'">
                          <button v-if="network[key]" type="button" class="clear-input" :aria-label="'清除 ' + label"
                                  :title="'清除' + label + '，保存后生效'" @click="network[key] = ''">×</button>
                        </div>
                      </div>
                      <p v-if="key === 'proxy'" class="hint">支持 HTTP、HTTPS、SOCKS5 和 SOCKS5H。请填写带协议和端口的地址。</p>
                      <div v-else class="field">
                        <span>请求间隔</span>
                        <input v-model.number="network.delay" type="number" min="0" step="any" aria-label="请求延迟（秒）" placeholder="沿用原值">
                        <span>秒</span>
                      </div>
                    </section>
                  </template>
                </template>
              </fieldset>
            </form>
          </div>
        </div>
        <p v-if="error" role="alert" class="max-h-24 shrink-0 overflow-auto px-7 pb-3 text-sm text-rose-700 wrap-anywhere">{{ error }}</p>
        <footer v-if="unsaved || (!immediate && tab !== 'backup' && tab !== 'tags') || dirty"
                class="flex shrink-0 flex-wrap items-center justify-end gap-3 border-t border-slate-200 bg-white px-7 py-3">
          <template v-if="unsaved">
            <span class="mr-auto text-amber-800">有未保存的设置，确定放弃吗？</span>
            <button type="button" class="secondary" :disabled="locked" @click="selectTab(editTab)">继续编辑</button>
            <button type="button" class="secondary text-rose-700!" :disabled="locked" @click="emit('cancel')">放弃更改</button>
          </template>
          <template v-else-if="immediate || tab === 'backup' || tab === 'tags'">
            <span class="mr-auto text-slate-600">{{ pendingLabel }}</span>
            <button type="button" class="secondary" :disabled="locked" @click="selectTab(editTab)">返回编辑</button>
          </template>
          <template v-else>
            <label v-if="confirmDiscard" class="flex basis-full items-center gap-2 text-sm text-amber-950">
              <input v-model="discardDrafts" type="checkbox" :disabled="locked" required>
              有 {{ draftCount }} 本漫画的编辑尚未保存，切换工作库后会丢失。我确认放弃这些编辑。
            </label>
            <span v-if="dirty && current" class="mr-auto text-slate-500">有未保存的更改</span>
            <span v-else-if="!current && tab !== 'library' && !canSubmit" class="mr-auto text-slate-500">请先在「工作库」中选择文件</span>
            <button type="button" class="secondary" :disabled="locked" @click="cancel">{{ switching ? '返回设置' : '取消' }}</button>
            <button form="settings-form" type="submit" class="primary" :disabled="locked || !canSubmit">
              {{ busy ? '处理中…' : submitLabel }}
            </button>
          </template>
        </footer>
      </section>
    </div>
    <AboutDialog v-if="about" :opener="about" :version="version" @close="about = undefined"/>
  </dialog>
</template>

<style scoped>
@reference "./style.css";
.nav-item { @apply w-full justify-start gap-2.5 px-3 py-2.5 text-slate-600 enabled:hover:bg-slate-100; }
.nav-item[aria-selected=true] { @apply bg-teal-50 text-teal-800 font-semibold; }
.nav-item[aria-selected=true]:hover { @apply bg-teal-50; }
.nav-item:nth-child(4), .nav-item:last-child { @apply mt-5; }
.card { @apply space-y-4 rounded-xl border border-slate-200 bg-white p-5; }
.hint { @apply text-sm leading-6 text-slate-500; }
h3, summary { @apply text-[15px] font-semibold text-slate-800; }
summary { @apply cursor-pointer; }
.field { @apply flex items-center gap-2 text-sm; }
.field > span:first-child { @apply w-22 shrink-0 text-slate-700; }
.field > button { @apply shrink-0; }
.clear-input { @apply absolute right-1 top-1/2 size-7 -translate-y-1/2 rounded-full p-0 text-lg leading-none text-slate-500 hover:bg-slate-100 hover:text-slate-800; }
input[type=checkbox] { @apply size-4 shrink-0 accent-teal-700; }
input:not([type=checkbox]) { @apply min-w-0 grow rounded-lg border border-slate-300 px-3 py-1.5 outline-teal-700; }
@media (max-height: 640px) {
  h1, header { @apply h-15; }
  .nav-item { @apply py-2; }
  .nav-item:nth-child(4), .nav-item:last-child { @apply mt-3; }
  .card { @apply space-y-2 p-3.5; }
  .hint { @apply text-[13px] leading-5; }
  fieldset { @apply space-y-3; }
}
</style>
