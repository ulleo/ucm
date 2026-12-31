import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import ReaderWindow from './ReaderWindow.vue'
import { openReader, type Reading } from './reader'
import { readerAssets } from './test/readerAssets'
import * as history from './shelf/history'

const { invoke, events, native } = vi.hoisted(() => ({
  invoke: vi.fn(),
  events: new Map<string, (event?: { data: string }) => void>(),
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
afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})
enableAutoUnmount(afterEach)
beforeEach(() => {
  readerAssets()
  const saved = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => saved.get(key) ?? null, setItem: saved.set.bind(saved), removeItem: saved.delete.bind(saved),
  })
  vi.clearAllMocks()
  invoke.mockReset()
})
const book: Reading = { id: 'one', title: '初夏', total: 3, source: '原件' }

async function selectMode(view: VueWrapper, mode: string) {
  await view.get('[aria-label="阅读设置"]').trigger('click')
  await view.findAll('[aria-label="阅读模式"] button').find(button => button.text() === mode)!.trigger('click')
  await view.get('[aria-label="关闭设置"]').trigger('click')
}

async function decode(view: VueWrapper, path: string, screens: number) {
  await flushPromises()
  const img = view.get('img')
  expect(img.attributes('src')).toBe('/reader-pages/' + path)
  Object.defineProperties(img.element, {
    naturalWidth: { value: window.innerWidth },
    naturalHeight: { value: window.innerHeight * screens },
  })
  await img.trigger('load')
}

function offset(view: VueWrapper) {
  return -parseFloat(view.get<HTMLElement>('.paper').element.style.top) / window.innerHeight
}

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
  expect(view.text()).not.toContain('跳过此页')
  for (const selector of ['[aria-label="阅读设置"]', '.issue .retry']) {
    const button = view.get<HTMLButtonElement>(selector).element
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

it('翻页进入下一章首页、回到上一章末页，保留全屏和已收起的工具栏', async () => {
  const first = { ...book, next: '初秋' }
  const second = { ...book, id: 'two', title: '初秋', previous: '初夏' }
  invoke.mockResolvedValueOnce(first).mockResolvedValueOnce(second)
    .mockResolvedValueOnce(undefined).mockResolvedValueOnce(undefined).mockResolvedValueOnce({ ...first, id: 'back' })
  const view = mount(ReaderWindow)
  await flushPromises()
  events.get('common:WindowFullscreen')!()
  window.dispatchEvent(new Event('blur'))
  await flushPromises()
  expect(view.get('header').classes()).toEqual(expect.arrayContaining(['opacity-0', 'pointer-events-none']))
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'End' }))
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith('main.Reader.PrepareAdjacent', 'one', 1)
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
  expect(invoke).toHaveBeenCalledWith('main.Reader.PrepareAdjacent', 'two', -1)
  expect(view.get('img').attributes('src')).toBe('/reader-pages/back/3')
  expect(view.get('header').classes()).toEqual(expect.arrayContaining(['opacity-0', 'pointer-events-none']))
  expect(view.find('[aria-label="退出全屏"]').exists()).toBe(true)
  expect(native.ToggleFullscreen).not.toHaveBeenCalled()
})

it.each(['适宽', '迟到的自动条漫'])('回翻换章失败后重试，%s仍从上一章末页底部开始', async mode => {
  if (mode === '适宽') localStorage.setItem('ucm-reader-sizing', 'wide')
  let detect!: (strip: boolean) => void
  invoke.mockResolvedValueOnce({ ...book, key: 'first', previous: '春' })
    .mockReturnValueOnce(new Promise<boolean>(resolve => { detect = resolve }))
    .mockRejectedValueOnce(new Error('无法读取原件'))
    .mockResolvedValueOnce({ ...book, id: 'spring', key: 'spring' })
  const view = mount(ReaderWindow)
  await flushPromises()
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft' }))
  await flushPromises()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/one/1')
  await view.get('.notice .retry').trigger('click')
  await decode(view, 'spring/3', 3)
  detect(mode !== '适宽')
  await flushPromises()
  expect(offset(view)).toBeCloseTo(2)
})

it.each([
  ['上下连读', 'page', 'page', 'strip'],
  ['左右翻页', 'strip', 'strip', 'page'],
  ['自动识别', 'page', 'strip', null],
] as const)('手选%s后换章、同窗再点封面均沿用，关窗重开只改手选册', async (mode, saved, previous, expected) => {
  localStorage.setItem('ucm-reader-mode-a', saved)
  localStorage.setItem('ucm-reader-mode-b', previous)
  const current = { ...book, key: 'a', previous: '春' }
  const books = [
    current, { ...book, id: 'spring', key: 'b', next: '初夏' },
    { ...current, id: 'reopened' },
  ]
  invoke.mockImplementation(async (name, id) => {
    if (name === 'main.Reader.SetChapter') return
    return name === 'main.Reader.AutoStrip' ? id !== 'spring' : books.shift()
  })
  const view = mount(ReaderWindow)
  await flushPromises()
  await selectMode(view, mode)
  await view.get('[aria-label="上一章"]').trigger('click')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith('main.Reader.PrepareAdjacent', 'one', -1)
  expect(view.get('img').attributes('src')).toBe('/reader-pages/spring/1')
  expect(view.get('main').classes('strip')).toBe(mode !== '左右翻页')
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'PageDown' }))
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith('main.Reader.SetChapter', 'one', [])
  expect(view.get('img').attributes('src')).toBe('/reader-pages/one/1')
  expect(view.get('main').classes('strip')).toBe(mode !== '左右翻页')
  events.get('ucm:reader-changed')!()
  await flushPromises()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/reopened/1')
  expect(view.get('main').classes('strip')).toBe(mode !== '左右翻页')
  view.unmount()
  books.push(current)
  const reopened = mount(ReaderWindow)
  await flushPromises()
  expect(reopened.get('main').classes('strip')).toBe(mode !== '左右翻页')
  await reopened.get('[aria-label="阅读设置"]').trigger('click')
  expect(reopened.get('.modes [aria-pressed="true"]').text()).toBe(mode)
  expect(localStorage.getItem('ucm-reader-mode-a')).toBe(expected)
  expect(localStorage.getItem('ucm-reader-mode-b')).toBe(previous)
})

function series(totals: number[], initial = 0, strips: number[] = []) {
  const chapters = totals.map((total, index) => ({
    ...book, total, id: String(index), key: String(index), title: '章' + index,
    previous: index > 0 ? '章' + (index - 1) : undefined,
    next: index < totals.length - 1 ? '章' + (index + 1) : undefined,
  }))
  invoke.mockImplementation(async (name, id, direction) => {
    if (name === 'main.Reader.AutoStrip') return strips.includes(+id)
    if (name === 'main.Reader.CurrentBook') return chapters[initial]
    if (name === 'main.Reader.PrepareAdjacent') return { ...chapters[+id + direction] }
    if (name !== 'main.Reader.SetChapter') throw new Error(name)
  })
  return mount(ReaderWindow)
}

async function image(view: VueWrapper, path: string, screens = 1) {
  await flushPromises()
  const img = view.get(`img[src="/reader-pages/${path}"], img[src="/reader-pages/${path}?prefetch=1"]`)
  Object.defineProperties(img.element, {
    naturalWidth: { value: window.innerWidth },
    naturalHeight: { value: window.innerHeight * screens },
  })
  await img.trigger('load')
  await flushPromises()
  return img.element
}

function requested() {
  return vi.mocked(fetch).mock.calls.map(([url]) => String(url).slice('/reader-pages/'.length))
}
function keyDown(key: string) {
  window.dispatchEvent(new KeyboardEvent('keydown', { key }))
}

const shelf = { scope: '本机', bookId: '上', pathId: '甲', imageId: 'one/2', scan: 8, page: 2, offset: 0, strip: false }
const upperIdentity = expect.objectContaining({ scope: '本机', bookId: '上', pathId: '甲', scan: 8 })
const lowerIdentity = expect.objectContaining({ scope: '本机', bookId: '下', pathId: '乙', scan: 8 })

it('书架续读只在正文实际显示后写进度，预读、错误和重用窗口核对原件均不更新', async () => {
  const save = vi.spyOn(history, 'recordPage')
  invoke.mockResolvedValueOnce({ ...book, shelf })
  const view = mount(ReaderWindow)
  await flushPromises()
  expect(requested()).toEqual(['one/2'])
  expect(save).not.toHaveBeenCalled()
  await image(view, 'one/2')
  expect(save).toHaveBeenLastCalledWith(upperIdentity, 2, 3, 0, false, false, 'one/2')
  await image(view, 'one/3')
  expect(save).toHaveBeenCalledOnce()
  keyDown('ArrowRight')
  await flushPromises()
  expect(save).toHaveBeenLastCalledWith(upperIdentity, 3, 3, 0, true, false, 'one/3')
  keyDown('Home')
  await flushPromises()
  await view.get('img').trigger('error')
  expect(save).toHaveBeenCalledTimes(2)
  await view.get('.retry').trigger('click')
  await image(view, 'one/1')
  expect(save).toHaveBeenLastCalledWith(upperIdentity, 1, 3, 0, false, false, 'one/1')
  invoke.mockResolvedValueOnce({ ...book, id: 'organize' })
  events.get('ucm:reader-changed')!()
  await image(view, 'organize/1')
  expect(save).toHaveBeenCalledTimes(3)
})

it('条漫从图内续读，在末图底部完成，跨章同屏时以屏顶章为最后位置', async () => {
  const save = vi.spyOn(history, 'recordPage')
  const upper = { ...book, total: 2, next: '下', shelf: { ...shelf, strip: true, offset: .25 } }
  const lower = { ...book, id: 'two', previous: '上', shelf: { ...shelf, bookId: '下', pathId: '乙', page: 1 } }
  invoke.mockResolvedValueOnce(upper).mockResolvedValueOnce(lower)
  const view = mount(ReaderWindow)
  await image(view, 'one/2', 2)
  expect(offset(view)).toBeCloseTo(.5)
  expect(save).toHaveBeenLastCalledWith(upperIdentity, 2, 2, .25, false, false, 'one/2')
  await image(view, 'two/1', 2)
  expect(save).toHaveBeenCalledOnce()
  const canvas = view.get('.canvas')
  await canvas.trigger('wheel', { deltaY: window.innerHeight * .75 })
  await flushPromises()
  expect(save).toHaveBeenCalledWith(lowerIdentity, 1, 3, 0, false, true, 'two/1')
  expect(save).toHaveBeenLastCalledWith(upperIdentity, 2, 2, .625, true, false, 'one/2')
  await canvas.trigger('wheel', { deltaY: window.innerHeight })
  await flushPromises()
  expect(save).toHaveBeenLastCalledWith(lowerIdentity, 1, 3, .125, false, false, 'two/1')
  await canvas.trigger('wheel', { deltaY: window.innerHeight / 2 })
  view.unmount()
  expect(save).toHaveBeenLastCalledWith(lowerIdentity, 1, 3, .375, false, false, 'two/1')
})

it.each(['旧图', ''])('同册同页换图或缺少旧图标识时保留页码，清除图内位置（%s）', async imageId => {
  const save = vi.spyOn(history, 'recordPage')
  invoke.mockResolvedValueOnce({ ...book, shelf: { ...shelf, strip: true, offset: .25, imageId } })
  const view = mount(ReaderWindow)
  await image(view, 'one/2', 3)
  expect(offset(view)).toBeCloseTo(0)
  expect(save).toHaveBeenLastCalledWith(upperIdentity, 2, 3, 0, false, false, 'one/2')
})

it('换包撤下本次画面并取消预读，旧事件不能影响同窗重新打开的漫画', async () => {
  const save = vi.spyOn(history, 'recordPage')
  invoke.mockResolvedValueOnce({ ...book, shelf })
  const view = mount(ReaderWindow)
  await image(view, 'one/2')
  await image(view, 'one/3')
  const prefetch = vi.mocked(fetch).mock.calls.find(([url]) => String(url).endsWith('3?prefetch=1'))
  expect(prefetch?.[1]?.signal?.aborted).toBe(false)
  const expire = () => events.get('ucm:shelf-reader-updated')!({ data: 'one' })
  expire()
  await flushPromises()
  expect(prefetch?.[1]?.signal?.aborted).toBe(true)
  expect(view.find('img').exists()).toBe(false)
  expect(URL.revokeObjectURL).toHaveBeenCalledWith('/reader-pages/one/2')
  expect(view.get('[role="alert"]').text()).toBe('漫画已更新，请从书架重新打开。')
  expect(save).toHaveBeenCalledOnce()
  invoke.mockResolvedValueOnce({ ...book, shelf, id: 'new' })
  events.get('ucm:reader-changed')!()
  await image(view, 'new/2')
  expire()
  await flushPromises()
  expect(view.find('[role="alert"]').exists()).toBe(false)
  expect(view.get('img').attributes('src')).toBe('/reader-pages/new/2')
  expect(save).toHaveBeenCalledTimes(2)
})

it('同册短末图完全露出时即使未到屏顶也记读完', async () => {
  const save = vi.spyOn(history, 'recordPage')
  invoke.mockResolvedValueOnce({ ...book, shelf: { ...shelf, strip: true } })
  const view = mount(ReaderWindow)
  await image(view, 'one/2', .6)
  await image(view, 'one/3', .4)
  expect(save).toHaveBeenLastCalledWith(upperIdentity, 3, 3, 0, true, false, 'one/3')
})

it('书架预读过期仅在重新可见时复核，失败不显示旧图、不记进度', async () => {
  vi.useFakeTimers()
  const save = vi.spyOn(history, 'recordPage')
  invoke.mockResolvedValueOnce({ ...book, shelf })
  const view = mount(ReaderWindow)
  const current = await image(view, 'one/2')
  await image(view, 'one/3')
  expect(requested()).toContain('one/3?prefetch=1')
  await vi.advanceTimersByTimeAsync(30_001)
  expect(view.get('img').element).toBe(current)
  expect(requested().some(url => url.includes('check'))).toBe(false)
  keyDown('ArrowRight')
  await flushPromises()
  expect(requested()).toContain('one/3?check=1')
  expect(save).toHaveBeenCalledOnce()
  await image(view, 'one/3')
  expect(save).toHaveBeenCalledTimes(2)
  vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 404 }))
  keyDown('ArrowLeft')
  await flushPromises()
  expect(requested()).toContain('one/2?check=1')
  expect(view.text()).toContain('第 2 页加载失败')
  expect(save).toHaveBeenCalledTimes(2)
})

it('3 + 1 从章末跨到下一章，翻过章界复用原图，跳远后释放旧册', async () => {
  const view = series([20, 10])
  await flushPromises()
  await view.get('input[type="range"]').setValue(19)
  await image(view, '0/19')
  expect(requested().slice(-4).sort()).toEqual(['0/18', '0/20', '1/1', '1/2'])
  await image(view, '0/20')
  keyDown('ArrowRight')
  const next = await image(view, '1/1')
  expect(requested().at(-1)).toBe('1/3')
  keyDown('ArrowRight')
  await flushPromises()
  expect(view.get('img').element).toBe(next)
  expect(requested().at(-1)).toBe('1/4')
  expect(requested().filter(path => path === '0/20' || path === '1/1')).toEqual(['0/20', '1/1'])
  expect(invoke).toHaveBeenCalledWith('main.Reader.SetChapter', '1', [])
  keyDown('End')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith('main.Reader.SetChapter', '1', ['0'])
})

it.each(['滚轮', '拖动', '自动识别'])('%s跨章同屏，顶端换章才更新进度，回滚无跳动', async action => {
  const view = series([2, 3], 0, action === '自动识别' ? [0, 1] : [])
  await flushPromises()
  if (action !== '自动识别') await selectMode(view, '上下连读')
  keyDown('End')
  await image(view, '0/2')
  const next = await image(view, '1/1', 2)
  const canvas = view.get('.canvas')
  let y = 500
  function pointer(type: string) {
    const event = new MouseEvent(type, { bubbles: true, clientX: 200, clientY: y })
    canvas.element.dispatchEvent(Object.assign(event, { pointerId: 1, isPrimary: true }))
  }
  if (action === '拖动') pointer('pointerdown')
  async function pan(delta: number) {
    if (action === '拖动') {
      y -= delta
      pointer('pointermove')
    } else await canvas.trigger('wheel', { deltaY: delta })
    await flushPromises()
  }
  const height = window.innerHeight
  await pan(height / 2)
  expect(view.get('h1').text()).toBe('章0')
  expect(view.get('[aria-live]').text()).toBe('2 / 2')
  expect(offset(view)).toBeCloseTo(.5)
  expect(next.parentElement!.style.top).toBe(height / 2 + 'px')
  expect(next.parentElement!.style.display).not.toBe('none')
  await pan(height * .75)
  expect(view.get('h1').text()).toBe('章1')
  expect(view.get('[aria-live]').text()).toBe('1 / 3')
  expect(view.get('img').element).toBe(next)
  expect(offset(view)).toBeCloseTo(.25)
  await pan(-height * .5)
  expect(view.get('h1').text()).toBe('章0')
  expect(offset(view)).toBeCloseTo(.75)
  expect(next.parentElement!.style.top).toBe(height / 4 + 'px')
  expect(view.find('.notice').exists()).toBe(false)
})

it.each(['ArrowUp', 'ArrowDown'])('手选上下连读长按 %s 匀速跨两章，短章无停留，松手即停', async key => {
  vi.useFakeTimers()
  const up = key === 'ArrowUp'
  const view = series([1, 1, 1], up ? 2 : 0)
  await flushPromises()
  await selectMode(view, '上下连读')
  await image(view, up ? '2/1' : '0/1', up ? 2 : 1)
  await image(view, '1/1', .5)
  keyDown(key)
  await vi.advanceTimersByTimeAsync(420)
  await image(view, up ? '0/1' : '2/1', 2)
  if (!up) await vi.advanceTimersByTimeAsync(1120)
  expect(view.get('h1').text()).toBe('章1')
  await vi.advanceTimersByTimeAsync(800)
  expect(view.get('h1').text()).toBe(up ? '章0' : '章2')
  const position = offset(view)
  expect(position).toBeCloseTo(up ? 2.5 - 1.04 * .8 : 2.16 * .8 - 1.5, 1)
  window.dispatchEvent(new KeyboardEvent('keyup', { key }))
  await vi.advanceTimersByTimeAsync(500)
  expect(offset(view)).toBe(position)
})

it('长按向上时上一章打开缓慢，松手不补滚，反向继续可用', async () => {
  vi.useFakeTimers()
  const view = series([3, 1], 1)
  await flushPromises()
  await selectMode(view, '上下连读')
  let finish!: (value: Reading) => void
  invoke.mockReturnValueOnce(new Promise<Reading>(resolve => { finish = resolve }))
  await image(view, '1/1', 2)
  keyDown('ArrowUp')
  await vi.advanceTimersByTimeAsync(500)
  window.dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowUp' }))
  finish({ ...book, id: '0', next: '章1' })
  await image(view, '0/3', 3)
  await vi.advanceTimersByTimeAsync(300)
  expect(view.get('h1').text()).toBe('章1')
  expect(offset(view)).toBeCloseTo(0)
  await view.get('.canvas').trigger('wheel', { deltaY: 80 })
  expect(offset(view) * window.innerHeight).toBeCloseTo(80)
})

it('关闭预读时按需拼接，回翻迟到的末页解码后仍对齐页缝', async () => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([2, 1, 2], 1, [0, 1, 2])
  await image(view, '1/1')
  expect(requested()).toEqual(['1/1'])
  const canvas = view.get('.canvas')
  await canvas.trigger('wheel', { deltaY: -100 })
  await vi.advanceTimersByTimeAsync(80)
  await image(view, '0/2', 2)
  await vi.advanceTimersByTimeAsync(80)
  expect(offset(view) * window.innerHeight).toBeCloseTo(2 * window.innerHeight - 100)
  expect(view.get('[aria-live]').text()).toBe('2 / 2')
  expect(requested()).toEqual(['1/1', '0/2'])
})

it.each(['手选', '首本自动识别', '首本旧设置', '同窗重开'])('%s上下连读时从第二章长按 ↑，不松手进入普通第一章', async source => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-mode-0', 'page')
  if (source === '首本旧设置') localStorage.setItem('ucm-reader-mode-1', 'strip')
  const view = series([3, 2], 1, source === '首本自动识别' ? [1] : [])
  await flushPromises()
  if (source === '手选' || source === '同窗重开') await selectMode(view, '上下连读')
  if (source === '同窗重开') {
    invoke.mockResolvedValueOnce({ ...book, id: '01', key: '1', total: 2, previous: '章0' })
    events.get('ucm:reader-changed')!()
    await flushPromises()
  }
  const second = await image(view, source === '同窗重开' ? '01/1' : '1/1', 1.8)
  await image(view, '0/3', 1.8)
  keyDown('ArrowUp')
  await vi.advanceTimersByTimeAsync(680)
  expect(view.get('h1').text()).toBe('章0')
  expect(view.get('[aria-live]').text()).toBe('3 / 3')
  expect(parseFloat(second.parentElement!.style.top) / window.innerHeight).toBeCloseTo(.4, 1)
  window.dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowUp' }))
  const stop = offset(view)
  await vi.advanceTimersByTimeAsync(320)
  expect(offset(view)).toBe(stop)
  expect(invoke.mock.calls.filter(([action]) => action === 'main.Reader.AutoStrip')).toHaveLength(1)
})

it('触控板横划跨册后，余下的滚动惯性不会跳过新书首页', async () => {
  invoke.mockResolvedValueOnce({ ...book, total: 1, next: '初秋' })
    .mockResolvedValueOnce({ ...book, id: 'two', previous: '初夏' })
  const view = mount(ReaderWindow)
  await flushPromises()
  const swipe = () => view.get('main > div').element.dispatchEvent(new WheelEvent('wheel', { deltaX: 120 }))
  swipe()
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith('main.Reader.PrepareAdjacent', 'one', 1)
  swipe()
  swipe()
  await flushPromises()
  expect(view.get('img').attributes('src')).toBe('/reader-pages/two/1')
  expect(view.get<HTMLInputElement>('input[type="range"]').element.value).toBe('1')
  expect(invoke).toHaveBeenCalledWith('main.Reader.SetChapter', 'two', [])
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

it('第一本的自动识别迟到不覆盖手选，再选自动时用首次识别结果', async () => {
  let finish!: (value: boolean) => void
  invoke.mockResolvedValueOnce({ ...book, key: 'a' })
    .mockReturnValueOnce(new Promise<boolean>(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ ...book, id: 'two', key: 'b' })
  const view = mount(ReaderWindow)
  await flushPromises()
  await selectMode(view, '左右翻页')
  events.get('ucm:reader-changed')!()
  await flushPromises()
  finish(true)
  await flushPromises()
  expect(view.get('main').classes('strip')).toBe(false)
  await selectMode(view, '自动识别')
  expect(view.get('main').classes('strip')).toBe(true)
  expect(invoke.mock.calls.filter(([action]) => action === 'main.Reader.AutoStrip')).toHaveLength(1)
})

it.each([false, true])('第二本选过连读后关窗，从默认第一本一直翻到第二本，仍按左右翻页（第二本有旧设置=%s）', async legacy => {
  if (legacy) localStorage.setItem('ucm-reader-mode-1', 'strip')
  const second = series([2, 2], 1, [1])
  await flushPromises()
  await selectMode(second, '上下连读')
  second.unmount()

  const view = series([2, 2], 0, [1])
  await image(view, '0/1')
  await image(view, '0/2')
  for (const expected of ['0/2', '1/1', '1/2']) {
    tap('ArrowRight')
    await flushPromises()
    expect(view.get('img').attributes('src')).toBe('/reader-pages/' + expected)
    expect(view.get('main').classes('strip')).toBe(false)
  }
  expect(view.get('h1').text()).toBe('章1')
  await view.get('[aria-label="阅读设置"]').trigger('click')
  expect(view.get('.modes [aria-pressed="true"]').text()).toBe('自动识别')
  expect(localStorage.getItem('ucm-reader-mode-1')).toBe('strip')
  view.unmount()
  const reopened = series([2, 2], 1)
  await flushPromises()
  expect(reopened.get('main').classes('strip')).toBe(true)
})

it('在第二本手选和重复点选继承的模式都只保存当前册，选自动清除当前册', async () => {
  localStorage.setItem('ucm-reader-mode-0', 'page')
  localStorage.setItem('ucm-reader-mode-1', 'strip')
  const view = series([1, 1], 0, [0])
  await flushPromises()
  keyDown('PageDown')
  await flushPromises()
  await selectMode(view, '左右翻页')
  expect(localStorage.getItem('ucm-reader-mode-1')).toBe('page')
  await selectMode(view, '上下连读')
  expect(localStorage.getItem('ucm-reader-mode-1')).toBe('strip')
  await selectMode(view, '自动识别')
  expect(view.get('main').classes('strip')).toBe(true)
  expect(localStorage.getItem('ucm-reader-mode-0')).toBe('page')
  expect(localStorage.getItem('ucm-reader-mode-1')).toBeNull()
  view.unmount()
  const reopened = series([1, 1], 1, [0])
  await flushPromises()
  expect(reopened.get('main').classes('strip')).toBe(false)
})

it('先打开普通章，换到条漫章仍按左右翻页，最后一次手选覆盖首册', async () => {
  const view = series([2, 2], 0, [1])
  await flushPromises()
  keyDown('PageDown')
  await flushPromises()
  expect(view.get('main').classes('strip')).toBe(false)
  await selectMode(view, '上下连读')
  keyDown('PageUp')
  await flushPromises()
  expect(view.get('main').classes('strip')).toBe(true)
  await selectMode(view, '自动识别')
  expect(view.get('main').classes('strip')).toBe(false)
})

it('最后一章不足一屏时保留上一章尾部，反向恢复同一位置', async () => {
  const view = series([1, 1], 0, [0, 1])
  await image(view, '0/1', 2)
  const tail = await image(view, '1/1', .25)
  await view.get('.canvas').trigger('wheel', { deltaY: window.innerHeight * 3 })
  expect(view.get('h1').text()).toBe('章0')
  expect(offset(view)).toBeCloseTo(1.25)
  expect(tail.parentElement!.style.top).toBe(.75 * window.innerHeight + 'px')
  await view.get('.canvas').trigger('wheel', { deltaY: -window.innerHeight * .25 })
  expect(offset(view)).toBeCloseTo(1)
})

it('预开章节失败不打断阅读，真正到边界才重试，仍失败可原位重试', async () => {
  const view = series([1, 2], 0, [0, 1])
  await flushPromises()
  invoke.mockRejectedValueOnce(new Error('暂时离线')).mockRejectedValueOnce(new Error('仍然离线'))
  await image(view, '0/1')
  expect(view.find('.notice').exists()).toBe(false)
  const canvas = view.get('.canvas')
  await canvas.trigger('wheel', { deltaY: 100 })
  await flushPromises()
  expect(view.get('[role="alert"]').text()).toBe('仍然离线')
  expect(view.get('h1').text()).toBe('章0')
  await view.get('.notice .retry').trigger('click')
  await image(view, '1/1')
  await canvas.trigger('wheel', { deltaY: 100 })
  expect(view.find('.notice').exists()).toBe(false)
  expect(offset(view) * window.innerHeight).toBeCloseTo(100)
})

it('从同屏短章末尾换章失败，回滚移出该章后不再用已回收的章节重试', async () => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1, 1], 0, [0, 1])
  await image(view, '0/1', 2)
  const canvas = view.get('.canvas')
  await canvas.trigger('wheel', { deltaY: window.innerHeight * 1.25 })
  await vi.advanceTimersByTimeAsync(100)
  await image(view, '1/1', .25)
  await vi.advanceTimersByTimeAsync(100)
  invoke.mockRejectedValueOnce(new Error('离线')).mockRejectedValueOnce(new Error('仍然离线'))
  await canvas.trigger('wheel', { deltaY: 100 })
  await flushPromises()
  tap('ArrowDown')
  await vi.advanceTimersByTimeAsync(300)
  expect(view.get('[role="alert"]').text()).toBe('仍然离线')
  await canvas.trigger('wheel', { deltaY: -window.innerHeight * .5 })
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith('main.Reader.SetChapter', '0', ['1'])
  expect(view.find('.notice .retry').exists()).toBe(false)
})

it.each([false, true])('切换为左右翻页后撤掉原来的滚动重试（失败迟到=%s）', async late => {
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1], 0, [0])
  await image(view, '0/1')
  let reject!: (error: Error) => void
  invoke.mockReturnValueOnce(new Promise((_, fail) => { reject = fail }))
  await view.get('.canvas').trigger('wheel', { deltaY: 40 })
  if (!late) {
    reject(new Error('离线'))
    await flushPromises()
    expect(view.get('[role="alert"]').text()).toBe('离线')
  }
  await selectMode(view, '左右翻页')
  if (late) reject(new Error('离线'))
  await flushPromises()
  expect(view.find('.notice .retry').exists()).toBe(false)
  tap('ArrowRight')
  await flushPromises()
  expect(view.get('h1').text()).toBe('章1')
})

it('开章失败后再次点按方向键，恢复时按新输入滚动八成屏', async () => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1], 0, [0, 1])
  await image(view, '0/1', 2)
  const canvas = view.get('.canvas')
  await canvas.trigger('wheel', { deltaY: window.innerHeight })
  invoke.mockRejectedValueOnce(new Error('离线'))
  await canvas.trigger('wheel', { deltaY: 100 })
  await flushPromises()
  expect(view.get('[role="alert"]').text()).toBe('离线')
  tap('ArrowDown')
  await vi.advanceTimersByTimeAsync(300)
  await image(view, '1/1', 2)
  await vi.advanceTimersByTimeAsync(300)
  expect(view.find('.notice').exists()).toBe(false)
  expect(view.get('h1').text()).toBe('章0')
  expect(offset(view)).toBeCloseTo(1.8)
})

it.each([-1, 1])('一屏章向 %i 开册失败后反向滚动，仍可进入另一侧', async direction => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1, 1], 1, [0, 1, 2])
  const middle = await image(view, '1/1')
  const canvas = view.get('.canvas')
  invoke.mockRejectedValueOnce(new Error('暂时离线'))
  await canvas.trigger('wheel', { deltaY: 20 * direction })
  await flushPromises()
  expect(view.get('[role="alert"]').text()).toBe('暂时离线')
  await canvas.trigger('wheel', { deltaY: -20 * direction })
  await vi.advanceTimersByTimeAsync(100)
  expect(view.find('[role="alert"]').exists()).toBe(false)
  await image(view, (1 - direction) + '/1', 2)
  await vi.advanceTimersByTimeAsync(100)
  expect(parseFloat(middle.parentElement!.style.top)).toBeCloseTo(20 * direction)
})

it('长按遇到新章图片未就绪时等待，松键后不追赶，原图仍在', async () => {
  vi.useFakeTimers()
  const view = series([1, 3], 0, [0, 1])
  const first = await image(view, '0/1')
  keyDown('ArrowDown')
  await vi.advanceTimersByTimeAsync(2300)
  window.dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowDown' }))
  expect(view.get('img').element).toBe(first)
  expect(offset(view)).toBeLessThan(.05)
  const position = offset(view)
  await image(view, '1/1')
  await vi.advanceTimersByTimeAsync(500)
  expect(offset(view)).toBe(position)
})

it.each([true, false])('长按跨章遇到迟到的本章短末页，解码不回跳（已松键=%s）', async released => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([2, 1], 0, [0, 1])
  await image(view, '0/1')
  keyDown('ArrowDown')
  await vi.advanceTimersByTimeAsync(700)
  const release = () => window.dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowDown' }))
  if (released) release()
  const before = offset(view)
  await image(view, '0/2', .25)
  expect(offset(view)).toBeCloseTo(before)
  await vi.advanceTimersByTimeAsync(500)
  if (!released) {
    await image(view, '1/1', 2)
    await vi.advanceTimersByTimeAsync(200)
    release()
  }
  expect(offset(view)).toBeCloseTo(released ? before : .41, 1)
})

function tap(key: string) {
  keyDown(key)
  window.dispatchEvent(new KeyboardEvent('keyup', { key }))
}

it.each([true, false])('预加载关闭时跨章点按保留八成屏位移，包括本章剩余部分（向上=%s）', async up => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1], up ? 1 : 0, [0, 1])
  await image(view, up ? '1/1' : '0/1', 2)
  await view.get('.canvas').trigger('wheel', { deltaY: window.innerHeight * (up ? .1 : .9) })
  tap(up ? 'ArrowUp' : 'ArrowDown')
  await vi.advanceTimersByTimeAsync(350)
  await image(view, up ? '0/1' : '1/1', 2)
  await vi.advanceTimersByTimeAsync(300)
  expect(offset(view)).toBeCloseTo(up ? 1.3 : 1.7)
  expect(parseFloat(view.get<HTMLElement>('.paper:nth-of-type(2)').element.style.top) / window.innerHeight).toBeCloseTo(up ? .7 : .3)
})

it.each([true, false])('未预开邻章时，连续两次方向键点按跨章共移动 1.6 屏（向上=%s）', async up => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1], up ? 1 : 0, [0, 1])
  await image(view, up ? '1/1' : '0/1', 2)
  await view.get('.canvas').trigger('wheel', { deltaY: .5 * window.innerHeight })
  const key = up ? 'ArrowUp' : 'ArrowDown'
  tap(key)
  await vi.advanceTimersByTimeAsync(64)
  tap(key)
  await vi.advanceTimersByTimeAsync(300)
  await image(view, up ? '0/1' : '1/1', 2)
  await vi.advanceTimersByTimeAsync(300)
  expect(view.get('h1').text()).toBe(up ? '章0' : '章1')
  expect(offset(view)).toBeCloseTo(up ? .9 : .1)
})

it.each([0, 3])('回滚经过已知尺寸的短首页时，连按距离不受图片回收影响（预读 %i）', async ahead => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', String(ahead))
  const view = series([1, 2], 1, [0, 1])
  await image(view, '1/1', .25)
  await image(view, '1/2', 2)
  await view.get('.canvas').trigger('wheel', { deltaY: .75 * window.innerHeight })
  tap('ArrowUp')
  await vi.advanceTimersByTimeAsync(64)
  tap('ArrowUp')
  await vi.advanceTimersByTimeAsync(350)
  if (!ahead) await image(view, '1/1', .25)
  await vi.advanceTimersByTimeAsync(250)
  await image(view, '0/1', 2)
  await vi.advanceTimersByTimeAsync(300)
  expect(offset(view)).toBeCloseTo(1.15)
})

it.each([2, 3])('已量过的页重新加载时，连续回滚 %i 次经过未量出的短首页仍按实高跨章', async times => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 3], 1, [0, 1])
  await flushPromises()
  keyDown('End')
  await image(view, '1/3', 2)
  const canvas = view.get('.canvas')
  const step = .8 * window.innerHeight
  const wheel = (deltaY: number) => canvas.trigger('wheel', { deltaY })
  await wheel(-step)
  await image(view, '1/2', .8)
  await vi.advanceTimersByTimeAsync(100)
  await wheel(step)
  for (let i = 0; i < times; i++) await wheel(-step)
  await image(view, '1/2', .8)
  await image(view, '1/1', .5)
  await vi.advanceTimersByTimeAsync(100)
  await image(view, '0/1', 2)
  await vi.advanceTimersByTimeAsync(100)
  expect(offset(view)).toBeCloseTo(3.3 - .8 * times)
})

it.each([false, true])('短末图后按首册模式继续拼接普通页面（跨短章=%s）', async separate => {
  vi.useFakeTimers()
  const view = separate ? series([1, 1, 2], 0, [0]) : series([2, 2], 0, [0])
  await image(view, '0/1', 2)
  await image(view, separate ? '1/1' : '0/2', .25)
  await view.get('.canvas').trigger('wheel', { deltaY: 3 * window.innerHeight })
  await vi.advanceTimersByTimeAsync(100)
  await image(view, separate ? '2/1' : '1/1', 2)
  await vi.advanceTimersByTimeAsync(280)
  expect(view.get('h1').text()).toBe(separate ? '章2' : '章1')
  expect(offset(view)).toBeCloseTo(.75)
  expect(view.get('main').classes('strip')).toBe(true)
})

it('直接打开短末章后回滚，每次只移动输入的像素数', async () => {
  const view = series([1, 1], 1, [0, 1])
  const short = await image(view, '1/1', .25)
  await image(view, '0/1', 2)
  for (let i = 1; i <= 3; i++) {
    await view.get('.canvas').trigger('wheel', { deltaY: -1 })
    expect(parseFloat(short.parentElement!.style.top)).toBeCloseTo(i)
  }
})

it.each(['滚动', '换章'])('在途预开失败时，%s进入相邻章先前台重试一次', async action => {
  const view = series([1, 1], 0, [0, 1])
  await flushPromises()
  let reject!: (cause: Error) => void
  invoke.mockReturnValueOnce(new Promise((_, failure) => { reject = failure }))
  await image(view, '0/1')
  if (action === '滚动') await view.get('.canvas').trigger('wheel', { deltaY: 12 })
  else await view.get('[aria-label="下一章"]').trigger('click')
  reject(new Error('预开失败'))
  await flushPromises()
  expect(view.find('[role="alert"]').exists()).toBe(false)
  expect(invoke.mock.calls.filter(([method]) => method === 'main.Reader.PrepareAdjacent')).toHaveLength(2)
  await image(view, '1/1')
})

it.each(['失败', '成功'])('关闭预读后离开又返回同一章，旧开章%s不干扰新滚动', async result => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1, 1], 1, [1])
  await image(view, '1/1')
  const canvas = view.get('.canvas')
  let settle!: () => void
  const next = { ...book, id: '2', total: 1 }
  invoke.mockReturnValueOnce(new Promise<Reading>((resolve, reject) => {
    settle = () => result === '成功' ? resolve(next) : reject(new Error('当前漫画已变化，请重新打开。'))
  }))
  await canvas.trigger('wheel', { deltaY: 10 })
  keyDown('PageUp')
  await image(view, '0/1')
  expect(invoke).toHaveBeenCalledWith('main.Reader.SetChapter', '0', ['1'])
  invoke.mockResolvedValueOnce({ ...book, id: 'again', total: 1, next: '章2' })
  keyDown('PageDown')
  await image(view, 'again/1')
  let finish!: (value: Reading) => void
  invoke.mockReturnValueOnce(new Promise<Reading>(resolve => { finish = resolve }))
  await canvas.trigger('wheel', { deltaY: 10 })
  settle()
  await flushPromises()
  expect(view.text()).not.toContain('当前漫画已变化')
  expect(invoke).toHaveBeenCalledWith('main.Reader.PrepareAdjacent', 'again', 1)
  expect(invoke).not.toHaveBeenCalledWith('main.Reader.SetChapter', 'again', ['2'])
  finish(next)
  await vi.advanceTimersByTimeAsync(50)
  await image(view, '2/1')
  await vi.advanceTimersByTimeAsync(50)
  expect(offset(view) * window.innerHeight).toBeCloseTo(10)
})

it('关闭预读后点击画面边缘也按八成屏衔接上一章', async () => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1], 1, [0, 1])
  await image(view, '1/1', 2)
  await view.get('.canvas').trigger('click', { detail: 1, clientX: 10 })
  await vi.advanceTimersByTimeAsync(750)
  await image(view, '0/1', 2)
  await vi.advanceTimersByTimeAsync(300)
  expect(offset(view)).toBeCloseTo(1.2)
})

it('预读请求失败前已回滚，迟到的失败不补发前台请求也不提示', async () => {
  const view = series([1, 1], 0, [0, 1])
  await flushPromises()
  let reject!: (error: Error) => void
  invoke.mockReturnValueOnce(new Promise((_, fail) => { reject = fail }))
  await image(view, '0/1', 2)
  const canvas = view.get('.canvas')
  await canvas.trigger('wheel', { deltaY: window.innerHeight })
  await canvas.trigger('wheel', { deltaY: 5 })
  await canvas.trigger('wheel', { deltaY: -25 })
  reject(new Error('预开失败'))
  await flushPromises()
  expect(view.find('[role="alert"]').exists()).toBe(false)
  expect(invoke.mock.calls.filter(([method]) => method === 'main.Reader.PrepareAdjacent')).toHaveLength(1)
})

it.each([true, false])('关闭预读时迟到的短章按实际高度消耗点按距离（向上=%s）', async up => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series(up ? [1, 1, 1] : [1, 1], up ? 2 : 0, [0, 1, 2])
  await image(view, up ? '2/1' : '0/1', 2)
  if (up) tap('ArrowUp')
  else {
    await view.get('.canvas').trigger('wheel', { deltaY: window.innerHeight })
    await view.get('.canvas').trigger('click', { detail: 1, clientX: window.innerWidth - 10 })
  }
  await vi.advanceTimersByTimeAsync(1100)
  const short = await image(view, '1/1', .25)
  await vi.advanceTimersByTimeAsync(500)
  if (up) {
    await image(view, '0/1', 2)
    await vi.advanceTimersByTimeAsync(400)
  }
  expect(view.get('h1').text()).toBe('章0')
  expect(offset(view)).toBeCloseTo(up ? 1.45 : 1.25)
  expect(parseFloat(short.parentElement!.style.top) / window.innerHeight).toBeCloseTo(up ? .55 : .75)
})

it('尚未量出尺寸的邻章首图损坏时，能直接点按滚过错误页', async () => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 2], 0, [0, 1])
  await image(view, '0/1')
  tap('ArrowDown')
  await vi.advanceTimersByTimeAsync(260)
  await view.get('img[src="/reader-pages/1/1"]').trigger('error')
  await vi.advanceTimersByTimeAsync(260)
  expect(view.find('.issue .retry').exists()).toBe(true)
  for (let i = 0; i < 2; i++) {
    tap('ArrowDown')
    await vi.advanceTimersByTimeAsync(300)
  }
  expect(view.get('[aria-live]').text()).toBe('2 / 2')
})

it('滚轮沿占位继续向下时，迟到的短末图解码后对齐屏底', async () => {
  vi.useFakeTimers()
  const view = series([1, 1], 0, [0, 1])
  await image(view, '0/1', 2)
  await view.get('.canvas').trigger('wheel', { deltaY: window.innerHeight * 1.8 })
  const tail = await image(view, '1/1', .25)
  await vi.advanceTimersByTimeAsync(80)
  expect(offset(view)).toBeCloseTo(1.25)
  expect(parseFloat(tail.parentElement!.style.top) / window.innerHeight).toBeCloseTo(.75)
})

it.each([true, false])('关闭预读时，本章迟到的短边页只扣实际高度，剩余步幅跨章（向上=%s）', async up => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series(up ? [1, 2] : [2, 1], up ? 1 : 0, [0, 1])
  await flushPromises()
  if (up) keyDown('End')
  await image(view, up ? '1/2' : '0/1')
  tap(up ? 'ArrowUp' : 'ArrowDown')
  await vi.advanceTimersByTimeAsync(400)
  await image(view, up ? '1/1' : '0/2', .25)
  await vi.advanceTimersByTimeAsync(500)
  await image(view, up ? '0/1' : '1/1', 2)
  await vi.advanceTimersByTimeAsync(300)
  expect(offset(view)).toBeCloseTo(up ? 1.45 : .8)
})

it.each(['滚轮', '拖动'])('一次%s穿过短章，滚动余量会等待更远一章就绪', async input => {
  vi.useFakeTimers()
  const up = input === '滚轮'
  localStorage.setItem('ucm-reader-ahead', up ? '3' : '1')
  const view = series([1, 1, 1], up ? 2 : 0, [0, 1, 2])
  await image(view, up ? '2/1' : '0/1', up ? 2 : 1)
  await image(view, '1/1', .25)
  const canvas = view.get('.canvas')
  const distance = Math.round(window.innerHeight * .7)
  if (up) await canvas.trigger('wheel', { deltaY: -distance })
  else {
    for (const [type, y] of [['pointerdown', distance], ['pointermove', 0], ['pointerup', 0]] as const) {
      const event = new MouseEvent(type, { bubbles: true, clientX: 100, clientY: y })
      canvas.element.dispatchEvent(Object.assign(event, { pointerId: 1, isPrimary: true }))
    }
  }
  await vi.advanceTimersByTimeAsync(150)
  await image(view, up ? '0/1' : '2/1', 2)
  await vi.advanceTimersByTimeAsync(150)
  expect(offset(view)).toBeCloseTo(up ? 2.25 - distance / window.innerHeight : distance / window.innerHeight)
})

it.each([true, false])('刚露出一像素时继续滚动，等待短章实高后走完剩余距离（向上=%s）', async up => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1, 1], up ? 2 : 0, [0, 1, 2])
  await image(view, up ? '2/1' : '0/1', up ? 2 : 1)
  const canvas = view.get('.canvas')
  const sign = up ? -1 : 1
  await canvas.trigger('wheel', { deltaY: sign })
  await vi.advanceTimersByTimeAsync(100)
  await canvas.trigger('wheel', { deltaY: sign * .8 * window.innerHeight })
  await vi.advanceTimersByTimeAsync(100)
  await image(view, '1/1', .25)
  await vi.advanceTimersByTimeAsync(100)
  await image(view, up ? '0/1' : '2/1', 2)
  await vi.advanceTimersByTimeAsync(100)
  expect(offset(view) * window.innerHeight).toBeCloseTo((up ? 1.45 : .8) * window.innerHeight + sign)
})

it('关闭预读时同向滚轮事件接续尚未滚完的输入', async () => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1], 0, [0, 1])
  await image(view, '0/1', 2)
  const canvas = view.get('.canvas')
  await canvas.trigger('wheel', { deltaY: .9 * window.innerHeight })
  await canvas.trigger('wheel', { deltaY: .5 * window.innerHeight })
  await canvas.trigger('wheel', { deltaY: .3 * window.innerHeight })
  await vi.advanceTimersByTimeAsync(100)
  await image(view, '1/1', 2)
  await vi.advanceTimersByTimeAsync(100)
  expect(offset(view)).toBeCloseTo(1.7)
})

it.each(['反向', '取消'])('拖动到未加载章节后%s，迟到的开册结果不继续向下滚', async action => {
  vi.useFakeTimers()
  localStorage.setItem('ucm-reader-ahead', '0')
  const view = series([1, 1], 0, [0, 1])
  await image(view, '0/1', 2)
  let finish!: (book: Reading) => void
  invoke.mockReturnValueOnce(new Promise<Reading>(resolve => { finish = resolve }))
  const canvas = view.get('.canvas')
  function drag(type: string, y: number) {
    const event = new MouseEvent(type, { bubbles: true, clientX: 100, clientY: y })
    canvas.element.dispatchEvent(Object.assign(event, { pointerId: 1, isPrimary: true }))
  }
  drag('pointerdown', window.innerHeight + 140)
  drag('pointermove', 0)
  const back = action === '反向' ? 70 : 0
  if (back) drag('pointermove', back)
  else drag('pointercancel', 0)
  finish({ ...book, id: '1', key: '1', total: 1 })
  await vi.advanceTimersByTimeAsync(400)
  expect(view.get('h1').text()).toBe('章0')
  expect(offset(view) * window.innerHeight).toBeCloseTo(window.innerHeight - back)
})
