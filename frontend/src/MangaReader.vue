<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import ReaderIcon from './ReaderIcon.vue'
import ReaderImage from './ReaderImage.vue'
import ReaderPanel from './ReaderPanel.vue'
import type { Chapter, ReaderChapters } from './readerChapters'
import type { ChapterTarget } from './reader'
import { actions, directions, saveMode, shortcut, usePreferences, type Mode } from './readerPreferences'
import { useReaderPages } from './readerPages'

type Direction = -1 | 1
const props = defineProps<{
  chapters?: ReaderChapters
  bookId?: string
  autoStrip?: boolean
  startAtEnd?: boolean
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
const emit = defineEmits<{ toggleFullscreen: []; adjacent: [target: ChapterTarget, from?: Chapter] }>()
const prefs = usePreferences()
const mode = defineModel<Mode>('mode', { default: 'auto' })
function selectMode(value: Mode) {
  // Even the selected option may have been inherited from another chapter.
  saveMode(props.chapters?.current.value.key, value)
  mode.value = value
}

const strip = computed(() => mode.value === 'strip' || (mode.value === 'auto' && !!props.autoStrip))
const {
  page, pages, viewport, zoom, ready, rects, visible, canPanX, canPanY, scrollStep, scrollContinuously, stopScroll,
  jump, reset, savePosition, magnify, decoded, failed, retry, pan, edgeError, retryEdge,
} = useReaderPages(props, prefs, strip)
const lastVisible = computed(() => visible.value.at(-1)!)
const still = computed(() => pages.value.some(p => p.visible && p.still && p.status === 'ready'))
const fullscreenLabel = computed(() => props.fullscreen ? '退出全屏' : '全屏')
const together = computed(() => prefs.page === prefs.progress)
const panel = ref<'settings' | 'help'>()
const sheet = ref<InstanceType<typeof ReaderPanel>>()
const toolbarVisible = ref(true)
const focused = ref<HTMLElement>()
const seeking = ref<{ input: HTMLInputElement; id: number }>()
const preview = ref<number>()
const shownPage = computed(() => preview.value ?? page.value)
const progress = computed(() => props.total <= 1 ? 100 : (shownPage.value - 1) * 100 / (props.total - 1))
const counter = computed(() => preview.value === undefined ? page.value + ' / ' + props.total : '第 ' + preview.value + ' 页')
const attempted = ref<ChapterTarget>()
let attemptedFrom: Chapter | undefined
let hovering = false
let hideTimer: number | undefined
let heldKey: { key: string; bookId?: string } | undefined
let stripPress: { arrow: string; direction: Direction; timer?: number } | undefined
// A repeated keydown may omit the repeat flag. A cancelled hold also
// stays down until keyup, even if dragging or reversing stopped the motion.
const stripArrowsDown = new Set<string>()

function interruptScroll(continuePan = false) {
  heldKey = undefined
  window.clearTimeout(stripPress?.timer)
  stripPress = undefined
  stopScroll(continuePan)
}

function scheduleHide() {
  window.clearTimeout(hideTimer)
  if (!toolbarVisible.value) return
  hideTimer = window.setTimeout(() => {
    if (!hovering && !focused.value && !seeking.value && !panel.value) hideToolbar()
  }, 2500)
}

function releaseToolbarFocus() {
  focused.value?.blur()
  focused.value = undefined
}

function hideToolbar() {
  window.clearTimeout(hideTimer)
  toolbarVisible.value = false
  panel.value = undefined
  hovering = false
  releaseToolbarFocus()
}

function toggleToolbar() {
  if (toolbarVisible.value) return hideToolbar()
  toolbarVisible.value = true
  scheduleHide()
}

function openPanel(value?: 'settings' | 'help') {
  interruptScroll()
  cancelClick()
  cancelSeek()
  releaseToolbarFocus()
  hovering = false
  panel.value = value
  if (!value) nextTick(() => viewport.value?.focus({ preventScroll: true }))
  scheduleHide()
}

function blurWindow() {
  stripArrowsDown.clear()
  interruptScroll()
  cancelClick()
  stopDrag()
  cancelSeek()
  hideToolbar()
}

function cancelSeek() {
  seeking.value = undefined
  preview.value = undefined
}

function beginSeek(event: PointerEvent) {
  if (seeking.value || event.isPrimary === false || event.button > 0) {
    event.preventDefault()
    return
  }
  interruptScroll()
  cancelClick()
  stopDrag()
  seeking.value = { input: event.currentTarget as HTMLInputElement, id: event.pointerId }
}

function endSeek(event: PointerEvent) {
  if (!seeking.value || event.pointerId !== seeking.value.id) return
  const { input } = seeking.value
  seeking.value = undefined
  if (event.type === 'pointercancel') preview.value = undefined
  else if (preview.value !== undefined) turn(preview.value)
  input.blur()
  scheduleHide()
}

function turn(next: number, fromBottom = false) {
  cancelClick()
  cancelSeek()
  if (props.switching || next < 1 || next > props.total) return
  if (panel.value) openPanel()
  if (next !== page.value) attempted.value = undefined
  jump(next, fromBottom)
}

function chapter(target: ChapterTarget, from?: Chapter) {
  const origin = from ?? props
  if (props.switching || !(target === 'next' ? origin.next : origin.previous)) return
  interruptScroll()
  stopDrag()
  cancelClick()
  cancelSeek()
  if (panel.value) openPanel()
  attempted.value = target
  attemptedFrom = from
  if (from) emit('adjacent', target, from)
  else emit('adjacent', target)
}

function adjacentTitle(direction: Direction) {
  return direction === -1 ? page.value === 1 && props.previous : page.value === props.total && props.next
}

function step(direction: Direction, key?: { vertical: boolean; repeat: boolean }) {
  if (props.switching) return
  const wide = !!key && !strip.value && prefs.sizing === 'wide'
  const scroll = strip.value || (wide && key.vertical && ready.value)
  function pastEdge() {
    stopScroll()
    if (strip.value && props.chapters && direction > 0) {
      // The last visible page can be in a different chapter from the top.
      if (!key?.repeat) chapter('next', props.chapters.at(lastVisible.value))
      return
    }
    if (!adjacentTitle(direction)) return turn(page.value + direction, wide && direction < 0)
    if (!key?.repeat) chapter(direction < 0 ? 'previousEnd' : 'next')
  }
  if (scroll) return scrollStep(direction, key, pastEdge)
  pastEdge()
}

watch(page, () => { attempted.value = undefined })
watch([strip, () => props.switchError], ([layout, error], [oldLayout]) => {
  if (!error && layout === oldLayout) return
  // Late strip detection must not interrupt a held left/right key.
  if (stripPress) interruptScroll()
})

// Scrolling changes the chapter under the same pointer or held key.
watch(() => props.bookId, () => {
  if (heldKey) heldKey.bookId = props.bookId
  if (!props.chapters) {
    interruptScroll()
    stopDrag()
  }
  cancelClick()
  cancelSeek()
  releaseToolbarFocus()
  attempted.value = undefined
  panel.value = undefined
  scheduleHide()
})

watch(() => pages.value[0]?.status, status => {
  if (stripPress && status === 'failed') interruptScroll()
})

let pointer: { id: number; x: number; y: number; lastX: number; lastY: number } | undefined
let dragged = false
const panning = ref(false)

function beginSwipe(event: PointerEvent) {
  interruptScroll()
  if (seeking.value || !event.isPrimary) {
    stopDrag()
    dragged = true
    return
  }
  if (event.button !== 0 || props.switching) return
  dragged = false
  pointer = { id: event.pointerId, x: event.clientX, y: event.clientY, lastX: event.clientX, lastY: event.clientY }
  const target = (event.target as HTMLElement).closest('button') ?? viewport.value
  target?.setPointerCapture?.(event.pointerId)
}

function drag(event: PointerEvent) {
  if (props.switching || !pointer || event.pointerId !== pointer.id || !(canPanX.value || canPanY.value)) return
  const dx = event.clientX - pointer.lastX
  const dy = event.clientY - pointer.lastY
  if (!dragged && Math.hypot(dx, dy) < 4) return
  dragged = panning.value = true
  cancelClick()
  pan(dx, -dy)
  pointer.lastX = event.clientX
  pointer.lastY = event.clientY
}

function stopDrag(event?: PointerEvent) {
  if (event?.type === 'pointercancel') stopScroll()
  pointer = undefined
  panning.value = false
}

function endSwipe(event: PointerEvent) {
  if (!pointer || event.pointerId !== pointer.id) return
  const x = event.clientX - pointer.x
  const y = event.clientY - pointer.y
  drag(event)
  stopDrag()
  if (Math.max(Math.abs(x), Math.abs(y)) < 8) return
  dragged = true
  cancelClick()
  if (!canPanX.value && Math.abs(x) >= 48 && Math.abs(x) > Math.abs(y) * 1.4) step(x < 0 ? 1 : -1)
}

function zoomAction(direction: Direction | 0) {
  interruptScroll()
  cancelClick()
  if (!ready.value) return
  if (direction === 0) reset()
  else magnify(((direction === 1 ? Math.floor : Math.ceil)(zoom.value / 25) + direction) * 25)
}

let lastWheel = -Infinity
let distance = 0
let turned = false
function wheel(event: WheelEvent) {
  interruptScroll(!event.ctrlKey && !event.metaKey && !event.altKey && !!event.deltaY)
  const factor = event.deltaMode === 1 ? 16 : 1
  const dy = event.deltaY * (event.deltaMode === 2 ? window.innerHeight : factor)
  const dx = event.deltaX * (event.deltaMode === 2 ? window.innerWidth : factor)
  if (event.ctrlKey || event.metaKey) {
    if (!dy || !ready.value) return
    event.preventDefault()
    cancelClick()
    magnify(zoom.value - Math.sign(dy) * Math.min(25, Math.max(1, Math.round(Math.abs(dy) / 4))), event)
    return
  }
  if (event.altKey || seeking.value) return
  const horizontal = Math.abs(dx) > Math.abs(dy) * 1.4
  if (props.switching) {
    if (horizontal) {
      event.preventDefault()
      lastWheel = performance.now()
      turned = true
    }
    return
  }
  if (canPanX.value || (!horizontal && canPanY.value)) {
    event.preventDefault()
    pan(-dx, dy)
    return
  }
  if (!horizontal) return
  event.preventDefault()
  const now = performance.now()
  if (now - lastWheel > 220) {
    distance = 0
    turned = false
  }
  lastWheel = now
  if (turned) return
  distance += dx
  if (Math.abs(distance) < 48) return
  turned = true
  step(distance > 0 ? 1 : -1)
}

type ClickAction = Direction | 'toolbar'
let pendingClick: { timer: number; action: ClickAction } | undefined
let undoClick: (() => void) | undefined

function cancelClick() {
  window.clearTimeout(pendingClick?.timer)
  pendingClick = undefined
  undoClick = undefined
}

function performClick(action: ClickAction) {
  cancelClick()
  if (action === 'toolbar') toggleToolbar()
  else step(action)
}

function clickPage(event: MouseEvent) {
  if (dragged || props.switching || seeking.value) return
  if (event.detail > 1) {
    const restore = undoClick
    cancelClick()
    restore?.()
    return
  }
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
  const timer = window.setTimeout(() => {
    // A slow double click can arrive after we have applied the first click.
    const restore = action === 'toolbar' ? toggleToolbar : savePosition()
    performClick(action)
    undoClick = restore
  }, action !== 'toolbar' && adjacentTitle(action) ? 600 : 300)
  pendingClick = { timer, action }
}

function toggleFullscreen() {
  interruptScroll()
  cancelClick()
  emit('toggleFullscreen')
}

function startStripScroll() {
  if (!stripPress) return
  const { direction } = stripPress
  stripPress.timer = undefined
  scrollContinuously(direction)
}

function beginStripPress(arrow: string, direction: Direction) {
  // Wait for release before committing a tap, so a hold starts without a page-sized jump.
  heldKey = undefined
  stripArrowsDown.add(arrow)
  const timer = window.setTimeout(startStripScroll, 180)
  stripPress = { arrow, direction, timer }
}

function keyup(event: KeyboardEvent) {
  stripArrowsDown.delete(event.key)
  if (event.key !== stripPress?.arrow) return
  const { direction, timer } = stripPress
  stripPress = undefined
  if (timer === undefined) return stopScroll()
  window.clearTimeout(timer)
  step(direction, { vertical: true, repeat: false })
}

function keydown(event: KeyboardEvent) {
  if (event.defaultPrevented || event.isComposing) return
  if (stripArrowsDown.has(event.key)) {
    event.preventDefault()
    return
  }
  if (sheet.value?.handleEditor(event)) {
    if (event.key === 'Escape') event.stopImmediatePropagation()
    return
  }
  const key = shortcut(event)
  if (!key) return
  if (key === 'Esc') {
    interruptScroll()
    cancelClick()
    if (!panel.value && !seeking.value && preview.value === undefined) return
    event.preventDefault()
    event.stopImmediatePropagation()
    if (!event.repeat) {
      if (panel.value) openPanel()
      else cancelSeek()
    }
    return
  }
  if (event.target instanceof HTMLButtonElement && (key === 'Enter' || key === '空格')) {
    if (event.repeat) event.preventDefault()
    return
  }
  if (event.target instanceof HTMLInputElement && ['Home', 'End', '←', '→', '↑', '↓', 'Page Up', 'Page Down'].includes(key)) return
  const action = actions.find(([id]) => prefs.keys[id] === key)?.[0]
  if (!action) return
  const direction = directions.get(action)
  if (direction && (pointer || seeking.value ||
    (event.repeat && (heldKey?.key !== key || heldKey.bookId !== props.bookId)))) {
    event.preventDefault()
    return
  }
  if (panel.value && action !== 'help' && action !== 'settings') {
    if (panel.value !== 'settings' || (!direction && action !== 'first' && action !== 'last')) return
    openPanel()
  }
  event.preventDefault()
  cancelClick()
  if (stripPress) interruptScroll()
  if (direction) {
    const vertical = action === 'scrollUp' || action === 'scrollDown'
    if (strip.value && vertical) {
      if (!props.switching && !event.repeat) beginStripPress(event.key, direction)
      return
    }
    if (!event.repeat) heldKey = { key, bookId: props.bookId }
    step(direction, { vertical, repeat: event.repeat })
    return
  }
  heldKey = undefined
  if (event.repeat && action !== 'zoomIn' && action !== 'zoomOut') return
  switch (action) {
    case 'first': turn(1); break
    case 'last': turn(props.total); break
    case 'prevChapter': chapter('previous'); break
    case 'nextChapter': chapter('next'); break
    case 'zoomOut': zoomAction(-1); break
    case 'zoomIn': zoomAction(1); break
    case 'zoomReset': zoomAction(0); break
    case 'tools': if (!seeking.value) toggleToolbar(); break
    case 'settings':
    case 'help': openPanel(panel.value === action ? undefined : action); break
    case 'fullscreen': toggleFullscreen(); break
  }
}

onMounted(() => {
  scheduleHide()
  window.addEventListener('keydown', keydown, true)
  window.addEventListener('keyup', keyup, true)
  window.addEventListener('blur', blurWindow)
  window.addEventListener('pointerup', endSeek)
  window.addEventListener('pointercancel', endSeek)
})
onUnmounted(() => {
  interruptScroll()
  cancelClick()
  window.clearTimeout(hideTimer)
  window.removeEventListener('keydown', keydown, true)
  window.removeEventListener('keyup', keyup, true)
  window.removeEventListener('blur', blurWindow)
  window.removeEventListener('pointerup', endSeek)
  window.removeEventListener('pointercancel', endSeek)
})
</script>

<template>
  <main aria-label="漫画阅读器" class="reader" :class="{ night: prefs.background === 'night', strip }">
    <div ref="viewport" tabindex="-1" class="canvas" :inert="panel ? true : undefined"
         :class="{ pannable: canPanX || canPanY, panning }"
         @pointerdown="beginSwipe" @pointermove="drag" @pointerup="endSwipe"
         @pointercancel="stopDrag" @lostpointercapture="stopDrag"
         @wheel="wheel" @click="clickPage" @dblclick="!dragged && toggleFullscreen()">
      <div v-for="item in pages" :key="item.src" class="paper" v-show="item.visible" :style="rects.get(item.index)">
        <ReaderImage v-if="item.status !== 'failed'" :url="item.src" :active="item.visible" :page="item.number"
                     :shelf="!!chapters?.current.value.shelf"
                     :decode="item.index <= lastVisible + 1" :visible="item.visible && item.status === 'ready'"
                     @ready="(stillFrame, ratio, imageId) => decoded(item, stillFrame, ratio, imageId)"
                     @loading="item.status = 'loading'" @failed="failed(item, $event)" />
        <div v-if="item.visible && (item.status === 'failed' || item.retrying)" class="issue">
          <svg viewBox="0 0 100 80" aria-hidden="true">
            <path d="M71 13h7a5 5 0 0 1 5 5v48a5 5 0 0 1-5 5H32a5 5 0 0 1-5-5v-2" stroke-opacity=".5"/>
            <path d="M40 62H21a5 5 0 0 1-5-5V13a5 5 0 0 1 5-5h47a5 5 0 0 1 5 5v16M73 44v13a5 5 0 0 1-5 5H54" fill="#21363e"/>
            <circle cx="32" cy="24" r="6" fill="#9dbfbe" stroke="none"/>
            <path d="m16 51 15-14 7 6 15-19 7 8M57 47l4-4 12 10M26 51l7-6"/>
            <path d="m78 28-15 7 3 5-16 3 4 7-13 6 4 5-6 6M82 18l5-6m-1 14 8-2M68 6l1-4" stroke="#85edd3" stroke-width="2.4"/>
          </svg>
          <div role="status">
            <strong>{{ item.retrying ? '正在加载第 ' + item.number + ' 页' : '第 ' + item.number + ' 页加载失败' }}</strong>
            <p>{{ item.retrying ? '可以继续翻页' : item.reason }}</p>
          </div>
          <button class="retry" :aria-disabled="item.retrying || switching" @dblclick.stop
                  @click.stop="!switching && (!dragged || !$event.detail) && retry(item)">
            <ReaderIcon name="retry" />{{ item.retrying ? '重试中' : '重试' }}
          </button>
        </div>
        <p v-else-if="item.visible && item.status === 'loading'" role="status" class="muted">加载中…</p>
      </div>
    </div>
    <header :inert="panel ? true : undefined" :class="{ 'pointer-events-none opacity-0': !toolbarVisible, concealed: panel, top: prefs.progress === 'top' }"
            @mousedown.prevent="releaseToolbarFocus" @focusin="focused = $event.target as HTMLElement; toolbarVisible = true"
            @focusout="focused = undefined; scheduleHide()">
      <div class="bar glass" @mouseenter="hovering = true" @mouseleave="hovering = false; scheduleHide()">
        <span class="source" :title="source">{{ source }}</span>
        <h1 :title="title">{{ title }}</h1>
        <div role="group" aria-label="图片缩放" class="zoom">
          <button class="icon" aria-label="缩小图片" :title="'缩小图片 (' + prefs.keys.zoomOut + ')'"
                  :disabled="!ready || zoom <= 50" @click="zoomAction(-1)"><ReaderIcon name="minus" /></button>
          <button class="ratio" :aria-label="'重置缩放，当前 ' + zoom + '%'" :title="'重置缩放 (' + prefs.keys.zoomReset + ')'"
                  :disabled="!ready" @click="zoomAction(0)">{{ zoom }}%</button>
          <button class="icon" aria-label="放大图片" :title="'放大图片 (' + prefs.keys.zoomIn + ')'"
                  :disabled="!ready || zoom >= 400" @click="zoomAction(1)"><ReaderIcon name="plus" /></button>
        </div>
        <button class="icon" aria-label="快捷键帮助" title="快捷键帮助 (H)" aria-keyshortcuts="H" aria-haspopup="dialog"
                @click="openPanel('help')"><ReaderIcon name="help" /></button>
        <button class="icon" aria-label="阅读设置" :title="'阅读设置 (' + prefs.keys.settings + ')'" aria-haspopup="dialog"
                :aria-expanded="panel === 'settings'" @click="openPanel(panel === 'settings' ? undefined : 'settings')">
          <ReaderIcon name="gear" />
        </button>
        <button class="icon" :title="fullscreenLabel + ' (' + prefs.keys.fullscreen + ')'" :aria-label="fullscreenLabel"
                @click="toggleFullscreen"><ReaderIcon :name="fullscreen ? 'exit' : 'full'" /></button>
      </div>
      <div class="dock glass" @mouseenter="hovering = true" @mouseleave="hovering = false; scheduleHide()">
        <div role="group" aria-label="切换章节" class="chapters">
          <button class="icon" aria-label="上一章" :title="previous ? '上一章 · ' + previous : '已是首章'"
                  :disabled="!previous || switching" @click="chapter('previous')"><ReaderIcon name="prev" /></button>
          <button class="icon" aria-label="下一章" :title="next ? '下一章 · ' + next : '已是末章'"
                  :disabled="!next || switching" @click="chapter('next')"><ReaderIcon name="next" /></button>
        </div>
        <input :key="bookId" type="range" aria-label="阅读进度" :aria-valuetext="'第 ' + shownPage + ' 页，共 ' + total + ' 页'"
               min="1" :max="total" :value="shownPage" :disabled="switching || total <= 1"
               :style="{ '--progress': progress + '%' }" @mousedown.stop @pointerdown="beginSeek"
               @input="preview = ($event.target as HTMLInputElement).valueAsNumber"
               @change="!seeking && turn(($event.target as HTMLInputElement).valueAsNumber)">
        <span v-if="together" aria-live="polite" aria-atomic="true">{{ counter }}</span>
      </div>
    </header>
    <span v-if="!panel && (toolbarVisible ? !together : prefs.pin)" class="badge glass" :aria-hidden="together"
          :aria-live="together ? undefined : 'polite'" :class="{ high: prefs.page === 'top', below: toolbarVisible }">
      {{ counter }}
    </span>
    <div v-if="!panel && (switching || (attempted && switchError) || edgeError || still)" class="notice glass"
         :class="{ 'top-notice': toolbarVisible && prefs.progress === 'bottom' && (switching || switchError || edgeError) }">
      <p v-if="switching" role="status">正在切换漫画…</p>
      <template v-else-if="attempted && switchError">
        <p role="alert">{{ switchError }}</p>
        <button class="retry" @click="chapter(attempted, attemptedFrom)">重试</button>
      </template>
      <template v-else-if="edgeError">
        <p role="alert">{{ edgeError }}</p>
        <button class="retry" @click="retryEdge">重试</button>
      </template>
      <p v-else role="status">动图无法安全播放，仅显示静态首帧</p>
    </div>
    <ReaderPanel v-if="panel" ref="sheet" :prefs="prefs" :mode="mode" @select-mode="selectMode" :strip="strip"
                 :help="panel === 'help'" @close="openPanel()" />
  </main>
</template>

<style scoped>
.reader {
  --mint: #85edd3; --sub: #cbdcdf; --soft: rgb(133 185 195 / .15); --side: 24px;
  position: relative; height: 100vh; overflow: hidden; user-select: none; -webkit-user-select: none;
  color: #f0f7f6; background: black; font-size: 14px; font-weight: 500; font-variant-numeric: tabular-nums;
}
.reader.night { background: #18282d; }
.reader :deep(button) { min-height: 40px; border-radius: 11px; padding: 0 10px; white-space: nowrap; }
.reader :deep(button.icon) { width: 40px; flex-shrink: 0; padding: 0; }
.reader :deep(button:enabled:hover) { box-shadow: inset 0 0 0 44px #ffffff16; }
.reader :deep(button:focus-visible), input:focus-visible { outline-color: var(--mint); }
.canvas, .paper { position: absolute; inset: 0; outline: none; }
.canvas { touch-action: pan-y pinch-zoom; }
.canvas.pannable { cursor: grab; touch-action: none; }
.canvas.panning { cursor: grabbing; }
.paper { pointer-events: none; display: grid; place-items: center; grid-template: 100% / 100%; }
.muted { color: var(--sub); }
.issue {
  height: 100%; width: 100%; max-width: 63vh;
  background: linear-gradient(165deg,#19272d,#111d23 68%,#142329);
  display: flex; flex-direction: column; align-items: center; justify-content: center; text-align: center;
}
.strip .issue { max-width: none; }
.issue > svg {
  width: 92px; height: 74px; margin-bottom: 19px; stroke: #96b7b8; fill: none;
  stroke-linecap: round; stroke-linejoin: round; stroke-width: 1.8;
}
.issue strong { font-size: 18px; font-weight: 600; }
.issue p { margin-top: 5px; color: #bbced1; }
.reader .retry { pointer-events: auto; background: var(--mint); color: #0d302c; font-weight: 600; min-width: 76px; }
.reader .issue .retry { min-width: 118px; min-height: 42px; margin-top: 21px; }
.reader .retry[aria-disabled="true"] { background: #294648; color: var(--mint); cursor: wait; }
header { position: absolute; inset: 0; pointer-events: none; z-index: 1; }
header.concealed { visibility: hidden; }
.glass {
  position: absolute; background: rgb(13 26 32 / .72); border-radius: 15px;
  backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px);
  box-shadow: 0 3px 14px #0002, inset 0 0 0 1px #ffffff17;
}
.bar, .dock { display: flex; align-items: center; inset-inline: var(--side); max-width: 610px; margin: auto; padding: 3px 6px; }
header:not(.opacity-0) .glass { pointer-events: auto; }
.bar { gap: 6px; top: 12px; }
.dock { gap: 15px; bottom: 16px; padding-right: 16px; }
header.top .bar { border-bottom-left-radius: 0; border-bottom-right-radius: 0; }
header.top .dock { top: 58px; bottom: auto; border-top-left-radius: 0; border-top-right-radius: 0; }
h1, .source { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
h1 { flex: 1; font-size: 15px; font-weight: 600; }
.source { padding: 3px 9px; border-radius: 8px; color: var(--mint); background: var(--soft); font-size: 12px; margin-inline: 7px 4px; }
.zoom, .chapters { display: flex; align-items: center; }
.zoom { border-radius: 12px; background: rgb(3 14 18 / .31); margin-inline: 2px 6px; }
.reader .ratio { font-size: 13px; font-weight: 600; color: var(--mint); width: 54px; padding: 0; }
.chapters { gap: 2px; padding-right: 9px; position: relative; }
.chapters:after { content: ""; width: 1px; height: 22px; background: #ffffff30; position: absolute; right: 0; }
.chapters button:enabled:hover { color: var(--mint); background: var(--soft); }
.dock span { color: var(--mint); white-space: nowrap; min-width: 60px; text-align: right; }
input {
  flex: 1; min-width: 0; height: 48px; appearance: none; touch-action: none; cursor: ew-resize;
  background: linear-gradient(to right, var(--mint) var(--progress), #61767a var(--progress)) center / 100% 5px no-repeat;
}
input:disabled { opacity: .45; cursor: default; }
input::-webkit-slider-thumb { appearance: none; width: 18px; height: 18px; border-radius: 50%; background: var(--mint); box-shadow: 0 0 0 4px #76dfcd22; }
input::-moz-range-thumb { width: 18px; height: 18px; border: 0; border-radius: 50%; background: var(--mint); }
.badge { right: var(--side); bottom: 16px; background: rgb(7 16 20 / .64); padding: 4px 11px; font-size: 13px; pointer-events: none; }
.badge.high { top: 16px; bottom: auto; }
.badge.high.below { top: 68px; }
.notice {
  left: 50%; transform: translateX(-50%); bottom: 80px; display: flex; align-items: center; gap: 12px;
  width: max-content; max-width: 90%; padding: 6px 14px; pointer-events: none;
}
.notice.top-notice { top: 68px; bottom: auto; }
@media (max-width: 570px) {
  .reader { --side: 13px; }
  .bar { gap: 2px; }
  .dock { gap: 6px; padding-right: 10px; }
}
@media (max-width: 460px) {
  .bar { flex-wrap: wrap; row-gap: 1px; }
  .zoom { flex: 1 0 100%; order: 5; margin: 0; justify-content: center; }
  header.top .dock { top: 99px; }
  .badge.high.below, .notice.top-notice { top: 110px; }
}
@media (max-height: 460px) {
  .issue > svg { display: none; }
  .reader .issue .retry { margin-top: 10px; }
  .reader:has(header.top:not(.opacity-0)) .issue { padding-top: 96px; }
}
</style>
