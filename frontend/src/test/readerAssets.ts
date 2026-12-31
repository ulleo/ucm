import { vi } from 'vitest'

// jsdom does not implement blob URLs. Keep the page path visible in tests
// and give each animated image instance its own playback address.
export function readerAssets(animated = '', poster = '') {
  let play = 0
  vi.stubGlobal('fetch', vi.fn(async (path: string) => ({
    ok: true,
    headers: new Headers({
      'X-Image-Id': path.slice('/reader-pages/'.length).split('?')[0],
      ...(path === poster ? { 'X-Ucm-First-Frame': '1' } : {}),
    }),
    blob: async () => ({ path, type: path === animated ? 'image/gif' : 'image/jpeg' }),
  })))
  vi.stubGlobal('URL', class extends URL {
    static createObjectURL(blob: Blob & { path: string }) {
      return blob.path === animated ? blob.path + '#' + ++play : blob.path
    }
    static revokeObjectURL = vi.fn()
  })
}
