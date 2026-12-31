import { reactive, watch } from 'vue'

export const actions = [
  ['prevPage', '上一页', '←'], ['nextPage', '下一页', '→'],
  ['scrollUp', '上滚／上一页', '↑'], ['scrollDown', '下滚／下一页', '↓'],
  ['first', '首页', 'Home'], ['last', '末页', 'End'],
  ['prevChapter', '上一章', 'Page Up'], ['nextChapter', '下一章', 'Page Down'],
  ['zoomOut', '缩小图片', '-'], ['zoomIn', '放大图片', '+'], ['zoomReset', '重置缩放', '0'],
  ['tools', '显隐工具栏', '空格'], ['settings', '阅读设置', 'S'],
  ['fullscreen', '切换全屏', 'Enter'], ['escape', '返回／关闭', 'Esc'], ['help', '快捷键帮助', 'H'],
] as const
export type Action = typeof actions[number][0]
export type Bindings = Record<Action, string>
export const defaults = Object.fromEntries(actions.map(([id, , key]) => [id, key])) as Bindings
export const directions = new Map<Action, -1 | 1>([
  ['prevPage', -1], ['nextPage', 1], ['scrollUp', -1], ['scrollDown', 1],
])
export const fixed = (id: Action) => directions.has(id) || id === 'escape' || id === 'help'

const aliases = new Map(Object.entries({
  ArrowLeft: '←', ArrowRight: '→', ArrowUp: '↑', ArrowDown: '↓', Escape: 'Esc',
  PageUp: 'Page Up', PageDown: 'Page Down', ' ': '空格',
}))

export function shortcut(event: KeyboardEvent) {
  const key = event.key
  if (!key || event.ctrlKey || event.metaKey || event.altKey || event.isComposing ||
      ['Shift', 'CapsLock', 'Dead', 'Unidentified', 'Tab'].includes(key)) return ''
  if (key === '+' || key === '=') return '+'
  return (event.shiftKey ? 'Shift+' : '') + (aliases.get(key) ?? (key.length === 1 ? key.toUpperCase() : key))
}

export const distances = [0, 1, 3, 5, 8] as const
export type Mode = 'auto' | 'page' | 'strip'
type Position = 'top' | 'bottom'
export interface Preferences {
  background: 'night' | 'black'
  sizing: 'full' | 'wide'
  pin: boolean
  page: Position
  progress: Position
  ahead: typeof distances[number]
  keys: Bindings
}

const session = new Map<string, string>()
function read(name: string) {
  try { return window.localStorage.getItem('ucm-reader-' + name) }
  catch { return session.get(name) }
}
function write(name: string, value: string) {
  session.set(name, value)
  try { window.localStorage.setItem('ucm-reader-' + name, value) } catch { /* Session only. */ }
}

function bindings(): Bindings {
  try {
    const saved = JSON.parse(read('keys') || '{}')
    const result = { ...defaults }
    for (const [id] of actions) {
      const key = saved[id]
      if (!fixed(id) && typeof key === 'string' && key.length > 0 && key.length <= 17) result[id] = key
    }
    // An older binding may occupy an arrow. Restore only conflicting keys,
    // including any that used the default of a just-restored action.
    for (;;) {
      const conflict = actions.find(([id]) => result[id] !== defaults[id] &&
        actions.some(([other]) => other !== id && result[other] === result[id]))
      if (!conflict) return result
      result[conflict[0]] = defaults[conflict[0]]
    }
  } catch { /* A damaged preference must not prevent reading. */ }
  return { ...defaults }
}

export function openingMode(key?: string): Mode {
  const value = key && read('mode-' + key)
  return value === 'strip' || value === 'page' ? value : 'auto'
}

export function saveMode(key: string | undefined, mode: Mode) {
  if (!key) return
  const name = 'mode-' + key
  if (mode !== 'auto') return write(name, mode)
  session.delete(name)
  try { window.localStorage.removeItem('ucm-reader-' + name) } catch { /* Session only. */ }
}

export function usePreferences() {
  const prefs = reactive<Preferences>({
    background: read('background') === 'night' ? 'night' : 'black',
    sizing: read('sizing') === 'wide' ? 'wide' : 'full',
    pin: read('pin-page') !== 'false',
    page: read('page-position') === 'top' ? 'top' : 'bottom',
    progress: read('progress-position') === 'top' ? 'top' : 'bottom',
    ahead: distances.find(n => String(n) === read('ahead')) ?? 3,
    keys: bindings(),
  })
  const names = { pin: 'pin-page', page: 'page-position', progress: 'progress-position' }
  for (const key of ['pin', 'page', 'progress', 'sizing', 'background', 'ahead'] as const) {
    watch(() => prefs[key], value => write(key in names ? names[key as keyof typeof names] : key, String(value)))
  }
  watch(() => prefs.keys, value => write('keys', JSON.stringify(value)))
  return prefs
}
