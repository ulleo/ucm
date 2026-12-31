import { onScopeDispose, shallowReactive, watch } from 'vue'
import type { Card, Member } from './api'

export function chapterNumber(member: Member) {
  if (member.special) return ('特典 ' + member.chapter).trim()
  return member.chapter ? `第 ${member.chapter} 章` : ''
}

interface Visit {
  page: number
  imageId: string
  total: number
  offset: number
  completed: boolean
  scan: number
  order: number
}
type Stop = { member: Member; page: number; offset: number; imageId: string }
const prefix = (scope: string) => 'ucm-shelf:page:' + scope + ':'
const registration = (pathId: string, bookId: string) => pathId + '/' + bookId

function load(raw: string | null): Visit | undefined {
  if (!raw) return
  try {
    const v: Visit = JSON.parse(raw)
    if (v && Number.isSafeInteger(v.order) && Number.isInteger(v.total) && Number.isInteger(v.page)
        && v.page > 0 && v.page <= v.total && v.offset >= 0 && v.offset <= 1) return v
  } catch { /* Do not reuse damaged history. */ }
}

interface Registration { scope: string; bookId: string; pathId: string; scan: number }

// Only the independent reader writes visits. Use an increasing sequence so
// two chapters on the same screen, and even a clock change, have a clear order.
export function recordPage({ scope, bookId, pathId, scan }: Registration, page: number, total: number,
  offset = 0, completed = page === total, secondary = false, imageId = '') {
  if (!scope || !pathId || !bookId || page < 1 || page > total) return
  const key = prefix(scope) + registration(pathId, bookId)
  try {
    const prior = load(localStorage.getItem(key))
    if (secondary && prior && (prior.completed || prior.page > page
      || prior.page === page && prior.offset >= offset && !completed)) return
    const sequence = 'ucm-shelf:sequence'
    const order = Math.max(Date.now(), (Number(localStorage.getItem(sequence)) || 0) + 1)
    localStorage.setItem(sequence, String(order))
    localStorage.setItem(key, JSON.stringify({ page, total, scan, offset, completed, order, imageId }))
  } catch { /* Unavailable WebView storage must never prevent a page turn. */ }
}

export function scanned(scope: string, through: number, removed: { pathId: string; scan: number }[]) {
  if (!removed?.length) return
  const events = new Map(removed.map(r => [r.pathId, r.scan]))
  const start = prefix(scope)
  try {
    for (const key of Object.keys(localStorage)) {
      if (!key.startsWith(start)) continue
      const scan = events.get(key.slice(start.length).split('/')[0])
      if (!scan || scan > through) continue
      const visit = load(localStorage.getItem(key))
      if (visit && visit.scan < scan) {
        localStorage.removeItem(key)
        // The browser sends storage events only to other windows.
        window.dispatchEvent(new StorageEvent('storage', { key }))
      }
    }
  } catch { /* Keep unmatched records. */ }
}

export function readingPlan(card: Card, visits: ReadonlyMap<string, Visit>) {
  const visitFor = (member: Member) => visits.get(registration(member.pathId, member.bookId))
  let recent: Visit | undefined
  let index = -1
  let sum = 0
  card.members.forEach((m, i) => {
    const visit = visitFor(m)
    if (!visit) return
    if (!recent || recent.order < visit.order) { recent = visit; index = i }
    const ratio = visit.completed ? 1 : visit.page < visit.total ? visit.page / visit.total
      : (visit.total - 1 + Math.min(0.999, visit.offset)) / visit.total
    sum += ratio
  })
  const progress = sum / Math.max(1, card.members.length)
  const complete = progress === 1
  const last: Stop | undefined = recent && { member: card.members[index], page: recent.page, offset: recent.offset, imageId: recent.imageId || '' }
  const first = card.members.find(m => m.readable)
  let resume: Stop | null = null
  if (last?.member.readable && !recent?.completed) resume = last
  else {
    const member = complete || !last || last.member.readable && index === card.members.length - 1
      ? first : card.members.slice(index + 1).find(m => m.readable)
    if (member) resume = { member, page: 1, offset: 0, imageId: '' }
  }
  const chapter = last && card.seriesId ? (chapterNumber(last.member) || last.member.title) + ' · ' : ''
  const unpacked = !card.members.some(m => m.status === 'packed')
  const position = !first ? (unpacked ? '未入库' : '暂不可读') : !last ? '未读' : complete ? '已读完' : !resume ? '等待更新'
    : chapter + '第 ' + last.page + ' 页'
  const action = !resume ? position : !last ? '开始阅读' : complete ? '从头阅读' : '继续阅读'
  return { progress, complete, updated: recent?.order ?? 0, last, resume, action, position, visitFor, unpacked }
}

export function useHistory(scope: () => string) {
  const visits = shallowReactive(new Map<string, Visit>())
  function reload() {
    const start = prefix(scope())
    visits.clear()
    if (!scope()) return
    try {
      for (const key of Object.keys(localStorage)) {
        if (!key.startsWith(start)) continue
        const value = load(localStorage.getItem(key))
        if (value) visits.set(key.slice(start.length), value)
      }
    } catch { /* The book remains readable. */ }
  }
  function changed(e: StorageEvent) {
    const start = prefix(scope())
    if (!e.key) return reload()
    if (!e.key.startsWith(start)) return
    const id = e.key.slice(start.length)
    const value = load(e.newValue)
    if (value) visits.set(id, value)
    else visits.delete(id)
  }
  watch(scope, reload, { immediate: true })
  window.addEventListener('storage', changed)
  window.addEventListener('focus', reload)
  onScopeDispose(() => {
    window.removeEventListener('storage', changed)
    window.removeEventListener('focus', reload)
  })
  return (card: Card) => readingPlan(card, visits)
}
