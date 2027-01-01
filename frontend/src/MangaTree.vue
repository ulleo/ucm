<script lang="ts">
// Keep the last width across view switches even when storage is unavailable.
const widthKey = 'ehv-tree-percent'
const defaultWidth = 46
let lastWidth = defaultWidth
try {
  const saved = Number(window.localStorage.getItem(widthKey))
  if (saved >= 34 && saved <= 56) lastWidth = saved
} catch { /* Storage is optional. */ }
</script>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { batchSetTags, loadTree, moveToFolder, type BatchTagEdit, type RepackSelection, type Tag, type TreeNode } from './library'
import { packFilters, states } from './status'
import { directorySize, useTreeNavigation, type TreeFilters } from './tree'
import { addMembers } from './series'
import SeriesPanel from './SeriesPanel.vue'
import DirectoryPanel from './DirectoryPanel.vue'
import MangaDetail from './MangaDetail.vue'
import TreeBranch from './TreeBranch.vue'
import UiIcon from './UiIcon.vue'
import { useLibraryViews } from './editor'

const props = defineProps<{ focusGid?: string }>()
const emit = defineEmits<{ searchTag: [tag: Tag]; repack: [] }>()
const filters = defineModel<TreeFilters>('filters', { required: true })
const { roots, selected, readerSeriesId, rows, select, locate, replace, folderOf } = useTreeNavigation(filters)
const directoryCount = computed(() => rows.filtered ? roots.value?.filter(rows.visible).length : roots.value?.length)
const tree = ref<HTMLElement>()
const directory = ref<InstanceType<typeof DirectoryPanel>>()
defineExpose({ repackSelection })

function repackSelection(): RepackSelection {
  if (!roots.value || unavailable.value) throw new Error(error.value || '请等待目录树加载完成。')
  const checked = new Set(directory.value?.selected)
  const { keyword, status } = filters.value
  const state = status === 'warning' || status === 'original' ? packFilters[status] : status && states[status].label
  const label = [checked.size ? '目录勾选 · ' + selected.value?.name : '目录树', state, keyword].filter(Boolean).join(' · ')
  const items: RepackSelection['items'] = []
  const seen = new Set<string>()
  function visit(node: TreeNode) {
    const { gid } = node
    if (!gid) return node.children?.forEach(visit)
    // Only matching leaves are eligible, even when a folder's select-all
    // includes hidden books. A book in several series can match any leaf.
    if (!node.status || !rows.visible(node) || seen.has(gid) || (checked.size && !checked.has(gid))) return
    seen.add(gid)
    items.push({ gid, title: node.name, folder: node.target_folder ?? '', status: node.status,
      has_warning: node.has_warning, kept_original: node.kept_original })
  }
  roots.value.forEach(visit)
  return { label, items, checked: checked.size }
}
const width = ref(lastWidth)

function resize(event: PointerEvent) {
  const handle = event.currentTarget as HTMLElement
  if (!handle.hasPointerCapture(event.pointerId)) return
  const { left, width: total } = handle.parentElement!.getBoundingClientRect()
  width.value = Math.min(56, Math.max(34, Math.round(100 * (event.clientX - left - handle.offsetWidth / 2) / total)))
}

function rememberWidth(value: number) {
  lastWidth = width.value = Math.min(56, Math.max(34, value))
  try { window.localStorage.setItem(widthKey, String(width.value)) } catch { /* Keep the session value. */ }
}

const error = ref('')
const loading = ref(false)
const unavailable = computed(() => loading.value || !!error.value)
let revision = 0

async function showManga(gid: string) {
  if (!locate(gid)) return
  await nextTick()
  tree.value?.querySelector('[aria-current="true"]')?.scrollIntoView?.({ block: 'center' })
}

async function load() {
  const current = ++revision
  loading.value = true
  error.value = ''
  moveNotice.value = ''
  try {
    const nodes = await loadTree()
    if (current !== revision) return
    const initial = !roots.value
    replace(nodes)
    if (initial && props.focusGid) showManga(props.focusGid)
  } catch (cause) {
    if (current === revision) error.value = cause instanceof Error ? cause.message : '无法加载目录树。'
  } finally {
    if (current === revision) loading.value = false
  }
}

const { writable, canWrite, registerTree, refresh } = useLibraryViews()
const tagNotice = ref('')
watch(selected, () => { tagNotice.value = '' }, { flush: 'sync' })

async function applyTags(gids: string[], edit: BatchTagEdit) {
  const count = await batchSetTags(gids, edit)
  await refresh()
  // A folder inferred from tags may disappear with its last book.
  tagNotice.value = `已更新 ${count} 本漫画的资料`
  if (error.value) return
  const moved = new Set(gids)
  if (selected.value) directorySize(selected.value, gid => moved.delete(gid))
  if (moved.size) tagNotice.value += `。${moved.size} 本已显示在其他目录，请核对勾选范围。`
}

const moving = ref(false)
const moveError = ref('')
const moveNotice = ref('')
const movable = computed(() => canWrite.value && !moving.value)
let dragging: string | undefined
let hovered: HTMLButtonElement | undefined
const peekFolder = ref('')
let peekTimer: ReturnType<typeof setTimeout> | undefined
const revealFolders = ref(false)
let revealTimer: ReturnType<typeof setTimeout> | undefined

function endDrag() {
  clearTimeout(revealTimer)
  highlight(undefined)
  peekFolder.value = ''
  dragging = undefined
  revealFolders.value = false
}

function beginDrag(event: DragEvent) {
  if (!movable.value) return
  dragging = (event.target as Element).closest('button')?.dataset.gid
  moveError.value = ''
  moveNotice.value = ''
  if (dragging && event.dataTransfer) {
    event.dataTransfer.effectAllowed = 'move'
    event.dataTransfer.setData('application/x-ehv-gid', dragging)
  }
  // Let the WebView capture the drag image before revealing other folders.
  if (dragging && rows.filtered) revealTimer = setTimeout(() => { revealFolders.value = true }, 0)
}

function destination(event: DragEvent) {
  if (!movable.value || !dragging) return
  const button = (event.target as Element).closest('button')
  if (button?.dataset.folder || button?.dataset.series) return button
}

function highlight(button?: HTMLButtonElement) {
  if (button === hovered) return
  clearTimeout(peekTimer)
  hovered?.removeAttribute('data-drop-target')
  hovered = button
  hovered?.setAttribute('data-drop-target', '')
  const folder = button?.dataset.folder
  if (folder && button.getAttribute('aria-expanded') === 'false') {
    peekTimer = setTimeout(() => { peekFolder.value = folder }, 450)
  }
}

function dragOver(event: DragEvent) {
  const target = destination(event)
  highlight(target)
  if (target) event.preventDefault()
}

async function drop(event: DragEvent) {
  const target = destination(event)
  const gid = dragging
  endDrag()
  if (!target || !gid) return
  const { folder, series } = target.dataset
  moving.value = true
  moveError.value = ''
  try {
    const source = folderOf(gid)
    let notice = ''
    if (series) {
      if (!source || source.name === '待整理' || source.name === '_unknown') {
        moveError.value = '请先把漫画整理到作者或社团目录，再加入系列。'
        return
      }
      await addMembers(Number(series), [gid])
      notice = '已加入系列「' + target.title + '」，原分组保留'
    } else if (folder) {
      await moveToFolder(gid, folder)
      const pending = source?.name === '待整理'
      notice = folder === '_unknown' ? '已设为未分组。' : '目标分组已设为「' + folder + '」。'
      if (pending) notice += '作品仍在「待整理」，'
      if (folder === '_unknown') notice += '不参与全库打包。'
      else if (pending) notice += '会参与全库打包。'
    }
    await refresh()
    moveNotice.value = notice
  } catch (cause) {
    moveError.value = cause instanceof Error ? cause.message : (series ? '加入系列失败，请重试。' : '移动失败，请重试。')
  } finally {
    moving.value = false
  }
}

registerTree(load)
onMounted(load)
onUnmounted(endDrag)
</script>

<template>
  <nav ref="tree" id="library-tree" aria-label="漫画目录树" :style="{ width: width + '%' }"
       class="min-w-0 shrink-0 overflow-auto scroll-pt-12 bg-(--rail) text-sm">
    <div class="sticky top-0 z-10 border-b border-slate-200 bg-(--rail) px-5 py-3">
      <div class="flex items-center justify-between gap-2">
        <h2 class="font-semibold">漫画目录</h2>
        <span v-if="roots && !error" class="text-xs tabular-nums text-slate-500">
          {{ rows.filtered ? '匹配' : '共' }} {{ directoryCount }} 个目录
        </span>
      </div>
      <p v-if="moveError || moveNotice" :role="moveError ? 'alert' : 'status'"
         class="mt-2 max-h-15 overflow-auto text-xs leading-5 wrap-anywhere"
         :class="moveError ? 'text-rose-800' : 'text-teal-800'">{{ moveError || moveNotice }}</p>
    </div>
    <p v-if="error" role="alert" class="p-3 text-rose-800 wrap-anywhere">{{ error }} <button class="secondary" @click="load">重试</button></p>
    <p v-else-if="!roots" role="status" class="p-3 text-slate-600">正在读取目录…</p>
    <p v-if="roots && !error && rows.empty" role="status" class="p-3 text-center text-sm text-slate-600">没有匹配的目录或漫画</p>
    <ul v-if="roots && !error" class="p-3" @dragstart="beginDrag" @dragend="endDrag"
        @dragover="dragOver" @dragleave="highlight()" @drop.prevent="drop">
      <TreeBranch v-for="node in roots" :key="node.name" :movable="movable" :node="node" :selected="selected"
                  :rows="rows" :reveal-folders="revealFolders"
                  :peek="peekFolder === node.name" @select="select" />
    </ul>
  </nav>
  <div role="separator" tabindex="0" aria-label="目录树宽度" aria-orientation="vertical" aria-controls="library-tree"
       :aria-valuenow="width" aria-valuemin="34" aria-valuemax="56" :aria-valuetext="width + '%'"
       class="splitter group grid w-3 shrink-0 cursor-col-resize touch-none place-items-center select-none focus-visible:outline-none!"
       title="拖动调节目录树宽度，双击还原"
       @pointerdown="($event.currentTarget as HTMLElement).setPointerCapture($event.pointerId)"
       @pointermove="resize" @lostpointercapture="rememberWidth(width)" @dblclick="rememberWidth(defaultWidth)"
       @keydown.left.prevent="rememberWidth(width - 2)" @keydown.right.prevent="rememberWidth(width + 2)"
       @keydown.enter.prevent="rememberWidth(defaultWidth)">
    <span class="h-10 w-1 rounded-full bg-slate-300 group-hover:bg-teal-600 group-focus-visible:bg-[#5988bd] group-focus-visible:ring-2 group-focus-visible:ring-blue-100"></span>
  </div>
  <MangaDetail v-if="selected?.gid" :key="selected.gid" class="flex-1" :gid="selected.gid" :series-id="readerSeriesId" locate
               @locate="showManga(selected.gid)" @search-tag="emit('searchTag', $event)" @close="selected = undefined" />
  <SeriesPanel v-else-if="selected?.series_id" :key="selected.series_id" :node="selected" :id="selected.series_id"
               :roots="roots ?? []" :tree-unavailable="unavailable" @select="showManga" />
  <section v-else :key="selected?.name"
           class="@container flex min-w-0 flex-1 flex-col overflow-auto bg-white text-sm wrap-anywhere">
    <p v-if="tagNotice" role="status" class="shrink-0 bg-teal-50 px-4 py-2 text-teal-900">{{ tagNotice }}</p>
    <DirectoryPanel v-if="selected" ref="directory" :node="selected" :filtered="rows.filtered" :apply-tags="applyTags"
                    :tree-unavailable="unavailable" @open-tags="tagNotice = ''" @repack="emit('repack')" />
    <div v-else class="flex flex-1 flex-col items-center justify-center gap-2 p-4 text-center text-slate-600">
      <UiIcon name="folder" class="mb-1 size-12 rounded-xl bg-teal-50 p-2.5 text-teal-700" />
      <h2 class="text-base font-semibold text-slate-800">从左侧选择目录、系列或漫画</h2>
      <p>{{ writable ? '选择目录可批量整理，选择漫画可编辑详情。' : '选择后可在这里查看详情。' }}</p>
    </div>
  </section>
</template>

<style scoped>
.splitter { background: linear-gradient(to right, var(--rail) calc(50% - 1px), var(--line) calc(50% - 1px) 50%, white 50%); }
</style>
