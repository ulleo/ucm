import { Call, service } from './bridge'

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
