import { computed, ref } from 'vue'
import type { Card, Tag } from './api'

interface Page {
  category: string
  query: string
  tags: Tag[]
  at: number
  limit: number
  order: string
  focus: string
  result?: Card[]
  error?: string
}

interface Selection {
  id: string
  showInfo: boolean
  scrollTop?: number
  book?: Card
  error?: string
}

interface Location {
  page: Page
  selected?: Selection
  chapter: string
  infoTop?: number
}

function page(category = 'latest', query = '', tags: Tag[] = []): Page {
  return { category, query, tags, at: 0, limit: 72, order: '', focus: '' }
}

// The shelf owns its navigation stack. Never leave a WebView history entry
// behind for the organizer or another source. Chapters share one series view.
export function useShelfNavigation(leave: (location: Location) => void) {
  const location = ref<Location>({ page: page(), chapter: '' })
  const past: Location[] = []
  const future: Location[] = []
  const current = computed(() => location.value.page)
  const selected = computed(() => location.value.selected)
  const chapter = computed(() => location.value.chapter)
  const category = computed(() => current.value.category)
  const searching = computed(() => !!current.value.query || !!current.value.tags.length)

  function move(next: Location) {
    leave(location.value)
    // Keep positions and filters, not a full remote catalog for each search.
    if (current.value !== next.page) current.value.result = undefined
    if (selected.value && selected.value !== next.selected) selected.value.book = undefined
    location.value = next
  }

  function visit(next: Location, replace = false) {
    future.length = 0
    if (!replace) past.push(location.value)
    if (past.length > 50) past.shift()
    move(next)
  }

  function categoryView(id = 'latest') {
    visit({ page: page(id), chapter: '' }, !searching.value && !selected.value && category.value === id)
  }

  function apply(query: string, tags: Tag[]) {
    visit({ page: page(category.value, query, tags), chapter: '' })
  }

  function show(card: Card) {
    visit({ page: current.value, selected: { id: card.cardId, showInfo: false }, chapter: '' })
  }

  function showChapter(id: string) {
    visit({ page: current.value, selected: selected.value, chapter: id })
  }

  function travel(forward: boolean, steps = 1) {
    const source = forward ? future : past
    const destination = forward ? past : future
    if (source.length < steps) return
    let target = location.value
    while (steps--) {
      destination.push(target)
      target = source.pop()!
    }
    move(target)
  }

  // Escape and the on-screen return buttons go up a level, skipping sibling
  // searches or groups. The mouse buttons visit every individual location.
  function back() {
    if (selected.value) {
      if (past.length) travel(false)
      else if (chapter.value) location.value.chapter = ''
      else location.value.selected = undefined
      return
    }
    if (!searching.value && category.value === 'latest') return
    for (let i = past.length - 1; i >= 0; i--) {
      const { page, selected } = past[i]
      const results = !!page.query || !!page.tags.length
      if (searching.value ? selected || !results : !selected && !results && page.category === 'latest') {
        return travel(false, past.length - i)
      }
    }
    categoryView()
  }

  return { location, current, selected, category, searching, categoryView, apply, show, showChapter, travel, back }
}
