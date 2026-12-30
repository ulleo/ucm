import { Call, remote } from './bridge'

export interface RemoteNetwork {
  id: string
  name: string
  ip: string
  rememberable: boolean
  mode: 'deny' | 'once' | 'remember'
  address: string
  issue: string
}

export interface RemoteState {
  enabled: boolean
  fixedPort: number
  background: boolean
  colorTrayIcon: boolean
  loginStart: boolean
  hasPassword: boolean
  running: boolean
  status: string
  computerName: string
  code: string
  networks: RemoteNetwork[]
  devices: { id: string; name: string; createdAt: string }[]
  apk: { versionName: string; preview: boolean; notes: string } | null
  canCheckUpdate: boolean
  checkingUpdate: boolean
  updateStatus: string
  useViewerProxy: boolean
  viewerTrials: boolean
  trialStatus: string
  bindings: { id: string; database: string; target: string }[]
}

export const remoteState = (): Promise<RemoteState> => Call.ByName(remote + '.State')
export const setEnabled = (enabled: boolean): Promise<RemoteState> => Call.ByName(remote + '.SetEnabled', enabled)
export const setPort = (port: number): Promise<RemoteState> => Call.ByName(remote + '.SetPort', port)
export const setBackground = (background: boolean, loginStart: boolean): Promise<RemoteState> =>
  Call.ByName(remote + '.SetBackground', background, loginStart)
export const setColorTrayIcon = (color: boolean): Promise<RemoteState> => Call.ByName(remote + '.SetColorTrayIcon', color)
export const setPassword = (password: string): Promise<RemoteState> => Call.ByName(remote + '.SetPassword', password)
export const allowNetwork = (id: string, mode: RemoteNetwork['mode']): Promise<RemoteState> => Call.ByName(remote + '.AllowNetwork', id, mode)
export const retry = (): Promise<RemoteState> => Call.ByName(remote + '.Retry')
export const removeDevice = (id: string): Promise<RemoteState> => Call.ByName(remote + '.RemoveDevice', id)
export const checkViewerUpdate = (): Promise<void> => Call.ByName(remote + '.CheckViewerUpdate')
export const setViewerProxy = (enabled: boolean): Promise<RemoteState> => Call.ByName(remote + '.SetViewerProxy', enabled)
export const setViewerTrials = (enabled: boolean): Promise<RemoteState> => Call.ByName(remote + '.SetViewerTrials', enabled)
export const exportAPK = (): Promise<string> => Call.ByName(remote + '.ExportAPK')
export const reuse = (id: string): Promise<RemoteState> => Call.ByName(remote + '.Reuse', id)
