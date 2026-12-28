import { Call, reader } from './bridge'

export interface Reading {
  id: string
  title: string
  source: string
  total: number
  previous?: string
  next?: string
}

export function openReader(gid: string, seriesID = 0): Promise<void> {
  return Call.ByName(reader + '.OpenReader', gid, seriesID)
}

export function adjacentBook(id: string, direction: -1 | 1): Promise<Reading> {
  return Call.ByName(reader + '.Adjacent', id, direction)
}

export function currentBook(): Promise<Reading | null> {
  return Call.ByName(reader + '.CurrentBook')
}

export function pageUrl(id: string, page: number): string {
  return '/reader-pages/' + encodeURIComponent(id) + '/' + page
}
