import { Call } from './bridge'
import { service } from './library'

export interface SourceCandidate {
  gid: string
  source_path: string
  reason: string
  fingerprint: string
}

export interface TaskResult {
  force_color?: boolean
  forced_color_pages?: number
  library_changed?: boolean
  source_webp?: {
    checked: number
    damaged: number
    unverified: number
  }
  webp?: {
    before_bytes: number
    after_bytes: number
    backup_bytes: number
    backup_dir: string
    elapsed_ms: number
    retained_pages: number
    stopped: boolean
  }
  source_id?: string
  source_name?: string
  preview_warnings?: number
  total: number
  success: number
  failed: number
  fetched: number
  skipped: number
  new: number
  updated: number
  removed: number
  stale_packed: number
  restored_packed: number
  verified?: number
  ehv_archives?: number
  local_archives?: number
  moved?: number
  missing?: number
  unverified?: number
  review?: number
  source_conflicts?: number
  source_candidates?: SourceCandidate[]
  errors: string[] | null
  warnings: string[] | null
}

export interface PackProgress {
  all: boolean
  stage: 'checking' | 'writing' | 'syncing' | 'publishing'
  group_size: number
  group_done: number
  next_group_size?: number
  next_group_done?: number
  success: number
  skipped: number
  failed: number
  bytes: number
  elapsed_ms: number
  reported_at_ms?: number
  rate: number
  fraction: number
}

export interface TaskProgress {
  seq?: number
  estimated_end_ms?: number
  stopping?: boolean
  packing?: PackProgress
  task_id: string
  phase: string
  status: 'running' | 'completed' | 'failed'
  current: number
  total: number
  message: string
  result: TaskResult | null
  seen: boolean
}

export const startOrganize = (gids: string[]): Promise<string> => Call.ByName(service + '.StartOrganize', gids)
export const startFetchTags = (gids: string[] | null): Promise<string> => Call.ByName(service + '.StartFetchTags', gids)
export const startBatchPack = (gids: string[]): Promise<string> => Call.ByName(service + '.StartBatchPack', gids)
export const startBatchRepack = (gids: string[], forceColor: boolean): Promise<string> =>
  Call.ByName(service + '.StartBatchRepack', gids, forceColor)
export const startPackAll = (): Promise<string> => Call.ByName(service + '.StartPackAll')
export const startScan = (): Promise<string> => Call.ByName(service + '.StartScan')
export const startTargetScan = (): Promise<string> => Call.ByName(service + '.StartTargetScan')
export const startDeepScan = (): Promise<string> => Call.ByName(service + '.StartDeepScan')
export const startDeepScanWithWebP = (): Promise<string> => Call.ByName(service + '.StartDeepScanWithWebP')
export const confirmSource = (candidate: SourceCandidate): Promise<void> => Call.ByName(service + '.ConfirmSource', candidate)
export const taskProgress = (id: string): Promise<TaskProgress> => Call.ByName(service + '.TaskProgress', id)
export const taskSeen = (id: string): Promise<boolean> => Call.ByName(service + '.TaskSeen', id)
