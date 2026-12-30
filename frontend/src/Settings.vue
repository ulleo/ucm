<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { appVersion, configure, currentNetwork, currentPaths, preview, reveal, revealLogs, selectPath, syncTags, type NetworkSettings, type Paths, type Setup, type TagSyncResult } from './settings'
import UiIcon from './UiIcon.vue'
import RemoteSettings from './RemoteSettings.vue'
import type { Page } from './library'

const props = defineProps<{ writable: boolean; running?: boolean; draftCount?: number }>()
const emit = defineEmits<{ opened: [page: Page]; saved: [libraryChanged: boolean]; synced: []; cancel: [] }>()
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

const currentDraft = blank('save')
const draft = ref(props.writable ? currentDraft : blank('create'))
const setup = computed(() => draft.value.setup)
const convertWebP = computed({
  get: () => !setup.value.paths.disable_webp,
  set: enabled => { setup.value.paths.disable_webp = !enabled },
})
const network = computed(() => draft.value.network)
const networkFields = [['cookie', 'Cookie'], ['proxy', '代理地址']] as const
const busy = ref(false)
// Do not read library settings while the writer is busy, or leave this page when it finishes.
const remoteOnly = !!props.running
const remote = ref(remoteOnly)
const error = ref('')
const savedTranslations = ref('')
const savedLibrary = ref<{ database: string; target: string }>()
const syncResult = ref<TagSyncResult>()
const syncing = ref(false)
const current = computed(() => props.writable && setup.value.mode === 'save')
const pathGroups = computed(() => {
  if (setup.value.mode === 'open') {
    return [{ heading: '高级设置 · 覆盖书库、EhViewer 和标签翻译路径', rows: [library, ...ehviewer, translation] }]
  }
  return [
    { heading: '', rows: [library] },
    setup.value.mode === 'import'
      ? { heading: '高级设置 · 核对 EhViewer 和标签翻译路径', rows: [...ehviewer, translation] }
      : { heading: '标签翻译', rows: [translation] },
  ]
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
const canSync = computed(() => current.value && !!savedTranslations.value?.trim()
  && setup.value.paths.translations === savedTranslations.value)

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
  if (remoteOnly) return emit('cancel')
  if (remote.value) {
    remote.value = false
    return
  }
  if (busy.value) return
  if (props.writable && !current.value) change('save')
  else emit('cancel')
}

const dialog = ref<HTMLDialogElement>()
const remoteButton = ref<HTMLButtonElement>()
watch(remote, open => {
  if (open) dialog.value?.querySelector('h2')?.focus()
  else remoteButton.value?.focus()
}, { flush: 'post' })
const version = ref('…')
onBeforeUnmount(() => dialog.value?.close())
onMounted(async () => {
  dialog.value?.showModal()
  if (remoteOnly) return
  if (current.value) loadPaths()
  try { version.value = await appVersion() }
  catch { version.value = '未知' }
})

function loadPaths() {
  run(async () => {
    const paths = await currentPaths()
    if (!paths.database?.trim()) throw new Error('无法读取当前工作库设置。')
    setup.value.paths = paths
    savedTranslations.value = paths.translations
    savedLibrary.value = { database: paths.database, target: paths.kavita_library }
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

function syncTranslations() {
  if (!canSync.value) return
  run(async () => {
    syncing.value = true
    syncResult.value = undefined
    try {
      const result = await syncTags()
      syncResult.value = result
      if (result.imported || result.updated) emit('synced')
    } finally {
      syncing.value = false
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
  if (!canSubmit.value) return
  run(async () => {
    const request: Setup = { ...setup.value }
    const { savedNetwork } = draft.value
    // Sending even an unchanged Cookie would detach a legacy Cookie file.
    for (const [key] of networkFields) {
      const value = network.value[key].trim()
      if (value !== (savedNetwork?.[key] ?? '').trim()) request[key] = value
    }
    const { delay } = network.value
    if (delay !== '' && delay !== savedNetwork?.delay) request.delay = delay
    const page = await configure(request)
    if (setup.value.mode === 'save') emit('saved', !!page.library_changed)
    else emit('opened', page)
  })
}
</script>

<template>
  <dialog ref="dialog" role="dialog" aria-labelledby="settings-heading" @cancel.prevent="cancel"
          class="m-auto w-full max-w-2xl rounded-2xl bg-white text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <RemoteSettings v-if="remote" :remote-only="remoteOnly" :running="running" :library="savedLibrary" @back="cancel" />
    <form v-else class="flex max-h-[calc(100dvh-3rem)] flex-col overflow-hidden" @submit.prevent="submit">
      <div class="flex shrink-0 items-center justify-between border-b border-slate-200 px-6 py-3">
        <h2 id="settings-heading" class="flex items-center gap-2 text-lg font-semibold">
          <UiIcon name="settings" class="size-5 text-teal-700" />
          {{ current ? '工作库设置' : writable ? '切换工作库' : '选择工作库' }}
        </h2>
        <button ref="remoteButton" type="button" class="text-teal-700 hover:bg-teal-50" :disabled="busy" @click="remote = true">
          <UiIcon name="read" />远程阅读<UiIcon name="next" />
        </button>
      </div>
      <div :key="current ? 'settings' : 'choose'" class="min-h-0 overflow-auto">
        <fieldset :disabled="busy" class="min-w-0 space-y-4 px-6 py-5 [@media(max-height:600px)]:space-y-2 [@media(max-height:600px)]:py-3">
          <div v-if="!current" class="flex flex-wrap gap-1 rounded-xl bg-slate-100 p-1">
            <button v-for="(title, mode) in actions" :key="mode" type="button" class="grow"
                    :aria-pressed="setup.mode === mode"
                    :class="setup.mode === mode ? 'bg-white text-teal-800 shadow-sm' : 'text-slate-600'"
                    @click="change(mode)">{{ title }}</button>
          </div>
          <template v-if="setup.mode === 'import'">
            <p class="rounded-lg bg-amber-50 p-3 text-sm leading-6 text-amber-950">
              请先关闭旧版。导入会保留 .backup 备份，校验后只升级副本。
              旧配置仍指向原书库，试用时请另选书库副本。
            </p>
            <div class="field">
              <span>旧版配置</span>
              <span class="min-w-0 grow truncate text-slate-500" :title="setup.legacy_config">
                {{ setup.legacy_config || '可选，可直接选择旧版整理库' }}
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
            <span>工作库<small>整理记录</small></span>
            <button v-if="current && !setup.paths.database" type="button" class="secondary mr-auto"
                    @click="loadPaths">{{ busy ? '正在读取…' : '重新读取设置' }}</button>
            <input v-else v-model="setup.paths.database" required aria-label="工作库" :readonly="current" :title="setup.paths.database"
                   :placeholder="setup.mode === 'open' ? '选择已有的工作库 .db 文件' : '选择目录后可修改文件名，默认 workspace.db'">
            <button v-if="current" type="button" class="secondary shrink-0" @click="change('open')">切换工作库</button>
            <button v-else type="button" class="secondary"
                    @click="choose('database', setup.mode === 'open' ? 'file' : 'new')">{{ setup.mode === 'open' ? '选择' : '选择目录' }}</button>
          </div>
          <div v-if="!current || setup.paths.database" class="space-y-3">
            <component v-for="{ heading, rows } in pathGroups" :key="heading" :is="heading ? 'details' : 'div'" class="space-y-3">
              <summary v-if="heading">{{ heading }}</summary>
              <p v-if="setup.mode === 'open'" class="text-xs leading-5 text-amber-900">
                重新打开上次的工作库时，全部留空可沿用原路径。填写任一项后，其余留空的路径将被清除。
              </p>
              <div v-for="[key, title, kind, hint] of rows" :key="key" class="field max-sm:flex-wrap max-sm:justify-end">
                <span>{{ title }}<small v-if="key === 'kavita_library'">目标目录 · 可选</small></span>
                <input v-model="setup.paths[key]" class="max-sm:basis-[calc(100%_-_6rem)]" :title="setup.paths[key]" :aria-label="title" :placeholder="hint">
                <button type="button" class="secondary shrink-0" :aria-label="'选择' + title" @click="choose(key, kind)">选择</button>
                <button v-if="kind === 'directory'" type="button" class="secondary shrink-0" :disabled="!setup.paths[key]"
                        :aria-label="'打开' + title + '目录'" :title="'打开' + title + '目录'" @click="run(() => reveal(setup.paths[key]))">打开</button>
                <button v-if="key === 'translations' && current" type="button" class="secondary shrink-0"
                        :disabled="!canSync || busy" @click="syncTranslations">{{ syncing ? '正在同步…' : '同步标签翻译' }}</button>
              </div>
              <label v-if="current && !heading" class="flex cursor-pointer items-start gap-2 text-sm">
                <input v-model="convertWebP" type="checkbox" aria-label="转换图片为 WebP" aria-describedby="webp-hint"
                       class="mt-0.5 size-4 accent-teal-700">
                <span>转换图片为 WebP
                  <span id="webp-hint" class="mt-1 block text-xs leading-5 text-slate-600">
                    从原件打包时转换图片并统一编号，可能有损或增大体积。关闭后沿用原打包规则。<br>
                    所有工作库共用此设置。保存不会重打已有 CBZ，处理旧包请用「更多工具」。
                  </span>
                </span>
              </label>
              <div v-if="current && heading" class="text-xs leading-5 text-slate-600">
                <p v-if="!canSync">请先选择翻译文件并保存设置，再回到这里同步。</p>
                <p v-else>同步会立即更新工作库。译名变化影响入库内容时，相关漫画需要重新打包。</p>
                <div v-if="canSync && syncResult" :role="syncResult.errors.length ? 'alert' : 'status'" class="mt-1">
                  <p v-if="!syncResult.errors.length" class="text-teal-800">
                    翻译同步完成，共 {{ syncResult.total }} 条，新增 {{ syncResult.imported }} 条，更新 {{ syncResult.updated }} 条。
                  </p>
                  <template v-else>
                    <p class="text-rose-800">同步出现 {{ syncResult.errors.length }} 个错误。共 {{ syncResult.total }} 条，尝试新增 {{ syncResult.imported }} 条，尝试更新 {{ syncResult.updated }} 条。</p>
                    <ul class="max-h-24 overflow-auto text-rose-800 wrap-anywhere">
                      <li v-for="(message, i) in syncResult.errors" :key="i">{{ message }}</li>
                    </ul>
                  </template>
                </div>
              </div>
            </component>
            <details :key="setup.mode" :inert="busy" class="space-y-3" @toggle="($event.target as HTMLDetailsElement).open && showNetwork()">
              <summary>ExHentai 网络设置</summary>
              <button v-if="current && !draft.savedNetwork" type="button" class="secondary"
                      @click="showNetwork">{{ busy ? '正在读取…' : '重新读取网络设置' }}</button>
              <template v-else>
                <div v-for="[key, label] in networkFields" :key="key" class="field">
                  <span>{{ label }}</span>
                  <div class="relative min-w-0 grow">
                    <input v-model="network[key]" :aria-label="label" :aria-describedby="key === 'proxy' ? 'proxy-help' : undefined"
                           type="text" autocomplete="off" autocapitalize="off"
                           autocorrect="off" spellcheck="false" class="w-full pr-10!" placeholder="可选">
                    <button v-if="network[key]" type="button" class="clear-input" :aria-label="'清除 ' + label"
                            :title="'清除' + label + '，保存后生效'" @click="network[key] = ''">×</button>
                  </div>
                </div>
                <p id="proxy-help" class="text-xs leading-5 text-slate-600">
                  代理地址支持 HTTP、HTTPS、SOCKS5 和 SOCKS5H。使用 SOCKS5 时可填写 socks5://127.0.0.1:1080，端口以代理设置为准。
                </p>
                <div class="field">
                  <span>延迟（秒）</span>
                  <input v-model.number="network.delay" type="number" min="0" step="any" aria-label="请求延迟（秒）" placeholder="沿用原值">
                </div>
              </template>
            </details>
            <div class="space-y-1 text-xs leading-5 text-slate-600">
              <p v-if="current">在「漫画来源」添加待整理的原件。打包时才会向目标目录写入 CBZ。</p>
              <p v-else-if="setup.mode === 'create'">只需选择工作库，建好后在「漫画来源」添加原件。工作库和书库请放在原件目录之外。</p>
              <p v-if="!current">应用只保存一套路径和网络设置，切换到其他工作库会替换这套设置。</p>
            </div>
          </div>
        </fieldset>
      </div>
      <p v-if="error" role="alert" class="max-h-24 shrink-0 overflow-auto break-words px-6 pb-3 text-sm text-rose-700">{{ error }}</p>
      <footer class="flex shrink-0 flex-wrap justify-end gap-3 border-t border-slate-200 bg-slate-50 px-6 py-3">
        <label v-if="confirmDiscard" class="flex basis-full items-center gap-2 text-sm text-amber-950">
          <input v-model="discardDrafts" type="checkbox" class="accent-teal-700" :disabled="busy" required>
          有 {{ draftCount }} 本漫画的编辑尚未保存，切换工作库后会丢失。我确认放弃这些编辑。
        </label>
        <span class="self-center text-xs text-slate-600">版本 {{ version }}</span>
        <button type="button" class="mr-auto text-slate-600 hover:text-teal-700" :disabled="busy"
                title="日志仅保存在本机，记录版本、操作名称、结果和耗时，不记录搜索词、路径、标题或凭据。" @click="run(revealLogs)">打开日志目录</button>
        <button type="button" class="secondary" :disabled="busy" @click="cancel">{{ writable && !current ? '返回设置' : '取消' }}</button>
        <button type="submit" class="primary" :disabled="busy || !canSubmit">{{ busy && !syncing ? '处理中…' : submitLabel }}</button>
      </footer>
    </form>
  </dialog>
</template>

<style scoped>
@reference "./style.css";
.field { @apply flex items-center gap-2 text-sm; }
.field > span:first-child { @apply w-22 shrink-0 text-slate-700; }
.field small { @apply block text-xs text-slate-500; }
details { @apply rounded-lg border border-slate-200 px-3 py-2 text-sm; }
summary { @apply cursor-pointer font-medium; }
details:not([open]) > summary { margin-bottom: 0; }
.clear-input {
  @apply absolute right-1 top-1/2 size-7 -translate-y-1/2 rounded-full p-0 text-lg leading-none text-slate-500 hover:bg-slate-100 hover:text-slate-800;
}
input:not([type=checkbox]) { @apply min-w-0 grow rounded-lg border border-slate-300 px-3 py-1.5 outline-teal-700 read-only:bg-slate-100; }
</style>
