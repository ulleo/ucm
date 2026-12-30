<script setup lang="ts">
import { computed, onDeactivated, ref, watch } from 'vue'
import {
  exportBackup, exportBackupWithCookie, importBackup, overwriteBackup, previewBackup,
  restoreBackupWithCookie, reveal, selectPath, type BackupPreview,
} from './settings'
import type { Page } from './library'

const props = defineProps<{ writable: boolean; draftCount?: number; dirty: boolean }>()
const emit = defineEmits<{ busy: [value: boolean]; opened: [page: Page] }>()
const database = { key: 'database', title: '新工作库', kind: 'new', hint: '使用未占用的 .db 文件名' } as const
const target = { key: 'kavita_library', title: '目标书库', kind: 'directory', hint: '存放 CBZ 的目录（可选）' } as const
const ehviewer = [
  { key: 'ehviewer_download', title: 'EhViewer 下载目录', kind: 'directory', hint: '下载目录（可选）' },
  { key: 'ehviewer_database', title: 'EhViewer 导出库', kind: 'file', hint: '导出文件（可选）' },
] as const
const backup = ref<BackupPreview & { file: string; hasEhViewer: boolean }>()
const current = computed(() => props.writable ? backup.value?.current : undefined)
const mode = ref<'copy' | 'overwrite'>('copy')
const overwrite = computed(() => mode.value === 'overwrite')
const groups = computed(() => [
  { tag: 'div', fields: backup.value?.hasEhViewer ? [target, ...ehviewer] : [target] },
  { tag: 'details', fields: [...(overwrite.value ? [] : [database]), ...(backup.value?.hasEhViewer ? [] : ehviewer)] },
].filter(group => group.fields.length))
const exported = ref('')
const activity = ref('')
const error = ref('')
const discard = ref(false)
const confirmOverwrite = ref(false)
const withCookie = ref(false)
const password = ref('')
const repeated = ref('')
const unsaved = computed(() => [
  props.draftCount && props.draftCount + ' 本漫画的编辑',
  props.dirty && '设置',
].filter(Boolean).join('和'))
function clearConfirmations() {
  discard.value = false
  confirmOverwrite.value = false
}
function clearPasswords() {
  password.value = ''
  repeated.value = ''
}
onDeactivated(() => {
  clearConfirmations()
  clearPasswords()
})
watch([backup, () => props.writable], () => { withCookie.value = false }, { flush: 'sync' })
watch(withCookie, clearPasswords, { flush: 'sync' })
watch(current, () => { mode.value = 'copy' }, { flush: 'sync' })
watch([unsaved, backup, mode, withCookie, password], clearConfirmations, { deep: true, flush: 'sync' })

const canExport = computed(() => props.writable && (!withCookie.value || !!password.value.trim() && password.value === repeated.value))
const canRestore = computed(() => !!backup.value?.fingerprint && (!unsaved.value || discard.value)
  && (!withCookie.value || !!backup.value.has_cookie && !!password.value.trim())
  && (overwrite.value ? !!current.value?.fingerprint && confirmOverwrite.value : !!backup.value.paths.database.trim()))

async function run(message: string, action: () => Promise<void>) {
  if (activity.value) return
  activity.value = message
  emit('busy', true)
  error.value = ''
  exported.value = ''
  try { await action() }
  catch (cause) {
    const message = cause instanceof Error ? cause.message : ''
    const hasPassword = [password.value, repeated.value].some(value => value.trim() && message.includes(value.trim()))
    error.value = hasPassword ? '操作失败，请检查密码、文件和路径后重试。' : message || '操作失败，请检查文件和路径后重试。'
  }
  finally {
    activity.value = ''
    emit('busy', false)
  }
}

async function saveBackup() {
  if (!canExport.value || activity.value) return
  await run('正在导出并校验备份…', async () => {
    const directory = await selectPath('directory')
    if (!directory) return
    exported.value = withCookie.value ? await exportBackupWithCookie(directory, password.value) : await exportBackup(directory)
  })
  clearPasswords()
}

function openBackupDirectory(directory: string) {
  run('正在打开备份目录…', () => reveal(directory))
}

function chooseBackup() {
  run('正在读取并校验备份…', async () => {
    clearPasswords()
    const file = await selectPath('file')
    if (!file) return
    backup.value = undefined
    const preview = await previewBackup(file)
    const hasEhViewer = !!(preview.paths.ehviewer_download || preview.paths.ehviewer_database)
    backup.value = { ...preview, file, hasEhViewer }
  })
}

function choosePath({ key, kind }: typeof database | typeof target | typeof ehviewer[number]) {
  run('正在选择路径…', async () => {
    const path = await selectPath(kind)
    if (!path || !backup.value) return
    // The native directory picker for a new database always suggests workspace.db.
    // Keep the distinct copy name from the preview or from the user's edits.
    const name = backup.value.paths.database.split(/[\\/]/).pop()
    backup.value.paths[key] = key === 'database' && name
      ? path.replace(/[^\\/]+$/, () => name)
      : path
  })
}

function cancelRestore() {
  backup.value = undefined
  error.value = ''
}

async function restore() {
  if (!backup.value || !canRestore.value || activity.value) return
  const { file, fingerprint, paths } = backup.value
  const active = overwrite.value ? current.value?.fingerprint : ''
  if (active === undefined) return
  const destination = { ...paths, database: active ? '' : paths.database }
  if (active) clearConfirmations()
  await run(active ? '正在备份并覆盖当前工作库…' : '正在恢复并打开新工作库…', async () => {
    let page: Page
    if (withCookie.value) page = await restoreBackupWithCookie(file, fingerprint, active, destination, password.value)
    else if (active) page = await overwriteBackup(file, fingerprint, active, destination)
    else page = await importBackup(file, fingerprint, destination)
    emit('opened', page)
  })
  clearPasswords()
}
</script>

<template>
  <fieldset :disabled="!!activity" class="min-w-0 space-y-4 text-sm text-slate-800 wrap-anywhere">
    <p v-if="error || activity || exported" :role="error ? 'alert' : 'status'"
       class="sticky top-0 z-10 max-h-32 overflow-auto rounded-xl border px-4 py-3 shadow-sm select-text"
       :class="error ? 'border-rose-200 bg-rose-50 text-rose-800' : 'border-teal-200 bg-teal-50 text-teal-900'">
      {{ error || activity || '备份已导出到 ' + exported }}
    </p>

    <section class="card">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h3>从备份恢复</h3>
        <button type="button" :class="backup || writable ? 'secondary' : 'primary'" @click="chooseBackup">
          {{ backup ? '重新选择备份' : '选择备份文件' }}
        </button>
      </div>
      <p v-if="!backup" class="hint">选择 .ucm-backup 文件，默认恢复为新副本。{{ writable ? '也可以选择覆盖当前工作库。' : '现有工作库不会被覆盖或合并。' }}</p>
      <template v-else>
        <div class="space-y-2 rounded-lg bg-slate-50 p-3">
          <p class="select-text text-slate-600">{{ backup.file }}</p>
          <div class="flex flex-wrap gap-x-5 gap-y-1 font-medium">
            <span>备份中 {{ backup.total }} 本漫画</span>
            <span v-if="current">当前工作库 {{ current.total }} 本</span>
            <span>WebP 转换{{ backup.paths.disable_webp ? '关闭' : '开启' }}</span>
            <span>请求间隔 {{ backup.delay }} 秒</span>
          </div>
        </div>
        <div v-if="current" role="radiogroup" aria-label="恢复方式" class="flex flex-wrap items-center gap-x-5 gap-y-2">
          <label class="flex cursor-pointer items-center gap-2">
            <input v-model="mode" type="radio" name="restore-mode" value="copy" class="size-4 accent-teal-700">
            恢复为新副本
          </label>
          <label class="flex cursor-pointer items-center gap-2">
            <input v-model="mode" type="radio" name="restore-mode" value="overwrite" class="size-4 accent-teal-700">
            覆盖当前工作库
          </label>
        </div>
        <p v-if="writable && !current" class="hint">当前工作库暂时无法安全覆盖。可恢复为新副本，或确认工作库可写且没有任务运行后重新选择备份。</p>
        <p v-else-if="!overwrite" class="hint">核对路径后将打开新副本。现有工作库不会被覆盖或合并。</p>
        <component v-for="group in groups" :key="group.tag" :is="group.tag">
          <summary v-if="group.tag === 'details'" class="mb-3 cursor-pointer font-medium text-teal-800">更多选项</summary>
          <div class="grid grid-cols-[8rem_minmax(0,1fr)_auto] items-center gap-3">
            <template v-for="field in group.fields" :key="field.key">
              <label :for="'restore-' + field.key">{{ field.title }}</label>
              <input :id="'restore-' + field.key" v-model="backup.paths[field.key]" :required="field.key === 'database'"
                     :placeholder="field.hint" :title="backup.paths[field.key]" spellcheck="false" autocomplete="off"
                     class="min-w-0 rounded-lg border border-slate-300 px-3 py-1.5 outline-teal-700">
              <button type="button" class="secondary" :aria-label="'选择' + field.title" @click="choosePath(field)">
                {{ field.kind === 'file' ? '选择文件' : '选择目录' }}
              </button>
            </template>
          </div>
          <p v-if="group.tag === 'details' && !overwrite" class="hint mt-2">请将新工作库放在漫画来源和目标书库之外。</p>
        </component>
        <p v-if="!overwrite && !backup.paths.database.trim()" class="text-amber-800">请在「更多选项」填写新工作库的位置。</p>
        <p class="hint">
          恢复后可在「漫画来源」调整本地目录。
          <template v-if="!backup.has_cookie">本机 Cookie、代理和远程阅读授权不变。</template>
        </p>
        <div v-if="backup.has_cookie" class="space-y-1.5">
          <div class="flex flex-wrap items-center gap-3">
            <label class="flex cursor-pointer items-center gap-2">
              <input id="restore-cookie" v-model="withCookie" type="checkbox" class="size-4 accent-teal-700">
              恢复 ExHentai Cookie
            </label>
            <input v-if="withCookie" v-model="password" type="password" autocomplete="off" class="max-w-xs grow"
                   aria-label="Cookie 解密密码" placeholder="输入导出时设置的密码">
          </div>
          <p class="hint">
            <span v-if="withCookie" class="font-medium text-amber-800">将替换本机 Cookie。{{ overwrite ? '自动备份不含原 Cookie。' : '' }}</span>
            <span v-else>不勾选则保留本机 Cookie。</span>代理和远程阅读授权不变。
          </p>
        </div>
        <div v-if="overwrite && current" class="space-y-2 rounded-lg bg-amber-50 p-3 leading-6 text-amber-950">
          <p>覆盖前会自动备份当前工作库（.ucm-backup）。原件和 CBZ 不受影响。</p>
          <div class="flex items-center gap-3">
            <span class="select-text">{{ current.backup_dir }}</span>
            <button type="button" class="secondary shrink-0" @click="openBackupDirectory(current.backup_dir)">打开备份目录</button>
          </div>
          <label class="flex items-start gap-2 font-medium">
            <input v-model="confirmOverwrite" type="checkbox" class="mt-1 size-4 shrink-0 accent-rose-700">
            我确认用备份覆盖当前工作库的记录和设置，不合并。
          </label>
        </div>
        <label v-if="unsaved" class="flex items-start gap-2 rounded-lg bg-amber-50 p-3 leading-6 text-amber-900">
          <input v-model="discard" type="checkbox" class="mt-1 size-4 shrink-0 accent-teal-700">
          {{ unsaved }}尚未保存。我确认放弃这些更改。
        </label>
        <div class="flex justify-end gap-3">
          <button type="button" class="secondary" @click="cancelRestore">取消恢复</button>
          <button type="button" :class="overwrite ? 'bg-rose-700 text-white enabled:hover:bg-rose-800' : 'primary'"
                  :disabled="!canRestore" @click="restore">{{ overwrite ? '确认覆盖并打开' : '确认恢复并打开' }}</button>
        </div>
      </template>
    </section>

    <section v-if="!backup" class="card">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h3>导出备份</h3>
        <button type="button" class="secondary" :disabled="!canExport" @click="saveBackup">选择目录并导出</button>
      </div>
      <p class="hint">
        导出已保存的工作库和常用设置，包含已导入的标签译名。原件和 CBZ 需单独备份。代理和远程阅读授权留在本机。
      </p>
      <p v-if="!writable" class="hint">打开可写工作库后即可导出。</p>
      <template v-else>
        <label class="flex w-fit cursor-pointer items-center gap-2">
          <input id="export-cookie" v-model="withCookie" type="checkbox" class="size-4 accent-teal-700">
          加密导出 ExHentai Cookie
        </label>
        <div v-if="withCookie" class="space-y-1.5">
          <div class="grid grid-cols-2 gap-3">
            <input v-model="password" type="password" autocomplete="off" aria-label="Cookie 加密密码" placeholder="设置 Cookie 加密密码">
            <input v-model="repeated" type="password" autocomplete="off" aria-label="重复密码" placeholder="再输入一次密码">
          </div>
          <p v-if="password && !password.trim()" class="text-amber-800">密码不能全为空格。</p>
          <p v-else-if="repeated && password !== repeated" class="text-amber-800">两次输入的密码不一致。</p>
          <p v-else class="hint">仅加密 Cookie。忘记密码仍可恢复工作库。</p>
        </div>
        <p v-if="unsaved" class="text-amber-800">{{ unsaved }}尚未保存，本次导出不包含这些更改。</p>
      </template>
    </section>
  </fieldset>
</template>

<style scoped>
@reference "./style.css";
.card { @apply space-y-4 rounded-xl border border-slate-200 bg-white p-5; }
input[type=password] { @apply min-w-0 rounded-lg border border-slate-300 px-3 py-1.5 outline-teal-700; }
h3 { @apply text-[15px] font-semibold text-slate-800; }
.hint { @apply text-sm leading-6 text-slate-500; }
@media (max-height: 640px) {
  .card { @apply space-y-2.5 p-3.5; }
  .hint { @apply text-[13px] leading-5; }
}
</style>
