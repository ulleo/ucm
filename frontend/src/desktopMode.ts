const key = 'ucm-desktop-startup'
export type StartupMode = 'last' | 'organize' | 'shelf'

export function startupMode(): StartupMode {
  try {
    const saved = localStorage.getItem(key)
    if (saved === 'organize' || saved === 'shelf') return saved
  } catch { /* Use the normal startup flow when storage is unavailable. */ }
  return 'last'
}

export function saveStartupMode(mode: StartupMode) {
  localStorage.setItem(key, mode)
}
