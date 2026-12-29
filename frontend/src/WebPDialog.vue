<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef } from 'vue'
import ListPager from './ListPager.vue'
import ListSort from './ListSort.vue'
import { orderedItems, useListPage, type ListOrder } from './listView'
import { useTasks } from './tasks'
import { selectPath } from './settings'
import { size, startWebPConversion, startWebPTrial, webPInventory, type WebPItem } from './webp'

const props = defineProps<{ task: string; target: string }>()
const emit = defineEmits<{ rescan: []; detail: [gid: string] }>()
const { running, start } = useTasks()!
const dialog = ref<HTMLDialogElement>()
const items = shallowRef<WebPItem[]>()
const confirming = ref(false)
const backupDir = ref('')
const busy = ref(false)
const error = ref('')
const ready = computed(() => items.value?.filter(item => item.status === 'ready') ?? [])
const skip = computed(() => items.value?.filter(item => item.status === 'skip').length ?? 0)
const checked = shallowRef(new Set<string>())
const selected = computed(() => ready.value.filter(item => checked.value.has(item.gid)))
const backup = computed(() => backupFor(ready.value))
const needed = computed(() => backupFor(selected.value))
const keyword = ref('')
const status = ref<WebPItem['status'] | 'backup' | ''>('')
const filtered = computed(() => !!(keyword.value.trim() || status.value))
const matches = computed(() => {
  const text = keyword.value.trim().toLowerCase()
  const filter = status.value
  return items.value?.filter(item => {
    if (filter && (filter === 'backup' ? !item.backup : item.status !== filter)) return false
    return !text || [item.path, item.title, item.gid].some(value => value.toLowerCase().includes(text))
  }) ?? []
})
const selectable = computed(() => matches.value.filter(item => item.status === 'ready'))
const outside = computed(() => checked.value.size - selectable.value.filter(item => checked.value.has(item.gid)).length)
const fields = [
  { key: 'title', label: '标题' }, { key: 'gid', label: 'GID' }, { key: 'path', label: '入库路径' },
  { key: 'bytes', label: '文件大小' }, { key: 'status', label: '盘点状态' }, { key: 'backup', label: '备份要求' },
  { key: 'problem', label: '异常原因' }, { key: 'selected', label: '勾选状态' },
]
const statuses = { ready: '待转换', skip: '无需处理', error: '异常' }
const order = ref<ListOrder>({ key: '', descending: false })
const ordered = computed(() => orderedItems(matches.value, order.value, (item, key) => {
  switch (key) {
    case 'status': return statuses[item.status]
    case 'backup': return item.status === 'ready' ? item.backup : undefined
    case 'selected': return checked.value.has(item.gid)
    case 'bytes': return item.bytes || undefined
    case 'title': case 'gid': case 'path': case 'problem': return item[key]
  }
}))
const { page, pages, visible, list } = useListPage(ordered, order, matches)

function backupFor(books: WebPItem[]) {
  const backups = books.filter(item => item.backup)
  return { count: backups.length, bytes: backups.reduce((sum, item) => sum + item.bytes, 0) }
}

async function open() {
  if (running.value || busy.value) return
  dialog.value?.showModal()
  if (items.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await webPInventory(props.task)
    items.value = result.items
    backupDir.value = result.backup_dir
    await nextTick()
    dialog.value?.querySelector('h2')?.focus()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '读取失败，请重新盘点。'
  } finally {
    busy.value = false
  }
}

async function chooseBackup() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const path = await selectPath('directory')
    if (path) backupDir.value = path
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '无法选择备份目录。'
  } finally {
    busy.value = false
  }
}

async function confirm(show: boolean) {
  if (busy.value) return
  confirming.value = show
  error.value = ''
  await nextTick()
  dialog.value?.querySelector('h2')?.focus()
}

function cancel() {
  if (busy.value) return
  if (confirming.value) confirm(false)
  else dialog.value?.close()
}

function showDetail(gid: string) {
  if (busy.value) return
  dialog.value?.close()
  emit('detail', gid)
}

const missingBackup = computed(() => needed.value.count > 0 && !backupDir.value)
function submit() {
  if (!selected.value.length || busy.value || running.value || (confirming.value && missingBackup.value)) return
  const gids = selected.value.map(item => item.gid)
  busy.value = true
  error.value = ''
  start(async () => {
    try {
      const id = confirming.value
        ? await startWebPConversion(props.task, gids, needed.value.count ? backupDir.value : '')
        : await startWebPTrial(props.task, gids)
      dialog.value?.close()
      confirming.value = false
      return id
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : '无法启动后台任务。'
      throw cause
    } finally {
      busy.value = false
    }
  })
}

defineExpose({ open })
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <dialog ref="dialog" aria-labelledby="webp-heading" @cancel.prevent="cancel"
          :class="confirming ? 'max-w-xl' : 'max-w-4xl'"
          class="m-auto w-[calc(100vw-2rem)] rounded-2xl bg-white text-sm text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <section class="flex max-h-[calc(100dvh-3rem)] flex-col">
      <header class="shrink-0 border-b border-slate-200 px-5 py-4">
        <div class="flex items-baseline gap-3">
          <h2 id="webp-heading" tabindex="-1" class="shrink-0 text-lg font-semibold outline-none!">{{ confirming ? '确认转换为 WebP' : '转换为 WebP' }}</h2>
          <p v-if="!confirming" :title="target" class="truncate text-xs text-slate-500">{{ target }}</p>
          <button v-if="!confirming" class="ml-auto shrink-0 text-teal-800 hover:bg-teal-50" :disabled="busy"
                  title="清空本次选择，重新核验当前书库" @click="$emit('rescan')">重新盘点</button>
        </div>
        <p v-if="items && !confirming" class="mt-2 text-slate-600">
          <strong class="text-teal-800">待转换 {{ ready.length }} 本</strong>（需备份 {{ backup.count }} 本，预计 {{ size(backup.bytes) }}）
          · 无需处理 {{ skip }} 本 · 异常 {{ items.length - ready.length - skip }} 本
        </p>
        <p v-if="ready.length && !confirming" class="mt-1 text-xs leading-5 text-slate-600">
          直接处理已登记的 CBZ，已有 WebP 不会重复压缩。试转不会改动书库，可查看转换后的大小和用时。
        </p>
      </header>
      <div v-if="confirming" class="min-h-0 space-y-3 overflow-auto p-5 leading-6 wrap-anywhere">
        <p class="font-medium">已选 {{ selected.length }} 本<span v-if="outside">（含筛选外 {{ outside }} 本）</span> · 需备份 {{ needed.count }} 本 · 预计备份占用 {{ size(needed.bytes) }}</p>
        <p>书库 · {{ target }}</p>
        <p class="rounded-lg bg-amber-50 p-3 text-amber-950">
          将重新核验并替换所选 CBZ，统一图片编号。转换可能有损，体积可能增加。原件保持不变。
        </p>
        <template v-if="needed.count">
          <div class="flex items-center gap-2">
            <p class="min-w-0 flex-1">备份目录 · {{ backupDir || '尚未选择' }}</p>
            <button class="secondary shrink-0" :disabled="busy" @click="chooseBackup">选择备份目录</button>
          </div>
          <p class="text-xs leading-5 text-slate-600">
            不能核实原件完整一致时，先备份旧包。请选择独立于原件、书库和工作库的目录。备份按批次保留，需手动清理。
          </p>
        </template>
        <p v-else class="text-slate-600">原件已核实一致，本次不备份旧包。</p>
      </div>
      <template v-else-if="items">
        <fieldset :disabled="busy" class="flex min-w-0 shrink-0 flex-wrap items-center gap-2 border-b border-slate-200 bg-slate-50 px-5 py-2 text-xs">
          <input v-model="keyword" type="search" aria-label="筛选已入库作品" placeholder="搜索标题、路径或 GID"
                 class="min-w-36 flex-1 rounded-lg border border-slate-300 bg-white px-2 py-2">
          <select v-model="status" aria-label="盘点状态" class="rounded-lg border border-slate-300 bg-white px-2 py-2">
            <option value="">全部 {{ items.length }}</option>
            <option value="ready">{{ statuses.ready }}</option>
            <option value="backup">需备份</option>
            <option value="skip">{{ statuses.skip }}</option>
            <option value="error">{{ statuses.error }}</option>
          </select>
          <ListSort v-model="order" :fields="fields" />
          <button class="secondary" :disabled="checked.size - outside === selectable.length"
                  @click="checked = new Set([...checked, ...selectable.map(item => item.gid)])">
            {{ filtered ? '全选筛选结果' : '全选待转换' }}
          </button>
          <button class="secondary" :disabled="!checked.size" @click="checked = new Set()">清空勾选</button>
        </fieldset>
        <div ref="list" class="min-h-0 overflow-auto px-5">
          <p v-if="!items.length" class="py-8 text-center text-slate-600">当前书库没有已登记的入库作品。</p>
          <p v-else-if="!matches.length" class="py-8 text-center text-slate-600">没有匹配的作品。</p>
          <div v-for="item in visible" :key="item.gid" class="flex items-start gap-3 border-b border-slate-100 last:border-0">
            <label class="flex min-w-0 flex-1 items-start gap-3 py-3"
                   :class="item.status === 'ready' && 'cursor-pointer hover:bg-teal-50'">
              <input v-model="checked" type="checkbox" :value="item.gid" :disabled="busy || item.status !== 'ready'"
                     :aria-label="'选择 ' + item.path" class="mt-0.5 size-4 shrink-0 accent-teal-700">
              <span class="min-w-0 flex-1 wrap-anywhere">
                <strong class="font-medium">{{ item.title }}</strong>
                <span class="ml-2 text-xs text-slate-500">{{ item.gid }}</span>
                <span class="mt-1 block text-xs text-slate-600">{{ item.path }}</span>
                <span v-if="item.problem" class="mt-1 block text-xs text-rose-800">{{ item.problem }}</span>
              </span>
              <span v-if="item.bytes" class="text-xs leading-5 text-slate-500 tabular-nums">{{ size(item.bytes) }}</span>
              <span v-if="item.status !== 'error'" class="w-16 shrink-0 text-right text-xs leading-5">
                <span v-if="item.status === 'skip'" class="text-slate-500">无需处理</span>
                <span v-else-if="item.backup" class="text-amber-800">需备份</span>
                <span v-else class="text-teal-800">免备份</span>
              </span>
            </label>
            <div v-if="item.status === 'error'" class="flex w-16 shrink-0 flex-col items-end pt-3 text-xs leading-5 text-rose-800">
              异常
              <button type="button" class="px-0! whitespace-nowrap text-teal-800 hover:underline" :disabled="busy"
                      :aria-label="'查看详情 ' + item.path" @click="showDetail(item.gid)">查看详情</button>
            </div>
          </div>
        </div>
      </template>
      <p v-if="busy && !items" role="status" class="p-5">正在读取盘点结果…</p>
      <p v-if="error" role="alert" class="overflow-auto p-5 text-rose-800 wrap-anywhere">{{ error }}</p>
      <footer class="flex shrink-0 flex-wrap items-center justify-end gap-3 border-t border-slate-200 bg-slate-50 px-5 py-3">
        <template v-if="confirming">
          <button class="secondary" :disabled="busy" @click="cancel">返回选择</button>
          <button class="primary" :disabled="busy || missingBackup" @click="submit">确认转换</button>
        </template>
        <template v-else>
          <p v-if="items" role="status" class="mr-auto">已选 {{ selected.length }} 本<span v-if="outside" class="text-amber-800">（含筛选外 {{ outside }} 本）</span> · 需备份 {{ needed.count }} 本（{{ size(needed.bytes) }}）</p>
          <ListPager v-if="pages > 1" label="盘点" :page="page" :pages="pages" :disabled="busy" @change="page = $event" />
          <button class="secondary" :disabled="busy" @click="cancel">关闭</button>
          <button v-if="items" class="secondary" :disabled="busy || !checked.size" @click="submit">试转</button>
          <button v-if="items" class="primary" :disabled="busy || !checked.size" @click="confirm(true)">正式转换</button>
        </template>
      </footer>
    </section>
  </dialog>
</template>
