import { Call, desktopShelf, reader } from '../bridge'
import { scanned } from './history'

export interface Tag { namespace: string; name: string; nameHash?: string; displayName: string; icon?: string }
export interface Group { groupId: string; name: string; kind: string; tag?: Tag }
export interface Member {
  bookId: string
  pathId: string
  title: string
  chapter: string
  status: string
  reason: string
  special: boolean
  readable: boolean
  pageCount?: number
  subtitle?: string
  group?: string
  language?: string
  category?: string
  notes?: string
  cover?: string
  tags?: string[]
  authors?: string[]
  series?: string[]
  tagDetails?: Tag[]
  tagGroups?: { namespace: string; indexes: number[] }[]
}
export interface Card {
  cardId: string
  seriesId: string
  title: string
  cover: string
  groupIds: string[]
  members: Member[]
}
export interface Catalog { groups: Group[]; cards: Card[]; scope: string; epoch: string }

interface Batch {
  groups: Group[]
  cards: Card[]
  cursor: string
  library: { workspaceId: string; targetId: string; epoch: string }
  snapshotId: string
  scan: number
  removed: { pathId: string; scan: number }[]
}
export interface Host {
  id: string
  name: string
  code: string
  address: string
  primaryAddress: string
  backupAddress: string
  issue?: string
}
export interface Connection { key: string; host: Host }

function invoke<T>(method: string, ...args: unknown[]): Promise<T> {
  return Call.ByName(desktopShelf + '.' + method, ...args)
}
export const startup = () => invoke<{ existing: boolean; host: Host }>('Startup')
export const local = () => invoke<string>('Local')
export const reconnect = () => invoke<Connection>('Reconnect')
export const discover = () => invoke<string[]>('Discover')
export const probe = (address: string) => invoke<Host>('Probe', address)
export const pair = (host: Host, password: string) => invoke<Connection>('Pair', host.address, host.code, password)
export const switchAddress = (address: string, backup: boolean) => invoke<Connection>('SwitchAddress', address, backup)
export const forget = () => invoke<void>('Forget')

export async function catalog(key: string, epoch = '', query = '', tags: Tag[] = []): Promise<Catalog> {
  const first = await invoke<Batch>('Query', key, 'catalog', {
    epoch, query, tags: tags.map(({ namespace, name, nameHash }) => ({ namespace, name, nameHash })),
  })
  const library = first.library
  const cards = first.cards ?? []
  const seen = new Set<string>()
  let cursor = first.cursor
  while (cursor) {
    if (seen.has(cursor)) throw new Error('书目分页重复，请刷新书架。')
    seen.add(cursor)
    const next = await invoke<Batch>('Query', key, 'catalog', { epoch: library.epoch, cursor })
    if (first.snapshotId !== next.snapshotId || next.library.epoch !== library.epoch) {
      throw new Error('书库已切换，请刷新书架。')
    }
    cards.push(...next.cards)
    cursor = next.cursor
  }
  // Drop the ephemeral request handle. Both addresses of a computer share
  // its verified identity. A different workspace or target starts a new shelf.
  const scope = JSON.stringify([key.slice(0, key.lastIndexOf(':')), library.workspaceId, library.targetId])
  if (!query && !tags.length) scanned(scope, first.scan, first.removed)
  for (const card of cards) card.groupIds ??= []
  return { scope, epoch: library.epoch, groups: first.groups ?? [], cards }
}

export async function detail(key: string, epoch: string, cardId: string, operation: 'counts' | 'metadata' | 'index' = 'metadata'): Promise<Card> {
  const { card } = await invoke<{ card: Card }>('Query', key, 'detail', {
    epoch, cardId, operation,
  })
  card.groupIds ??= []
  return card
}
export async function suggest(key: string, epoch: string, query: string): Promise<Tag[]> {
  const result = await invoke<{ tags: Tag[] }>('Query', key, 'tags', { epoch, query })
  return result.tags ?? []
}
export function coverUrl(key: string, epoch: string, cover: string) {
  return '/shelf-cover?' + new URLSearchParams({ source: key, epoch, cover })
}
export function readBook(key: string, shelf: Catalog, card: Card, member: Member, page = 1, offset = 0, imageId = ''): Promise<void> {
  return Call.ByName(reader + '.OpenShelfReader', {
    key, epoch: shelf.epoch, scope: shelf.scope, seriesId: card.seriesId,
    bookId: member.bookId, pathId: member.pathId, page, offset, imageId,
  })
}
