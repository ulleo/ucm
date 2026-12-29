import { Call, service } from './bridge'
import type { BatchTagEdit } from './library'

export interface LocalSource {
  id: string
  name: string
  root: string
  disabled: boolean
  rules: Rule[] | null
  ignored: { path: string; hash: string }[] | null
}

export interface Rule {
  path: string
  mode: string
  artist: string
  group: string
  language: string
  folder: string
  series: string
  children: string
  merge: boolean
}

export const localSources = (): Promise<LocalSource[]> => Call.ByName(service + '.LocalSources')
export const saveLocalSource = (source: LocalSource): Promise<LocalSource> => Call.ByName(service + '.SaveLocalSource', source)

export interface LocalRemoval {
  token: string
  keep: number
  remove: number
}

export const previewLocalRemoval = (id: string): Promise<LocalRemoval> => Call.ByName(service + '.PreviewLocalRemoval', id)
export const removeLocalSource = (id: string, token: string): Promise<void> => Call.ByName(service + '.RemoveLocalSource', id, token)

export type Metadata = Record<'title' | 'language' | 'category' | 'series' | 'number' | 'volume' | 'folder' | 'url' | 'notes', string> & {
  tags: { namespace: string; name: string }[] | null
}

export const kinds = { dir: '图片目录', merge: '合并目录', zip: 'ZIP' }

export interface LocalCandidate {
  item: {
    path: string
    kind: keyof typeof kinds
    pages: number
    mixed: boolean
    metadata: Metadata
    warnings: string[] | null
  }
  state: 'new' | 'changed' | 'duplicate' | 'same' | 'moved' | 'reconnect' | 'missing'
  gid: string
  matches: string[] | null
  current: Metadata | null
  number_rank?: number
  volume_rank?: number
}

export interface LocalPreviewRef {
  task: string
  source: string
}

export interface LocalPreview {
  source: LocalSource
  token: string
  items: LocalCandidate[]
  warnings: string[] | null
}

export interface LocalChoice {
  path: string
  action: 'import' | 'ignore' | 'replace' | 'move' | 'reconnect' | 'cleanup' | 'reapply'
  gid: string
  metadata?: Metadata
  batch?: BatchTagEdit[]
}

export const startLocalPreview = (id: string): Promise<string> => Call.ByName(service + '.StartLocalPreview', id)
export const pendingLocalPreview = (): Promise<LocalPreviewRef | null> => Call.ByName(service + '.PendingLocalPreview')
export const localPreviewResult = (task: string): Promise<LocalPreview> => Call.ByName(service + '.LocalPreviewResult', task)
export const startLocalApply = (id: string, token: string, choices: LocalChoice[]): Promise<string> =>
  Call.ByName(service + '.StartLocalApply', id, token, choices)
