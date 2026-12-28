<script lang="ts">
const pinKey = 'ucm-reader-pin-page'
const positionLabels = { page: '页码位置', progress: '进度条位置' }
type DisplayItem = keyof typeof positionLabels
type Position = 'top' | 'bottom'
const positionKey = (item: DisplayItem) => 'ucm-reader-' + item + '-position'
let lastPin = false
const lastPositions: Record<DisplayItem, Position> = { page: 'top', progress: 'top' }
try {
  lastPin = window.localStorage.getItem(pinKey) === 'true'
  for (const item of ['page', 'progress'] as const) {
    if (window.localStorage.getItem(positionKey(item)) === 'bottom') lastPositions[item] = 'bottom'
  }
} catch { /* Storage is optional. */ }

export function plainReaderKey(event: KeyboardEvent) {
  return !event.isComposing && !event.ctrlKey && !event.altKey && !event.metaKey && !event.shiftKey
}
</script>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import UiIcon from './UiIcon.vue'
import ReaderImage from './ReaderImage.vue'

type Direction = -1 | 1
const props = defineProps<{
  bookId?: string
  title: string
  source: string
  total: number
  pageUrl: (page: number) => string
  fullscreen: boolean
  previous?: string
  next?: string
  switching?: boolean
  switchError?: string
}>()
const emit = defineEmits<{ toggleFullscreen: []; adjacent: [direction: Direction] }>()
const fullscreenLabel = computed(() => props.fullscreen ? '退出全屏' : '全屏')
const pinned = ref(lastPin)
const positions = ref({ ...lastPositions })
const together = computed(() => positions.value.page === positions.value.progress)
const settingsOpen = ref(false)
const toolbarVisible = ref(true)
let hovering = false
const focused = ref<HTMLElement>()
const seeking = ref<{ input: HTMLInputElement; id: number }>()
let hideTimer: number | undefined

function togglePin() {
  cancelClick()
  lastPin = pinned.value = !pinned.value
  try { window.localStorage.setItem(pinKey, String(lastPin)) } catch { /* Keep the session value. */ }
}

function setPosition(item: DisplayItem, side: Position) {
  lastPositions[item] = positions.value[item] = side
  try { window.localStorage.setItem(positionKey(item), side) } catch { /* Keep the session value. */ }
}

function scheduleHide() {
  window.clearTimeout(hideTimer)
  if (!toolbarVisible.value) return
  hideTimer = window.setTimeout(() => {
    if (!hovering && !focused.value && !seeking.value && !settingsOpen.value) hideToolbar()
  }, 2500)
}

// The same buttons survive book changes. Don't let a hidden button keep
// keyboard focus and consume the Space shortcut.
function releaseToolbarFocus() {
  focused.value?.blur()
  focused.value = undefined
}

function hideToolbar() {
  window.clearTimeout(hideTimer)
  toolbarVisible.value = false
  settingsOpen.value = false
  hovering = false
  releaseToolbarFocus()
}

function toggleToolbar() {
  if (toolbarVisible.value) return hideToolbar()
  toolbarVisible.value = true
  scheduleHide()
}

function setSettings(open: boolean) {
  cancelClick()
  if (!open && focused.value?.closest('#reader-settings')) focused.value.blur()
  settingsOpen.value = open
  scheduleHide()
}

function blurWindow() {
  cancelClick()
  pointer = undefined
  seeking.value = undefined
  preview.value = undefined
  hideToolbar()
}

type Page = { number: number; src: string; status: 'loading' | 'ready' | 'failed'; still?: boolean }
function load(number: number): Page {
  return { number, src: props.pageUrl(number), status: 'loading' }
}

const pages = ref([load(1)])
const current = computed(() => pages.value[0])
const page = computed(() => current.value.number)
const preview = ref<number>()
const shownPage = computed(() => preview.value ?? page.value)
const progress = computed(() => props.total <= 1 ? 100 : (shownPage.value - 1) * 100 / (props.total - 1))
const previousBook = computed(() => page.value === 1 && props.previous)
const nextBook = computed(() => page.value === props.total && props.next)
const attempted = ref<Direction>()
type ClickAction = Direction | 'toolbar'
let pendingClick: { timer: number; action: ClickAction } | undefined
let clickOrigin: number | 'toolbar' | undefined

function cancelClick() {
  window.clearTimeout(pendingClick?.timer)
  pendingClick = undefined
  clickOrigin = undefined
}

// Each image owns its load state. Reuse adjacent images, including pending requests.
function turn(next: number, retry = false) {
  cancelClick()
  if (settingsOpen.value) setSettings(false)
  preview.value = undefined
  if (props.switching || next < 1 || next > props.total) return
  if (next !== page.value) attempted.value = undefined
  const target = retry ? load(next) : pages.value.find(item => item.number === next) ?? load(next)
  pages.value = [target, ...pages.value.filter(item => Math.abs(item.number - next) === 1)]
}

function beginSeek(event: PointerEvent) {
  if (seeking.value || event.isPrimary === false || event.button > 0) {
    event.preventDefault()
    return
  }
  cancelClick()
  if (settingsOpen.value) setSettings(false)
  pointer = undefined
  seeking.value = { input: event.currentTarget as HTMLInputElement, id: event.pointerId }
}

// The pointer may be outside the toolbar on release. During a drag only
// preview the page number, leaving the current image and its neighbours intact.
function endSeek(event: PointerEvent) {
  if (!seeking.value || event.pointerId !== seeking.value.id) return
  const { input } = seeking.value
  seeking.value = undefined
  if (event.type === 'pointercancel') preview.value = undefined
  else if (preview.value !== undefined) turn(preview.value)
  input.blur()
  scheduleHide()
}

function adjacentTitle(direction: Direction) {
  return direction === -1 ? previousBook.value : nextBook.value
}

function step(direction: Direction, repeat = false) {
  if (!adjacentTitle(direction)) return turn(page.value + direction)
  cancelClick()
  if (props.switching || repeat) return
  if (settingsOpen.value) setSettings(false)
  attempted.value = direction
  emit('adjacent', direction)
}

// Replace the image area on each book change. Keep the trackpad gesture
// alive so momentum from crossing a chapter cannot skip its first page.
watch(() => props.bookId, () => {
  cancelClick()
  pointer = undefined
  seeking.value = undefined
  releaseToolbarFocus()
  attempted.value = preview.value = undefined
  pages.value = [load(1)]
  if (settingsOpen.value) setSettings(false)
})

watch([current, () => current.value.status], () => {
  if (current.value.status !== 'ready') return
  for (const n of [page.value - 1, page.value + 1]) {
    if (n >= 1 && n <= props.total && !pages.value.some(item => item.number === n)) pages.value.push(load(n))
  }
})

let pointer: { id: number; x: number; y: number } | undefined
let dragged = false

function beginSwipe(event: PointerEvent) {
  if (seeking.value || !event.isPrimary) {
    pointer = undefined
    dragged = true
    return
  }
  if (event.button !== 0 || props.switching) return
  dragged = false
  pointer = { id: event.pointerId, x: event.clientX, y: event.clientY }
  const area = event.currentTarget as HTMLElement
  area.setPointerCapture?.(event.pointerId)
}

function endSwipe(event: PointerEvent) {
  if (!pointer || event.pointerId !== pointer.id) return
  const x = event.clientX - pointer.x
  const y = event.clientY - pointer.y
  pointer = undefined
  if (Math.max(Math.abs(x), Math.abs(y)) < 8) return
  // A mouse drag may still be followed by a click on the capture target.
  dragged = true
  cancelClick()
  if (Math.abs(x) >= 48 && Math.abs(x) > Math.abs(y) * 1.4) step(x < 0 ? 1 : -1)
}

let lastWheel = -Infinity
let distance = 0
let turned = false
function wheel(event: WheelEvent) {
  if (event.ctrlKey || event.metaKey || event.altKey || Math.abs(event.deltaX) <= Math.abs(event.deltaY) * 1.4) return
  event.preventDefault()
  const now = performance.now()
  if (now - lastWheel > 220) {
    distance = 0
    turned = false
  }
  lastWheel = now
  if (turned || props.switching || seeking.value) return
  const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? window.innerWidth : 1
  distance += event.deltaX * unit
  if (Math.abs(distance) < 48) return
  turned = true
  step(distance > 0 ? 1 : -1)
}

function performClick(action: ClickAction) {
  cancelClick()
  if (action === 'toolbar') toggleToolbar()
  else step(action)
}

function clickPage(event: MouseEvent) {
  if (dragged || props.switching || seeking.value) return
  // The system double-click interval can be longer than our single-click delay.
  if (event.detail > 1) {
    const origin = clickOrigin
    cancelClick()
    if (origin === 'toolbar') toggleToolbar()
    else if (origin) turn(origin)
    return
  }
  // A new single click at another position confirms the previous click.
  if (pendingClick) {
    const { action } = pendingClick
    const crossing = action !== 'toolbar' && adjacentTitle(action)
    performClick(action)
    if (crossing) return
  }
  cancelClick()
  const x = event.clientX / window.innerWidth
  const action = x < 1 / 3 ? -1 : x > 2 / 3 ? 1 : 'toolbar'
  if (action === 'toolbar') scheduleHide()
  const from = page.value
  // A book change closes the old session, so allow more time for a second click.
  const timer = window.setTimeout(() => {
    performClick(action)
    clickOrigin = action === 'toolbar' ? 'toolbar' : from
  }, action !== 'toolbar' && adjacentTitle(action) ? 600 : 300)
  pendingClick = { timer, action }
}

function toggleFullscreen() {
  cancelClick()
  emit('toggleFullscreen')
}

let keyBook: string | undefined
function keydown(event: KeyboardEvent) {
  if (!plainReaderKey(event) || event.defaultPrevented) return
  if (event.key === ' ' || event.code === 'Space') {
    // Keep Space available to operate a button reached using Tab.
    if (event.target instanceof HTMLButtonElement) return
    event.preventDefault()
    if (!event.repeat && !seeking.value) {
      cancelClick()
      toggleToolbar()
    }
    return
  }
  if (event.key === 'Escape' && settingsOpen.value) {
    event.preventDefault()
    setSettings(false)
    return
  }
  if (event.key === 'Escape' || event.key === 'Enter') cancelClick()
  if (event.target instanceof HTMLInputElement) return
  switch (event.key) {
    case 'ArrowLeft':
    case 'ArrowRight':
      // A held key belongs to the book where it was first pressed.
      if (!event.repeat) keyBook = props.bookId
      if (keyBook === props.bookId) step(event.key === 'ArrowLeft' ? -1 : 1, event.repeat)
      break
    case 'Home': turn(1); break
    case 'End': turn(props.total); break
    default: return
  }
  event.preventDefault()
}

onMounted(() => {
  scheduleHide()
  window.addEventListener('keydown', keydown, true)
  window.addEventListener('blur', blurWindow)
  window.addEventListener('pointerup', endSeek)
  window.addEventListener('pointercancel', endSeek)
})
onUnmounted(() => {
  cancelClick()
  window.clearTimeout(hideTimer)
  window.removeEventListener('keydown', keydown, true)
  window.removeEventListener('blur', blurWindow)
  window.removeEventListener('pointerup', endSeek)
  window.removeEventListener('pointercancel', endSeek)
})
</script>

<template>
  <main aria-label="漫画阅读器" class="relative h-screen overflow-hidden bg-[#101114] text-sm text-slate-100 select-none">
    <header class="absolute inset-x-2 z-10 mx-auto grid max-w-4xl grid-cols-[minmax(0,1fr)_auto_auto]
                   items-center gap-x-1 rounded-2xl border border-white/15 bg-[#171a20]/80 px-3 pt-2 pb-1.5 shadow-lg
                   backdrop-blur-md motion-safe:transition-opacity motion-safe:duration-200 sm:inset-x-4 sm:gap-x-2"
            :class="[positions.progress === 'top' ? 'top-2 sm:top-4' : 'bottom-2 sm:bottom-4',
                     { 'pointer-events-none opacity-0': !toolbarVisible }]"
            @mouseenter="hovering = true" @mouseleave="hovering = false; scheduleHide()"
            @mousedown.prevent="focused?.blur()" @focusin="focused = $event.target as HTMLElement; toolbarVisible = true"
            @focusout="focused = undefined; scheduleHide()">
      <div class="flex min-w-0 flex-1 flex-col sm:flex-row sm:items-center sm:gap-2">
        <h1 class="truncate font-medium" :title="title">{{ title }}</h1>
        <span class="truncate text-xs text-teal-200 sm:max-w-1/3 sm:shrink-0" :title="source">{{ source }}</span>
      </div>
      <button aria-label="阅读设置" title="阅读设置" aria-controls="reader-settings" :aria-expanded="settingsOpen"
              class="aria-expanded:bg-teal-300/15 aria-expanded:text-teal-200" @click="setSettings(!settingsOpen)">
        <UiIcon name="settings" class="size-5" />
        <span class="hidden text-xs sm:inline">阅读设置</span>
      </button>
      <button :title="fullscreenLabel + ' (Enter)'" :aria-label="fullscreenLabel"
              @click="toggleFullscreen">
        <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none"
             stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
          <path v-if="fullscreen" d="M9 3v6H3m12-6v6h6M3 15h6v6m6 0v-6h6" />
          <path v-else d="M9 4H4v5m11-5h5v5M4 15v5h5m6 0h5v-5" />
        </svg>
      </button>
      <div class="col-span-full flex items-center gap-3">
        <input :key="bookId" type="range" aria-label="阅读进度" :aria-valuetext="'第 ' + shownPage + ' 页，共 ' + total + ' 页'"
               min="1" :max="total" :value="shownPage" :disabled="switching || total <= 1"
               class="h-5 min-w-0 flex-1 cursor-pointer appearance-none disabled:cursor-default disabled:opacity-45"
               :style="{ '--progress': progress + '%' }" @mousedown.stop @pointerdown="beginSeek"
               @input="preview = ($event.target as HTMLInputElement).valueAsNumber"
               @change="!seeking && turn(($event.target as HTMLInputElement).valueAsNumber)">
        <span v-if="together" class="min-w-12 text-right text-xs tabular-nums text-slate-300" aria-live="polite" aria-atomic="true">
          <b class="font-medium text-white">{{ shownPage }}</b> / {{ total }}
        </span>
      </div>
      <section v-if="settingsOpen" id="reader-settings" aria-label="阅读设置选项"
               class="absolute right-0 w-72 max-w-full rounded-xl border border-white/15 bg-[#171a20]/95 px-4 py-2 shadow-xl"
               :class="positions.progress === 'top' ? 'top-full mt-2' : 'bottom-full mb-2'">
        <button aria-label="页码常显" :aria-pressed="pinned" class="my-1 w-full justify-between" @click="togglePin">
          页码常显
          <span aria-hidden="true" class="inline-flex h-5 w-9 items-center rounded-full p-0.5"
                :class="pinned ? 'bg-teal-300' : 'bg-white/25'">
            <span class="size-4 rounded-full shadow-sm motion-safe:transition-transform"
                  :class="pinned ? 'translate-x-4 bg-teal-950' : 'bg-white'" />
          </span>
        </button>
        <div v-for="(label, item) in positionLabels" :key="item"
             class="flex items-center justify-between gap-2 border-t border-white/10 py-2">
          <span>{{ label }}</span>
          <div role="group" :aria-label="label" class="flex rounded-lg bg-black/25 p-0.5">
            <button :aria-pressed="positions[item] === 'top'" @click="setPosition(item, 'top')">上方</button>
            <button :aria-pressed="positions[item] === 'bottom'" @click="setPosition(item, 'bottom')">下方</button>
          </div>
        </div>
      </section>
    </header>
    <div :key="bookId" class="relative flex h-full touch-pan-y touch-pinch-zoom items-center justify-center"
         @pointerdown="beginSwipe" @pointerup="endSwipe" @pointercancel="pointer = undefined" @lostpointercapture="pointer = undefined"
         @wheel="wheel" @click="clickPage" @dblclick="!dragged && toggleFullscreen()">
      <div v-if="current.status === 'failed'" class="mx-14 text-center" @pointerdown.stop @click.stop @dblclick.stop>
        <p role="alert">第 {{ page }} 页加载失败</p>
        <div class="mt-3 flex flex-wrap justify-center gap-2">
          <button class="primary" :disabled="switching" @click="turn(page, true)">重试</button>
          <button v-if="page < total || next" :disabled="switching" class="bg-white/10 hover:bg-white/20" @click="step(1)">跳过此页</button>
        </div>
      </div>
      <p v-else-if="current.status === 'loading'" role="status" class="pointer-events-none text-slate-400">加载中…</p>
      <template v-for="item in pages" :key="item.number">
        <ReaderImage v-if="item.status !== 'failed'" :url="item.src" :active="item === current" :page="item.number"
                     :visible="item === current && item.status === 'ready'"
                     @ready="item.status = 'ready'; item.still = $event"
                     @loading="item.status = 'loading'" @failed="item.status = 'failed'" />
      </template>
    </div>
    <span v-if="toolbarVisible ? !together : pinned" :aria-hidden="together" :aria-live="together ? undefined : 'polite'"
          :class="positions.page === 'top' ? 'top-3' : 'bottom-3'"
          class="pointer-events-none absolute right-3 rounded-full bg-black/60 px-2.5 py-1 text-xs tabular-nums text-white/90">
      {{ shownPage }} / {{ total }}
    </span>
    <div v-if="switching || (attempted && switchError)"
         :class="positions.progress === 'top' ? 'bottom-12' : 'top-12'"
         class="absolute inset-x-4 mx-auto flex w-fit max-w-[90%] items-center gap-2 rounded-xl bg-slate-950/90 px-4 py-2 shadow-lg">
      <p v-if="switching" role="status">正在切换漫画…</p>
      <template v-else>
        <p role="alert">{{ switchError }}</p>
        <button class="shrink-0 bg-white/10 hover:bg-white/20" @click="attempted && step(attempted)">重试</button>
      </template>
    </div>
    <p v-else-if="current.still" role="status" :class="positions.progress === 'top' ? 'bottom-12' : 'top-12'"
       class="pointer-events-none absolute inset-x-4 mx-auto w-fit rounded-xl bg-slate-950/90 px-4 py-2 text-center text-xs">
      动图无法安全播放，仅显示静态首帧
    </p>
  </main>
</template>

<style scoped>
header button { min-width: 2rem; height: 2rem; padding: 0 .5rem; flex-shrink: 0; }
header button:enabled:hover { background: rgb(255 255 255 / 10%); }
section > button { padding: 0; justify-content: space-between; }
[role="group"] button { height: 1.75rem; font-size: .75rem; color: var(--color-slate-300); }
[role="group"] button[aria-pressed="true"] { color: var(--color-teal-100); background: rgb(94 234 212 / 18%); }
header input {
  background: linear-gradient(to right, rgb(94 234 212 / 84%) var(--progress), rgb(255 255 255 / 24%) var(--progress))
    center / 100% 4px no-repeat;
}
header input::-webkit-slider-thumb {
  appearance: none;
  width: .8rem;
  height: .8rem;
  border-radius: 50%;
  background: rgb(153 246 228 / 92%);
  box-shadow: 0 0 0 2px rgb(15 23 42 / 35%);
}
button:focus-visible, input:focus-visible { outline-color: var(--color-teal-300); }
</style>
