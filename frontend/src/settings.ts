import { Call } from './bridge'
import { dialogs, service, type Page } from './library'

export interface Paths {
  database: string
  ehviewer_download: string
  ehviewer_database: string
  kavita_library: string
  translations: string
  disable_webp?: boolean
}

export interface NetworkSettings {
  cookie: string
  proxy: string
  delay: number
}

export interface Setup extends Partial<NetworkSettings> {
  mode: 'create' | 'import' | 'open' | 'save'
  expected_ehviewer_database?: string
  ehviewer_rollback_key?: string
  legacy_config: string
  legacy_database: string
  paths: Paths
}

export interface TagSyncResult {
  total: number
  imported: number
  updated: number
  errors: string[]
}

export const resume = (): Promise<Page | null> => Call.ByName(service + '.Resume')
export const currentPaths = (): Promise<Paths> => Call.ByName(service + '.Settings')
export const ehHistory = (): Promise<{ key: string; pending: boolean; previous: string }> => Call.ByName(service + '.EHHistory')
export const retryEHHistory = (key: string): Promise<void> => Call.ByName(service + '.RetryEHHistory', key)
export const currentNetwork = (): Promise<NetworkSettings> => Call.ByName(service + '.NetworkSettings')
export const syncTags = (): Promise<TagSyncResult> => Call.ByName(service + '.SyncTags')
export const configure = (setup: Setup): Promise<Page & { library_changed?: boolean }> => Call.ByName(service + '.Configure', setup)
export const preview = (path: string): Promise<Setup> => Call.ByName(service + '.Preview', path)
export const selectPath = (kind: string): Promise<string> => Call.ByName(dialogs + '.Select', kind)
export const reveal = (path: string): Promise<void> => Call.ByName(dialogs + '.Reveal', path)
export const appVersion = (): Promise<string> => Call.ByName(dialogs + '.AppVersion')
export const revealLogs = (): Promise<void> => Call.ByName(dialogs + '.RevealLogs')
export const revealPacked = (gid: string): Promise<void> => Call.ByName(dialogs + '.RevealPacked', gid)
export const revealPackedGroup = (gid: string): Promise<void> => Call.ByName(dialogs + '.RevealPackedGroup', gid)

export interface BackupPreview {
  paths: Paths
  total: number
  delay: number
  fingerprint: string
  has_cookie?: boolean
  current?: { total: number; fingerprint: string; backup_dir: string }
}

export const exportBackup = (directory: string): Promise<string> => Call.ByName(service + '.ExportBackup', directory)
export const exportBackupWithCookie = (directory: string, password: string): Promise<string> =>
  Call.ByName(service + '.ExportBackupWithCookie', directory, password)
export const previewBackup = (path: string): Promise<BackupPreview> => Call.ByName(service + '.PreviewBackup', path)
export const importBackup = (path: string, fingerprint: string, paths: Paths): Promise<Page> =>
  Call.ByName(service + '.ImportBackup', path, fingerprint, paths)
export const overwriteBackup = (path: string, fingerprint: string, currentFingerprint: string, paths: Paths): Promise<Page> =>
  Call.ByName(service + '.OverwriteBackup', path, fingerprint, currentFingerprint, paths)
export const restoreBackupWithCookie = (path: string, fingerprint: string, currentFingerprint: string, paths: Paths, password: string): Promise<Page> =>
  Call.ByName(service + '.RestoreBackupWithCookie', path, fingerprint, currentFingerprint, paths, password)
export const importTranslations = (path: string): Promise<TagSyncResult> => Call.ByName(service + '.ImportTranslations', path)
