import { Call, reader } from './bridge'

export type ChapterTarget = 'previous' | 'previousEnd' | 'next'

export interface Reading {
  id: string
  key?: string
  title: string
  source: string
  total: number
  previous?: string
  next?: string
  shelf?: {
    scope: string
    bookId: string
    pathId: string
    imageId: string
    scan: number
    page: number
    offset: number
    strip: boolean
  }
}

export function openReader(gid: string, seriesID = 0): Promise<void> {
  return Call.ByName(reader + '.OpenReader', gid, seriesID)
}

export async function prepareAdjacent(id: string, direction: -1 | 1): Promise<Reading> {
  return Call.ByName(reader + '.PrepareAdjacent', id, direction)
}

export function currentBook(): Promise<Reading | null> {
  return Call.ByName(reader + '.CurrentBook')
}

export function autoStrip(id: string): Promise<boolean> {
  return Call.ByName(reader + '.AutoStrip', id)
}

export function pageUrl(id: string, page: number): string {
  return '/reader-pages/' + encodeURIComponent(id) + '/' + page
}

export function setChapter(id: string, discard: string[]): Promise<void> {
  return Call.ByName(reader + '.SetChapter', id, discard)
}
