import { vi } from 'vitest'

export function shelfStorage() {
  vi.stubGlobal('localStorage', Object.create({
    setItem(this: Record<string, string>, key: string, value: string) { this[key] = value },
    getItem(this: Record<string, string>, key: string) { return this[key] ?? null },
    removeItem(this: Record<string, string>, key: string) { delete this[key] },
  }))
}
