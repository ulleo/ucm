import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import ReaderWindow from './ReaderWindow.vue'
import { openReader, type Reading } from './reader'
import { readerAssets } from './test/readerAssets'

const { invoke, events, native } = vi.hoisted(() => ({
  invoke: vi.fn(),
  events: new Map<string, () => void>(),
  native: {
    IsFullscreen: vi.fn(async () => false), UnFullscreen: vi.fn(), ToggleFullscreen: vi.fn(), Close: vi.fn(),
  },
}))
vi.mock('@wailsio/runtime', () => ({
  Window: native,
  Call: { ByName: invoke },
  Events: { On: (name: string, callback: () => void) => {
    events.set(name, callback)
    return () => events.delete(name)
  } },
}))
afterEach(() => vi.unstubAllGlobals())
enableAutoUnmount(afterEach)
beforeEach(() => {
  readerAssets()
  vi.clearAllMocks()
  invoke.mockReset()
})
const book: Reading = { id: 'one', title: '初夏', total: 3, source: '原件' }

it('等待读取和全屏换书失败期间仍可用 Esc 退出，忽略长按和组合键', async () => {
  invoke.mockResolvedValueOnce(book).mockRejectedValueOnce(new Error())
  const view = mount(ReaderWindow)
  const esc = (options: KeyboardEventInit = {}) => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', ...options }))
  esc({ repeat: true })
  esc({ shiftKey: true })
  esc()
  await flushPromises()
  expect(native.Close).toHaveBeenCalledOnce()
  events.get('common:WindowFullscreen')!()
  events.get('ucm:reader-changed')!()
  await flushPromises()
  expect(view.find('[role="alert"]').exists()).toBe(true)
  native.IsFullscreen.mockResolvedValueOnce(true)
  esc()
  await flushPromises()
  expect(native.UnFullscreen).toHaveBeenCalledOnce()
  view.unmount()
  esc()
  await flushPromises()
  expect(native.Close).toHaveBeenCalledOnce()
})

it('主窗口传漫画编号与可选系列，重用窗口时忽略上一本的迟到响应，换书回到第一页', async () => {
  await openReader('ehv:1')
  expect(invoke).toHaveBeenCalledWith('main.Reader.OpenReader', 'ehv:1', 0)
  await openReader('ehv:1', 42)
  expect(invoke).toHaveBeenCalledWith('main.Reader.OpenReader', 'ehv:1', 42)
  let finish!: (value: Reading) => void
  invoke.mockReturnValueOnce(new Promise<Reading>(resolve => { finish = resolve })).mockResolvedValueOnce(book)
  const view = mount(ReaderWindow)
  expect(invoke).toHaveBeenLastCalledWith('main.Reader.CurrentBook')
  events.get('ucm:reader-changed')!()
  await flushPromises()
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
  finish({ ...book, id: 'old', title: '旧书' })
  await flushPromises()
  expect(view.get('h1').text()).toBe('初夏')
  expect(view.get('img').attributes('src')).toBe('/reader-pages/one/2')
  invoke.mockResolvedValueOnce({ ...book, id: 'two', title: '初秋' })
  events.get('ucm:reader-changed')!()
  await flushPromises()
  expect(view.get('h1').text()).toBe('初秋')
  expect(view.get('img').attributes('src')).toBe('/reader-pages/two/1')
  view.unmount()
  expect(events.size).toBe(0)
})

it('阅读设置和坏页操作保留按钮的回车激活，长按不会重复触发', async () => {
  invoke.mockResolvedValueOnce(book)
  const view = mount(ReaderWindow, { attachTo: document.body })
  await flushPromises()
  await view.get('img').trigger('error')
  for (const label of ['阅读设置', '重试', '跳过此页']) {
    const button = view.findAll('button').find(b => b.text() === label)!.element
    button.focus()
    const enter = (repeat: boolean) => button.dispatchEvent(new KeyboardEvent('keydown', {
      key: 'Enter', bubbles: true, cancelable: true, repeat,
    }))
    expect(enter(false)).toBe(true)
    expect(enter(true)).toBe(false)
  }
  expect(native.ToggleFullscreen).not.toHaveBeenCalled()
})

it('回车切换原生全屏，焦点停在全屏按钮时不重复点击，忽略长按和组合键', async () => {
  invoke.mockResolvedValueOnce(book)
  const view = mount(ReaderWindow, { attachTo: document.body })
  await flushPromises()
  const fullscreen = view.get<HTMLButtonElement>('[aria-label="全屏"]').element
  fullscreen.focus()
  const enter = (options: KeyboardEventInit = {}) => fullscreen.dispatchEvent(new KeyboardEvent('keydown', {
    key: 'Enter', bubbles: true, cancelable: true, ...options,
  }))
  expect(enter()).toBe(true)
  expect(native.ToggleFullscreen).not.toHaveBeenCalled()
  fullscreen.click()
  expect(enter({ repeat: true })).toBe(false)
  enter({ metaKey: true })
  enter({ isComposing: true })
  expect(native.ToggleFullscreen).toHaveBeenCalledOnce()
  events.get('common:WindowFullscreen')!()
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
  await flushPromises()
  expect(native.ToggleFullscreen).toHaveBeenCalledTimes(2)
  expect(native.Close).not.toHaveBeenCalled()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/one/1')
})

it('向前向后切章都从首页开始，保留全屏和已收起的工具栏', async () => {
  const first = { ...book, next: '初秋' }
  const second = { ...book, id: 'two', title: '初秋', previous: '初夏' }
  invoke.mockResolvedValueOnce(first).mockResolvedValueOnce(second)
    .mockResolvedValueOnce({ ...first, id: 'back' })
  const view = mount(ReaderWindow)
  await flushPromises()
  events.get('common:WindowFullscreen')!()
  window.dispatchEvent(new Event('blur'))
  await flushPromises()
  expect(view.get('header').classes()).toEqual(expect.arrayContaining(['opacity-0', 'pointer-events-none']))
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'End' }))
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
  await flushPromises()
  expect(invoke).toHaveBeenLastCalledWith('main.Reader.Adjacent', 'one', 1)
  expect(view.get('img').attributes('src')).toBe('/reader-pages/two/1')
  expect(view.get('header').classes()).toEqual(expect.arrayContaining(['opacity-0', 'pointer-events-none']))
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', repeat: true }))
  await flushPromises()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/two/1')
  window.dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowRight' }))
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
  await flushPromises()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/two/2')
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home' }))
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft' }))
  await flushPromises()
  expect(invoke).toHaveBeenLastCalledWith('main.Reader.Adjacent', 'two', -1)
  expect(view.get('img').attributes('src')).toBe('/reader-pages/back/1')
  expect(view.get('header').classes()).toEqual(expect.arrayContaining(['opacity-0', 'pointer-events-none']))
  expect(view.find('[aria-label="退出全屏"]').exists()).toBe(true)
  expect(native.ToggleFullscreen).not.toHaveBeenCalled()
})

it('触控板横划跨册后，余下的滚动惯性不会跳过新书首页', async () => {
  invoke.mockResolvedValueOnce({ ...book, total: 1, next: '初秋' })
    .mockResolvedValueOnce({ ...book, id: 'two', previous: '初夏' })
  const view = mount(ReaderWindow)
  await flushPromises()
  const swipe = () => view.get('main > div').element.dispatchEvent(new WheelEvent('wheel', { deltaX: 120 }))
  swipe()
  await flushPromises()
  expect(invoke).toHaveBeenLastCalledWith('main.Reader.Adjacent', 'one', 1)
  swipe()
  swipe()
  await flushPromises()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/two/1')
  expect(view.get<HTMLInputElement>('input[type="range"]').element.value).toBe('1')
  expect(invoke).toHaveBeenCalledTimes(2)
})

it('跨册失败保留原页，重试时主窗口另开作品优先于迟到的换册结果', async () => {
  let finish!: (value: Reading) => void
  invoke.mockResolvedValueOnce({ ...book, total: 1, next: '初秋' })
    .mockRejectedValueOnce(new Error('无法读取原件'))
    .mockReturnValueOnce(new Promise<Reading>(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ ...book, id: 'other' })
  const view = mount(ReaderWindow)
  await flushPromises()
  const next = () => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
  next()
  await flushPromises()
  expect(view.text()).toContain('无法读取原件')
  expect(view.get('img').attributes('src')).toBe('/reader-pages/one/1')
  next()
  next()
  expect(invoke).toHaveBeenCalledTimes(3)
  events.get('ucm:reader-changed')!()
  await flushPromises()
  finish({ ...book, id: 'late' })
  await flushPromises()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/other/1')
  expect(view.text()).not.toContain('无法读取原件')
})

it('Esc 先收起阅读设置，继续翻页时也能收起设置', async () => {
  invoke.mockResolvedValueOnce(book)
  const view = mount(ReaderWindow)
  await flushPromises()
  const settings = view.get('[aria-label="阅读设置"]')
  await settings.trigger('click')
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
  await flushPromises()
  expect(settings.attributes('aria-expanded')).toBe('false')
  expect(native.UnFullscreen).not.toHaveBeenCalled()
  expect(native.Close).not.toHaveBeenCalled()
  await settings.trigger('click')
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
  await flushPromises()
  expect(settings.attributes('aria-expanded')).toBe('false')
  expect(view.get('img').attributes('src')).toBe('/reader-pages/one/2')
})

it('加载失败可重试，用原生窗口全屏，Esc 先退出全屏再关闭阅读器', async () => {
  invoke.mockRejectedValueOnce(new Error()).mockResolvedValueOnce(book)
  const view = mount(ReaderWindow)
  await flushPromises()
  await view.get('button').trigger('click')
  await flushPromises()
  await view.get('[aria-label="全屏"]').trigger('click')
  expect(native.ToggleFullscreen).toHaveBeenCalledOnce()
  native.IsFullscreen.mockResolvedValueOnce(true)
  events.get('common:WindowFullscreen')!()
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  await flushPromises()
  expect(view.find('[aria-label="退出全屏"]').exists()).toBe(true)
  expect(native.UnFullscreen).toHaveBeenCalledOnce()
  expect(native.Close).not.toHaveBeenCalled()
  events.get('common:WindowUnFullscreen')!()
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  await flushPromises()
  expect(native.Close).toHaveBeenCalledOnce()
})
