import { Call, service } from './bridge'

export interface WebPItem {
  gid: string
  title: string
  path: string
  bytes: number
  status: 'ready' | 'skip' | 'error'
  backup: boolean
  problem: string
}

export interface WebPInventory {
  items: WebPItem[]
  backup_dir: string
}

export const startWebPInventory = (): Promise<string> => Call.ByName(service + '.StartWebPInventory')
export const webPInventory = (id: string): Promise<WebPInventory> => Call.ByName(service + '.WebPInventoryResult', id)
export const startWebPTrial = (id: string, gids: string[]): Promise<string> => Call.ByName(service + '.StartWebPTrial', id, gids)
export const startWebPConversion = (id: string, gids: string[], backupDir: string): Promise<string> =>
  Call.ByName(service + '.StartWebPConversion', id, gids, backupDir)
export const stopWebPTask = (id: string): Promise<boolean> => Call.ByName(service + '.StopWebPTask', id)
export const startWebPRestore = (path: string): Promise<string> => Call.ByName(service + '.StartWebPRestore', path)

export function size(bytes: number) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let i = 0
  while (bytes >= 1000 && i < units.length - 1) { bytes /= 1000; i++ }
  return Number(bytes.toFixed(2)) + ' ' + units[i]
}

export function sizeChange(before: number, after: number) {
  if (after === before) return '不变'
  const ratio = Math.abs(after - before) / before * 100
  return (after > before ? '增加 ' : '减少 ') + (ratio < 0.01 ? '不到 0.01' : Number(ratio.toFixed(2))) + '%'
}
