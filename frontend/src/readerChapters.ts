import { shallowRef } from 'vue'
import { pageUrl, prepareAdjacent, setChapter, type Reading } from './reader'

type Direction = -1 | 1
export interface Chapter extends Reading {
  start: number
  end: number
}

function chapter(book: Reading, start: number): Chapter {
  return { ...book, start, end: start + book.total - 1 }
}

// Keep a contiguous run of chapters. Coordinates are relative to the opening
// book, so adding a previous chapter never shifts a page already on screen.
export function readerChapters(book: Reading) {
  const current = shallowRef(chapter(book, 1))
  const loaded = shallowRef([current.value])
  const pending = new Map<number, { from: Chapter; promise: Promise<Chapter>; speculative: boolean }>()
  const failures = new Set<number>()
  let committing: Promise<void> | undefined
  let focused = book.id

  function at(index: number) {
    return loaded.value.find(item => index >= item.start && index <= item.end)
  }

  function focus(item: Chapter) {
    current.value = item
  }

  // Serialize focus and disposal, but never make the scroll animation or an
  // unrelated foreground open wait for speculative I/O.
  function commit(discard: string[]) {
    const id = current.value.id
    if (focused === id && !discard.length) return
    focused = id
    const done = (committing ?? Promise.resolve()).then(() => setChapter(id, discard))
      .catch(() => { /* A new cover or library invalidates the entire window. */ })
    committing = done
    done.then(() => { if (committing === done) committing = undefined })
  }

  function prepare(from: Chapter, direction: Direction, demanded?: () => boolean): Promise<Chapter> {
    const index = direction < 0 ? from.start - 1 : from.end + 1
    const existing = at(index)
    if (existing) return Promise.resolve(existing)
    const request = pending.get(index)
    // Reopening the same position creates a new source session.
    if (request?.from === from) {
      if (!request.speculative || !demanded) return request.promise
      // A foreground gesture joined a pending prefetch. Share a success,
      // but only a foreground attempt can report the chapter as unavailable.
      return request.promise.catch(error => {
        if (!demanded() || !loaded.value.includes(from)) throw error
        return prepare(from, direction, demanded)
      })
    }
    const open = async () => {
      try {
        if (committing) await committing
        const result = await prepareAdjacent(from.id, direction)
        if (!loaded.value.includes(from)) {
          // A replacement request may be adopting the same backend chapter.
          const replacement = pending.get(index)?.from
          if ((!replacement || replacement === from) && !loaded.value.some(item => item.id === result.id)) commit([result.id])
          throw new Error('当前漫画已变化，请重新打开。')
        }
        failures.delete(index)
        const next = chapter(result, direction < 0 ? from.start - result.total : index)
        loaded.value = direction < 0 ? [next, ...loaded.value] : [...loaded.value, next]
        return next
      } catch (error) {
        if (loaded.value.includes(from)) failures.add(index)
        throw error
      } finally {
        if (pending.get(index)?.from === from) pending.delete(index)
      }
    }
    const promise = open()
    pending.set(index, { from, promise, speculative: !demanded })
    return promise
  }

  function retain(first: number, last: number, preload: boolean) {
    const kept = loaded.value.filter(item => item.end >= first && item.start <= last)
    const discard = loaded.value.filter(item => !kept.includes(item)).map(item => item.id)
    if (discard.length) loaded.value = kept
    commit(discard)
    for (const index of failures) if (index < first || index > last) failures.delete(index)
    if (!preload) return discard.length > 0
    const start = kept[0]
    const end = kept.at(-1)!
    if (end.next && end.end < last && !failures.has(end.end + 1)) prepare(end, 1).catch(() => {})
    if (start.previous && start.start > first && !failures.has(start.start - 1)) prepare(start, -1).catch(() => {})
    return discard.length > 0
  }

  return { session: book.id, current, loaded, pageUrl, at, focus, retain, prepare }
}

export type ReaderChapters = ReturnType<typeof readerChapters>
