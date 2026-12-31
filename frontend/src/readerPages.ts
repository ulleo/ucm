import { computed, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import type { Chapter, ReaderChapters } from './readerChapters'
import type { Preferences } from './readerPreferences'
import { recordPage } from './shelf/history'

const screensPerSecond = .8

interface Book {
  total: number
  chapters?: ReaderChapters
  switching?: boolean
  bookId?: string
  startAtEnd?: boolean
  pageUrl: (number: number) => string
}

export interface ReaderPage {
  index: number
  number: number
  src: string
  status: 'loading' | 'ready' | 'failed'
  visible: boolean
  reason?: string
  still?: boolean
  imageId?: string
  retrying?: boolean
}

function clamp(value: number, limit: number) {
  return Math.min(limit, Math.max(0, value))
}

interface SeenPage {
  chapter: Chapter
  imageId: string
  number: number
  offset: number
  completed: boolean
}

// A long scroll can move every frame. Save turns immediately and coalesce
// changes within one page, flushing the last position before leaving.
function trackShelfPages(shown: () => SeenPage[]) {
  let timer: number | undefined
  let pending: SeenPage | undefined
  function save(mark: SeenPage, secondary: boolean) {
    recordPage(mark.chapter.shelf!, mark.number, mark.chapter.total, mark.offset, mark.completed, secondary, mark.imageId)
  }
  function flush() {
    window.clearTimeout(timer)
    timer = undefined
    if (pending) save(pending, false)
    pending = undefined
  }
  watch(shown, (marks, previous) => {
    const top = marks[0]
    if (!top) return flush()
    const changed = marks.some((mark, i) => mark.chapter !== previous[i]?.chapter ||
      mark.number !== previous[i].number || mark.completed !== previous[i].completed || mark.imageId !== previous[i].imageId)
    if (changed) {
      flush()
      // Only the chapter under the top edge determines where to resume.
      for (let i = marks.length - 1; i > 0; i--) save(marks[i], true)
      save(top, false)
    } else if (top.offset !== previous[0].offset) {
      pending = top
      timer ??= window.setTimeout(flush, 250)
    }
  }, { flush: 'post' })
  window.addEventListener('pagehide', flush)
  onUnmounted(() => {
    window.removeEventListener('pagehide', flush)
    flush()
  })
}

// Anchor the viewport to a page and a fraction within it. We only need sizes
// for pages we visit, even when jumping directly to the end of a long strip.
export function useReaderPages(book: Book, prefs: Preferences, strip: Ref<boolean>) {
  const series = book.chapters
  const opening = series?.current.value.shelf
  const anchor = ref(opening?.page ?? 1)
  let resumeOffset = opening?.offset ?? 0
  const start = computed(() => series?.current.value.start ?? 1)
  const page = computed(() => anchor.value - start.value + 1)
  const range = computed(() => {
    if (series && strip.value) {
      const chapters = series.loaded.value
      return { first: chapters[0].start, last: chapters.at(-1)!.end }
    }
    return { first: start.value, last: series?.current.value.end ?? book.total }
  })
  const zoom = ref(100)
  const viewport = ref<HTMLElement>()
  const width = ref(window.innerWidth)
  const height = ref(window.innerHeight)
  const ratios = ref(new Map<number, number>())
  const x = ref(0)
  const offset = ref(0)
  let demand: number | undefined
  const edgeError = ref('')
  function releaseDemand() {
    demand = undefined
    edgeError.value = ''
  }
  // A fresh gesture can retry a failed edge or move away from a pending
  // request. Neither case should fall through to a manual chapter change.
  function beginScroll(direction: -1 | 1) {
    if (edgeError.value || (demand !== undefined && (demand - anchor.value) * direction < 0)) releaseDemand()
  }
  let bottomPage: number | undefined
  let stripEdge: 'top' | 'bottom' | undefined
  const pages = ref<ReaderPage[]>([])
  const current = computed(() => pages.value[0])
  const ready = computed(() => current.value?.status === 'ready')
  // A previously seen image may be reloading after eviction. Its known
  // height is enough to continue measuring both sides of a chapter seam.
  const measured = computed(() => ready.value || ratios.value.has(anchor.value))

  function size(n: number) {
    const ratio = ratios.value.get(n)
    if (!ratio) return { w: width.value, h: height.value }
    const fit = strip.value || prefs.sizing === 'wide' ? width.value : Math.min(width.value, height.value / ratio)
    const w = fit * zoom.value / 100
    return { w, h: Math.max(1, w * ratio) }
  }

  const layout = computed(() => {
    const boxes = new Map<number, { width: string; height: string; left: string; top: string }>()
    let y = -offset.value * size(anchor.value).h
    for (let n = anchor.value; n <= range.value.last && y < height.value; n++) {
      const { w, h } = size(n)
      if (!strip.value && h < height.value) y = (height.value - h) / 2
      boxes.set(n, {
        width: w + 'px', height: h + 'px',
        left: ((width.value - w) / 2 + x.value) + 'px', top: y + 'px',
      })
      if (!strip.value) break
      y += h
    }
    return { boxes, gap: strip.value ? Math.max(0, height.value - y) : 0 }
  })
  const rects = computed(() => layout.value.boxes)
  // Pixel-only movement must not rebuild or reschedule the preload window.
  const visible = computed<number[]>(previous => {
    const indices = [...rects.value.keys()]
    return previous?.length === indices.length && previous[0] === indices[0] ? previous : indices
  })
  const canPanX = computed(() => size(anchor.value).w > width.value + 0.1)
  const canPanY = computed(() => strip.value || size(anchor.value).h > height.value + 0.1)

  if (series && opening) trackShelfPages(() => {
    const marks: SeenPage[] = []
    if (book.switching || !ready.value || current.value.index !== anchor.value ||
        series.current.value !== series.at(anchor.value)) return marks
    let bottom = -offset.value * size(anchor.value).h
    for (const item of pages.value) {
      if (!item.visible || item.status !== 'ready') break
      const chapter = series.at(item.index)!
      bottom += size(item.index).h
      let mark = marks.at(-1)
      if (mark?.chapter !== chapter) {
        mark = { chapter, number: item.number, imageId: item.imageId ?? '', completed: false,
          offset: strip.value && item.index === anchor.value ? offset.value : 0 }
        marks.push(mark)
      }
      // A short last image can finish on screen before it ever reaches
      // the top edge. A tall last image finishes only at its bottom.
      if (item.index === chapter.end && (!strip.value || bottom <= height.value + .1)) {
        mark.completed = true
        if (mark.number !== chapter.total) mark.offset = 0
        mark.number = chapter.total
        mark.imageId = item.imageId ?? ''
      }
    }
    return marks
  })

  // Look only as far as the requested step. Short pages and chapters at
  // the end share the same bottom limit for taps, holds and pointer input.
  function room(direction: -1 | 1, distance: number, measure?: (index: number) => void) {
    const n = anchor.value
    const h = size(n).h
    const top = offset.value * h
    let space = direction < 0 ? top : h - height.value - top
    if (strip.value) {
      // A previous gesture may have exposed only the bottom pixel. Its
      // placeholder is now the anchor, so the loop below won't visit it.
      if (series && measure && direction < 0 && stripEdge === 'bottom' && current.value?.status !== 'failed') {
        measure(n)
        return 0
      }
      const { first, last } = range.value
      for (let i = n + direction; i >= first && i <= last && space < distance; i += direction) {
        if (series && ((measure && measured.value) || series.at(i) !== series.current.value) && !ratios.value.has(i) &&
            !pages.value.some(p => p.index === i && p.visible && p.status !== 'loading')) {
          // Keep the preceding page on screen until a fast forward gesture
          // has enough information to align a potentially short final page.
          if (!measure && direction > 0) return Math.max(0, space + height.value - 1)
          if (!measure) return Math.max(0, space + height.value)
          // Expose just the seam so even an animation can start decoding.
          // An unmeasured page on either side may be shorter than the step.
          measure(i)
          return Math.max(0, space + 1)
        }
        space += size(i).h
      }
    }
    return Math.max(0, space)
  }

  function position(left: number, top: number, byKey = false) {
    let n = anchor.value
    if (strip.value) {
      while (top < 0 && n > range.value.first) top += size(--n).h
      // Frame deltas can leave the top a fraction of a pixel short of the next page.
      while (n < range.value.last && top >= size(n).h - 1e-6) top -= size(n++).h
    }
    if (n !== anchor.value) stripEdge = undefined
    if ((byKey || n !== anchor.value) && strip.value && !ratios.value.has(n) && bottomPage !== n) {
      stripEdge ??= n < anchor.value ? 'bottom' : 'top'
    }
    if (n !== anchor.value && series) series.focus(series.at(n)!)
    anchor.value = n
    const { w, h } = size(n)
    const dx = Math.max(0, (w - width.value) / 2)
    x.value = clamp(left + dx, dx * 2) - dx
    offset.value = clamp(top, strip.value && n < range.value.last ? h : Math.max(0, h - height.value)) / h
  }

  function move(dx: number, dy: number, byKey = false) {
    // A short chapter may have been opened directly at its top. Do not
    // pull it down to fill a gap during reversal or when a neighbour decodes.
    if (strip.value && dy > 0) dy = Math.min(dy, room(1, dy))
    const before = [anchor.value, offset.value, x.value]
    position(x.value + dx, offset.value * size(anchor.value).h + dy, byKey)
    // A round trip through the page fraction can leave a subpixel remainder at an edge.
    const moved = anchor.value !== before[0] || Math.abs(offset.value - before[1]) * size(anchor.value).h > .1 ||
      Math.abs(x.value - before[2]) > .1
    if (moved) bottomPage = undefined
    return moved
  }

  let scrollFrame: number | undefined
  let lastScrollTime = 0
  let remaining = 0

  let pointerScroll = false
  function stopScroll(continuePan = false) {
    if (continuePan && pointerScroll) return
    pointerScroll = false
    if (scrollFrame !== undefined) cancelAnimationFrame(scrollFrame)
    scrollFrame = undefined
    remaining = 0
  }

  function scrollContinuously(direction: -1 | 1) {
    beginScroll(direction)
    stopScroll()
    let previous = performance.now()
    function advance(now: number) {
      // Do not catch up with a large jump after a stalled frame.
      const elapsed = clamp(now - previous, 64)
      previous = Math.max(now, previous)
      const distance = height.value * screensPerSecond * elapsed / 1000
      // Measure short pages exactly as for a tap, but never accumulate
      // waiting time or move after the key has been released.
      let waiting = false
      const pixels = Math.min(distance, room(direction, distance, () => { waiting = true }))
      const moved = pixels > 0 && move(0, direction * pixels, true)
      if (!waiting && !moved && distance > .1 && current.value?.status !== 'loading' &&
          (!ready.value || reach(direction) !== 'wait')) {
        scrollFrame = undefined
        return
      }
      scrollFrame = requestAnimationFrame(advance)
    }
    scrollFrame = requestAnimationFrame(advance)
  }

  function scrollStep(direction: -1 | 1, key: { repeat: boolean } | undefined, pastEdge: () => void, input?: number) {
    beginScroll(direction)
    if (pointerScroll) {
      // Coalesce only unconsumed pixels in the same gesture. Reversals
      // start immediately from the displayed position.
      if (input && remaining * direction > 0) {
        remaining += input * direction
        return
      }
      stopScroll()
    }
    const repeat = key?.repeat
    const carry = remaining * direction
    const step = input ?? height.value * .8
    const available = room(direction, step + Math.max(carry, 0))
    // The measured range may end at an unopened chapter. Keep deliberate
    // taps across that seam, but don't queue a tail of OS key repeats.
    if (available <= .1) {
      stopScroll()
      // Reversing before the first frame should brake, not turn the page.
      if (carry < 0) return
      if (reach(direction) !== 'wait') return pastEdge()
    } else if (repeat && carry > 0 && (carry >= available - .1 || carry >= step)) return
    stopScroll()
    pointerScroll = input !== undefined
    const instant = !key || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
    let distance = step + (repeat ? 0 : Math.max(0, carry))
    remaining = direction * distance
    let moved = false
    let measuring: number | undefined
    let start = carry > 0 ? lastScrollTime : performance.now()
    lastScrollTime = start
    function advance(now: number) {
      if (measuring !== undefined) {
        const item = pages.value.find(p => p.index === measuring && p.visible)
        if (item?.status === 'loading') {
          start = lastScrollTime = now
          distance = Math.abs(remaining)
          scrollFrame = requestAnimationFrame(advance)
          return
        }
        measuring = undefined
      }
      lastScrollTime = Math.max(start, now)
      const progress = instant ? 1 : clamp((lastScrollTime - start) / 200, 1)
      const requested = Math.abs(remaining) - distance * (1 - progress) ** 2
      const pixels = Math.min(requested, room(direction, requested, index => { measuring = index }))
      if (pixels > 0) moved = move(0, direction * pixels, true) || moved
      remaining -= direction * pixels
      if (requested - pixels > .001) {
        // Keep the unconsumed input while resolving the layout
        // across the seam, even with speculative fetching turned off.
        if (measuring === undefined && reach(direction) !== 'wait') {
          stopScroll()
          if (!moved && !edgeError.value) pastEdge()
          return
        }
        start = now
        distance = Math.abs(remaining)
      }
      if (Math.abs(remaining) > .001) scrollFrame = requestAnimationFrame(advance)
      else stopScroll()
    }
    if (instant) advance(start)
    else scrollFrame = requestAnimationFrame(advance)
  }

  function pan(dx: number, dy: number) {
    if (!series || !strip.value || !dy) return move(dx, dy)
    if (dx) move(dx, 0)
    scrollStep(dy < 0 ? -1 : 1, undefined, () => {}, Math.abs(dy))
  }

  function magnify(value: number, pointer?: WheelEvent) {
    stopScroll()
    if (!ready.value) return
    bottomPage = undefined
    const next = Math.max(50, Math.min(400, Math.round(value)))
    const scale = next / zoom.value
    const cx = pointer ? pointer.clientX - width.value / 2 : 0
    const cy = pointer ? pointer.clientY : height.value / 2
    const { h } = size(anchor.value)
    const top = !strip.value && h < height.value ? (height.value - h) / 2 : -offset.value * h
    zoom.value = next
    position(cx + (x.value - cx) * scale, (cy - top) * scale - cy)
  }

  function reset() {
    stopScroll()
    resumeOffset = 0
    bottomPage = undefined
    stripEdge = undefined
    zoom.value = 100
    x.value = offset.value = 0
  }
  function jump(number: number, fromBottom = false) {
    releaseDemand()
    const n = start.value + number - 1
    anchor.value = n
    reset()
    if (fromBottom) {
      bottomPage = n
      if (ratios.value.has(n)) position(0, Math.max(0, size(n).h - height.value))
    }
  }
  function savePosition() {
    const id = book.bookId
    const bottom = bottomPage
    const origin = [anchor.value, zoom.value, x.value, offset.value]
    return () => {
      if (id !== book.bookId) return
      if (bottom !== undefined) return jump(bottom - start.value + 1, true)
      ;[anchor.value, zoom.value, x.value, offset.value] = origin
    }
  }
  function resize() {
    stopScroll()
    width.value = viewport.value?.clientWidth || window.innerWidth
    height.value = viewport.value?.clientHeight || window.innerHeight
    move(0, 0)
  }
  onMounted(() => {
    resize()
    window.addEventListener('resize', resize)
  })
  onUnmounted(() => {
    releaseDemand()
    stopScroll()
    window.removeEventListener('resize', resize)
  })

  watch([strip, () => prefs.sizing], () => {
    if (!strip.value) releaseDemand()
    // Auto detection can change the layout before or after the last image decodes.
    if (bottomPage === start.value + book.total - 1) jump(book.total, true)
    else reset()
  })
  watch(() => book.bookId, () => {
    if (series && series.at(anchor.value) === series.current.value) return
    if (!series) {
      ratios.value.clear()
      pages.value = []
    }
    jump(book.startAtEnd ? book.total : 1, book.startAtEnd)
    updatePages()
  })

  function load(index: number, active: boolean): ReaderPage {
    const chapter = series?.at(index)
    const number = chapter ? index - chapter.start + 1 : index
    const src = chapter ? series!.pageUrl(chapter.id, number) : book.pageUrl(number)
    return { index, number, src, status: 'loading', visible: active }
  }

  // With preloading off the first demand for a neighbour can be a gesture
  // against the edge. Keep that chapter until we move away from the edge.
  function reach(direction: -1 | 1) {
    if (!series || !strip.value || edgeError.value || !measured.value) return
    const { first, last } = range.value
    const index = direction < 0 ? first - 1 : last + 1
    const from = series.at(index - direction)!
    if (!(direction < 0 ? from.previous : from.next)) return
    if (demand !== index) {
      demand = index
      series.prepare(from, direction, () => demand === index && !book.switching).catch(error => {
        if (demand !== index || series.at(index - direction) !== from) return
        stopScroll()
        edgeError.value = error instanceof Error ? error.message : '无法打开相邻漫画，请重试。'
      })
    }
    return 'wait'
  }

  function retryEdge() {
    if (demand === undefined) return
    const direction = demand < anchor.value ? -1 : 1
    releaseDemand()
    reach(direction)
  }

  // Keep the first page of the viewport first. Nearest neighbours get a
  // decoded still image. More distant pages and animations retain only bytes.
  function updatePages() {
    const wanted = [...visible.value]
    const last = wanted.at(-1)!
    if (prefs.ahead) {
      wanted.push(last + 1, anchor.value - 1)
      for (let i = 2; i <= prefs.ahead; i++) wanted.push(last + i)
    }
    if (series && !book.switching && series.at(anchor.value) === series.current.value) {
      const first = anchor.value - (prefs.ahead ? 1 : 0)
      const filling = layout.value.gap > 0
      const end = last + Math.max(prefs.ahead, filling ? 1 : 0)
      if (demand !== undefined && (demand < anchor.value - 1 || demand > last + 1)) {
        releaseDemand()
      }
      const low = Math.min(first, demand ?? first)
      const high = Math.max(end, demand ?? end)
      if (series.retain(low, high, ready.value || filling)) {
        for (const n of ratios.value.keys()) if (!series.at(n)) ratios.value.delete(n)
      }
    }
    const next: ReaderPage[] = []
    for (const n of wanted) {
      if (series ? !series.at(n) : n < 1 || n > book.total) continue
      const active = rects.value.has(n)
      let item = pages.value.find(p => p.index === n)
      if (item && !item.visible && active && item.status === 'failed') item = undefined
      if (!item && !active && next[0]?.status !== 'ready') continue
      item ??= load(n, active)
      item.visible = active
      next.push(item)
    }
    pages.value = next
  }
  watch([visible, () => prefs.ahead, ready, () => series?.loaded.value, () => book.switching,
    () => layout.value.gap > 0], updatePages, { immediate: true })

  function decoded(item: ReaderPage, still: boolean, ratio: number, imageId: string) {
    if (ratio > 0 && Number.isFinite(ratio)) ratios.value.set(item.index, ratio)
    item.still = still
    item.imageId = imageId
    item.retrying = false
    item.status = 'ready'
    // Repacking can replace a picture without changing its path or page.
    if (resumeOffset && anchor.value === item.index &&
        (!imageId || imageId !== opening?.imageId || item.index !== opening.page)) resumeOffset = 0
    if (resumeOffset && anchor.value === item.index && strip.value) {
      position(0, resumeOffset * size(item.index).h)
      resumeOffset = 0
    } else if (stripEdge && anchor.value === item.index) {
      // The placeholder was one viewport tall. Keep the seam we crossed
      // at the same pixel when the actual page height becomes known.
      const extra = stripEdge === 'bottom' ? size(item.index).h - height.value : 0
      stripEdge = undefined
      position(x.value, offset.value * height.value + extra, true)
    } else if (bottomPage === item.index && anchor.value === item.index) {
      position(0, Math.max(0, size(item.index).h - height.value))
    } else if (series && item.visible && item.index > anchor.value && layout.value.gap > 0) {
      position(x.value, Math.max(0, offset.value * size(anchor.value).h - layout.value.gap))
    } else move(0, 0)
  }
  function failed(item: ReaderPage, reason: string) {
    item.status = 'failed'
    item.retrying = false
    item.reason = reason
    ratios.value.delete(item.index)
    if (anchor.value === item.index && !strip.value) jump(item.number, bottomPage === item.index)
  }
  function retry(item: ReaderPage) {
    if (item.status !== 'failed') return
    item.retrying = true
    item.status = 'loading'
  }
  return {
    page, pages, current, pan, edgeError, retryEdge, viewport, zoom, ready, rects, visible, canPanX, canPanY,
    scrollStep, scrollContinuously, stopScroll, jump, reset, savePosition, magnify, decoded, failed, retry,
  }
}
