import { Call, dialogs, service } from './bridge'
import type { ListOrder } from './listView'
import type { kinds } from './local'
export { dialogs, service }

interface PackFlags {
  has_warning?: boolean
  kept_original?: boolean
}

export interface Manga extends PackFlags {
  gid: string
  source_kind?: keyof typeof kinds
  source_name?: string
  title: string
  final_title: string
  has_token: boolean
  category: string
  language: string
  status: 'pending' | 'organized' | 'packed' | 'error'
  created_at?: string
  updated_at: string
}

export interface Page {
  writable?: boolean
  warning_count?: number
  original_count?: number
  stats: Record<Manga['status'] | 'total', number>
  name: string
  total: number
  page: number
  page_size: number
  items: Manga[]
}

export function openLibrary(): Promise<Page | null> {
  return Call.ByName(service + '.Open')
}

export function searchManga(page: number, title: string, status: string): Promise<Page> {
  return Call.ByName(service + '.Search', page, title, status)
}

export function searchSource(page: number, keyword: string, status: string, source: string, tag?: TagKey): Promise<Page> {
  return Call.ByName(service + '.SearchSource', page, keyword, status, source, tag ?? null)
}

export function searchSorted(page: number, keyword: string, status: string, source: string, tag: TagKey | undefined, order: ListOrder): Promise<Page> {
  return Call.ByName(service + '.SearchSorted', page, keyword, status, source, tag ?? null, order)
}

export interface RepackCandidate extends PackFlags {
  gid: string
  title: string
  folder: string
  status: Manga['status']
}

export interface RepackSelection {
  label: string
  items: RepackCandidate[]
  checked?: number
}

export function repackCandidates(keyword: string, status: string, source: string, tag: TagKey | undefined, order: ListOrder): Promise<RepackCandidate[]> {
  return Call.ByName(service + '.RepackCandidates', keyword, status, source, tag ?? null, order)
}

export interface Tag {
  id: number
  namespace: string
  name: string
  display_name: string
  origin: string
}

export interface Detail extends Manga {
  pack_warnings?: string[]
  issues?: { kind: 'scan' | 'local' | 'webp' | 'archive' | 'target' | 'pack'; reason: string }[]
  title_japanese: string
  sub_title: string
  target_folder: string
  notes: string
  source_path: string
  suggested_folder?: string
  url?: string
  source_exists: boolean
  packed_path: string
  is_special: boolean
  tags: Tag[]
  series: { id: number; name: string; chapter: string; label?: string }[]
}

export function getDetail(gid: string): Promise<Detail> {
  return Call.ByName(service + '.Detail', gid)
}

export function getCover(gid: string): Promise<string> {
  return Call.ByName(service + '.Cover', gid)
}

export function visitGallery(gid: string): Promise<void> {
  return Call.ByName(dialogs + '.VisitGallery', gid)
}

export interface PackedDir {
  gid: string
  path: string
}

export interface TreeNode extends PackFlags {
  name: string
  packed_dirs?: PackedDir[]
  target_folder?: string
  search_titles?: string[]
  search_tags?: string[]
  status: Manga['status'] | ''
  series_id?: number
  cover_gid?: string
  chapter_order?: number
  gid?: string
  ambiguous?: boolean
  is_special?: boolean
  children?: TreeNode[]
}

export function loadTree(): Promise<TreeNode[]> {
  return Call.ByName(service + '.Tree')
}

export type Editable = Pick<Detail, 'is_special' | 'title' | 'title_japanese' | 'final_title' | 'sub_title' | 'language' | 'category' | 'notes' | 'status'>

export type TagKey = Pick<Tag, 'namespace' | 'name'>

export function searchByTag(page: number, { namespace, name }: TagKey, status: string): Promise<Page> {
  return Call.ByName(service + '.SearchByTag', page, { namespace, name }, status)
}

export interface TagSuggestion extends TagKey {
  display_name: string | null
  usage: number
}

export function tagNamespaces(): Promise<string[]> {
  return Call.ByName(service + '.TagNamespaces')
}

export function searchTags(query: string, namespace: string): Promise<TagSuggestion[]> {
  return Call.ByName(service + '.SearchTags', query, namespace, 20)
}

export interface MangaEdit extends Partial<Editable> {
  tags?: TagKey[]
  original_tags?: TagKey[]
}

export function setTagManual(gid: string, key: TagKey, manual: boolean): Promise<Detail> {
  return Call.ByName(service + '.SetTagManual', gid, key, manual)
}

export interface BatchTagEdit {
  tags: TagKey[]
  replace: boolean
  language: string
  category: string
}

export function batchSetTags(gids: string[], edit: BatchTagEdit): Promise<number> {
  return Call.ByName(service + '.BatchSetTags', gids, edit)
}

export function saveManga(gid: string, edit: MangaEdit): Promise<Detail> {
  return Call.ByName(service + '.SaveManga', gid, edit)
}

interface PackResult {
  path: string
  pages: number
  skipped: string[]
  forced_color_pages?: number
}

export function packManga(gid: string, forceColor = false): Promise<PackResult> {
  return Call.ByName(service + (forceColor ? '.PackForceColor' : '.Pack'), gid)
}

export function organize(gid: string): Promise<void> {
  return Call.ByName(service + '.Organize', gid)
}

export function moveToTag(gid: string, { namespace, name }: TagKey): Promise<void> {
  return Call.ByName(service + '.MoveToTag', gid, { namespace, name })
}

export function moveToFolder(gid: string, folder: string): Promise<void> {
  return Call.ByName(service + '.MoveManga', gid, { target_folder: folder })
}

export interface Removal {
  gid: string
  title: string
  root: string
  path: string
  warning: string
  confirmation: string
  permanent: boolean
  removed: boolean
}

export function prepareRemoval(gid: string): Promise<Removal> {
  return Call.ByName(service + '.PrepareRemoval', gid)
}

export function removeArchive(gid: string, confirmation: string): Promise<Removal> {
  return Call.ByName(service + '.RemoveArchive', gid, confirmation)
}
