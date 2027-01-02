import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import EHSync from './EHSync.vue'

const call = vi.hoisted(() => vi.fn())
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: call } }))

const selection = {
  batch: 'test-batch', device: '我的手机', database: '/work/合成.db', download: '/comics/EhViewer',
  exportName: '本次导出.db', exportSize: 8192, exportBytes: 0, exportReady: false,
  exportPath: '', previousExport: '', warning: '', historyPending: false, historyKey: '', historyUnknown: false,
  state: 'waiting', total: 3, succeeded: 0, failed: 0, new: 1, register: 1, restore: 1, empty: true,
  original: 4096, unknown: 1, received: 0, cleaned: 0, staged: 0, phoneClean: false, busy: false, dirty: false,
  books: [{ gid: '11', kind: 'new', title: '测试一' }, { gid: '22', kind: 'register', title: '测试二' },
    { gid: '33', kind: 'restore', title: '测试三' }],
}
let panel: ReturnType<typeof mount<typeof EHSync>>
const dialog = () => panel.get('dialog')
const click = async (label: string) => {
  const button = panel.findAll('button').find(b => b.text().includes(label))
  expect(button, label).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}
beforeEach(() => {
  vi.useFakeTimers()
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
  call.mockReset().mockResolvedValueOnce({ ...selection, books: undefined }).mockResolvedValue(selection)
  panel = mount(EHSync)
})
afterEach(() => { panel.unmount(); vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers() })

it('请求只显示提示，确认时绑定所看的批次，重开从远程阅读设置找回', async () => {
  await flushPromises()
  expect(panel.find('dialog[open]').exists()).toBe(false)
  await click('核对清单')
  for (const text of ['我的手机', selection.database, selection.download, '仅建档', '补回原件', '从 CBZ 恢复', '4.0 KiB', '1 本大小未知', 'GID 22']) {
    expect(dialog().text()).toContain(text)
  }
  const disclosure = dialog().get('[aria-label="整份 EhViewer 导出库"]').text()
  for (const text of [selection.exportName, '8.0 KiB', '包含未勾选作品的记录', '保留上一份', '不会覆盖原文件']) {
    expect(disclosure).toContain(text)
  }
  expect(call.mock.calls.every(([, , action]) => !action)).toBe(true)
  call.mockResolvedValue({ ...selection, state: 'ready' })
  await click('同意接收 3 本')
  expect(call).toHaveBeenLastCalledWith(expect.stringMatching(/\.EHSync$/), 'test-batch', 'allow', true)
  expect(panel.find('dialog[open]').exists()).toBe(false)
  window.dispatchEvent(new Event('ucm:eh-sync'))
  await flushPromises()
  expect(panel.get('dialog[open]').text()).toContain('正在同步')
})

it('仅更新时独立确认整份导出库，接收进度不混入漫画本数、ZIP 或暂存数量', async () => {
  await flushPromises()
  const only = { ...selection, total: 0, books: [], new: 0, restore: 0, register: 0, original: 0, unknown: 0 }
  call.mockResolvedValue(only)
  await click('核对清单')
  expect(dialog().text()).toContain('包含未勾选作品的记录')
  expect(dialog().text()).toContain('不传漫画原件，也不建档')
  expect(panel.find('input[type=search]').exists()).toBe(false)
  expect(dialog().text()).not.toContain('从 CBZ 恢复')
  const active = { ...only, state: 'ready', busy: true, dirty: true, exportBytes: 2048 }
  call.mockResolvedValue(active)
  await click('同意仅更新导出库')
  expect(call).toHaveBeenLastCalledWith(expect.any(String), 'test-batch', 'allow', true)
  await click('查看进度')
  expect(dialog().get('progress').attributes('value')).toBe('2048')
  expect(dialog().get('progress').attributes('max')).toBe('8192')
  expect(dialog().get('[aria-label="整份 EhViewer 导出库"]').text()).toContain('正在接收导出库')
  expect(dialog().text()).not.toMatch(/0 本|累计接收 ZIP|处理 GID/)
  expect(panel.emitted('exported')).toBeUndefined()
  const done = { ...active, state: 'done', busy: false, dirty: false, phoneClean: true, exportReady: true, exportBytes: 8192,
    exportPath: '/managed/current.db', previousExport: '/external/previous.db', historyPending: true, historyKey: 'first',
    warning: '下载记录 100 条，电脑下载目录 75 本。' }
  call.mockResolvedValue(done)
  await vi.advanceTimersByTimeAsync(1250)
  expect(panel.emitted('exported')).toHaveLength(1)
  expect(panel.emitted('received')).toBeUndefined()
  expect(dialog().text()).toContain('导出库已更新')
  for (const text of [done.warning, done.exportPath, done.previousExport, '改用上一份', '重试清理旧导出库']) {
    expect(dialog().text()).toContain(text)
  }
  call.mockResolvedValue({ ...done, historyPending: false })
  await click('重试清理旧导出库')
  expect(call).toHaveBeenLastCalledWith(expect.any(String), 'test-batch', 'history:first', true)
  expect(dialog().text()).not.toContain('重试清理旧导出库')
  expect(panel.emitted('exported')).toHaveLength(1)
})

it('历史无法核实时先重查，清理请求绑定详情最新显示的回执', async () => {
  await flushPromises()
  const done = { ...selection, state: 'done', exportReady: true, historyPending: true }
  call.mockResolvedValue(done)
  await click('核对清单')
  expect(dialog().text()).toContain('无法核实')
  expect(dialog().text()).not.toContain('重试清理旧导出库')
  call.mockResolvedValue({ ...done, historyKey: 'old', historyUnknown: true })
  await vi.advanceTimersByTimeAsync(1250)
  expect(dialog().text()).toContain('无法核实旧导出库')
  call.mockResolvedValue({ ...done, historyKey: 'new' })
  await vi.advanceTimersByTimeAsync(1250)
  expect(dialog().text()).toContain('更早的导出库副本待清理')
  expect(dialog().text()).toContain('编辑 EhViewer')
  expect(dialog().text()).not.toContain('无法核实旧导出库')
  await click('重试清理旧导出库')
  expect(call).toHaveBeenLastCalledWith(expect.any(String), 'test-batch', 'history:new', true)
})

it('缺少导出文件或清单详情时不能提前确认', async () => {
  await flushPromises()
  call.mockResolvedValue({ ...selection, exportName: '' })
  await click('核对清单')
  expect(panel.get('footer .primary').attributes('disabled')).toBeDefined()
  call.mockResolvedValue({ ...selection, books: [] })
  await vi.advanceTimersByTimeAsync(1250)
  expect(panel.get('footer .primary').attributes('disabled')).toBeDefined()
  expect(call.mock.calls.some(([, , action]) => action === 'allow')).toBe(false)
})

it('重试、暂停和终止不沿用上次完成数量，旧导出库清理提醒独立保留', async () => {
  await flushPromises()
  const done = { ...selection, state: 'done', failed: 1, succeeded: 2, exportReady: true, exportBytes: 8192,
    warning: '下载目录中可识别 2 本漫画', historyPending: true, historyKey: 'last', previousExport: '/previous.db' }
  call.mockResolvedValue(done)
  await click('核对清单')
  expect(dialog().text()).toContain(done.warning)
  expect(dialog().text()).toContain('副本待清理')
  for (const state of ['ready', 'paused', 'stopped']) {
    call.mockResolvedValue({ ...done, state })
    await vi.advanceTimersByTimeAsync(1250)
    expect(dialog().text()).not.toContain(done.warning)
    expect(dialog().text()).toContain('重试清理旧导出库')
  }
  call.mockResolvedValue({ ...done, state: 'stopped', historyPending: false })
  await vi.advanceTimersByTimeAsync(1250)
  await click('关闭')
  expect(panel.get('aside').text()).toContain('查看进度')
  expect(panel.get('aside').text()).not.toContain('查看提醒')
})

it('失败重试结束后只展示新计算的数量提醒', async () => {
  await flushPromises()
  const done = { ...selection, state: 'done', failed: 1, succeeded: 2, exportReady: true,
    warning: '下载目录中可识别 2 本漫画' }
  call.mockResolvedValue(done)
  await click('核对清单')
  expect(dialog().text()).toContain(done.warning)
  call.mockResolvedValue({ ...done, state: 'ready' })
  await vi.advanceTimersByTimeAsync(1250)
  expect(dialog().text()).not.toContain(done.warning)
  const current = { ...done, failed: 0, succeeded: 3, warning: '下载目录中可识别 3 本漫画' }
  call.mockResolvedValue(current)
  await vi.advanceTimersByTimeAsync(1250)
  expect(dialog().text()).toContain(current.warning)
  expect(dialog().text()).not.toContain(done.warning)
})

it('已切换导出库的暂停批次，确认终止时明确保留切换和逐本结果', async () => {
  await flushPromises()
  call.mockResolvedValue({ ...selection, state: 'paused', exportReady: true, exportBytes: 8192, succeeded: 1 })
  await click('核对清单')
  await click('终止本批')
  expect(dialog().text()).toContain('已切换的导出库和已提交的漫画会保留')
  expect(dialog().text()).toContain('导出库已更新')
  expect(dialog().text()).toContain('成功 1 本')
})

it('终止须再次确认，成功和清理分开，只有双方确认才算全部清理', async () => {
  await flushPromises()
  const progress = { ...selection, state: 'paused', succeeded: 1, failed: 1, dirty: true, current: '11' }
  call.mockResolvedValue(progress)
  await click('核对清单')
  expect(panel.emitted('received')).toHaveLength(1)
  await click('终止本批')
  expect(dialog().text()).toContain('成功 1 本　失败 1 本　未处理 1 本')
  await click('取消')
  expect(call.mock.calls.some(([, , action]) => action === 'stop')).toBe(false)
  await click('终止本批')
  const stopped = { ...progress, state: 'stopped' }
  call.mockResolvedValue(stopped)
  await click('确认终止')
  expect(call).toHaveBeenLastCalledWith(expect.any(String), 'test-batch', 'stop', true)
  expect(dialog().text()).toContain('电脑暂存待清理')
  call.mockResolvedValue({ ...stopped, dirty: false })
  await click('重试清理')
  expect(dialog().text()).toContain('等待手机确认清理')
  expect(dialog().text()).not.toContain('两端暂存均已清理')
  call.mockResolvedValue({ ...stopped, dirty: false, phoneClean: true })
  await vi.advanceTimersByTimeAsync(1300)
  expect(dialog().text()).toContain('两端暂存均已清理')
})

it.each(['done', 'stopped'])('%s 时区分离线与原授权失效，未获手机回执不宣称已清理', async state => {
  await flushPromises()
  const ended = { ...selection, state, offline: true, succeeded: 1 }
  call.mockResolvedValue(ended)
  await click('核对清单')
  expect(dialog().text()).toContain('等待手机确认清理')
  expect(dialog().text()).toContain('重新连接')
  call.mockResolvedValue({ ...ended, phoneRevoked: true })
  await vi.advanceTimersByTimeAsync(1250)
  expect(dialog().text()).toContain('原授权已失效')
  expect(dialog().text()).toContain('请在原手机上核实')
  expect(dialog().text()).not.toMatch(/等待手机|重新连接|两端暂存均已清理/)
  expect(dialog().text()).toContain('成功 1 本')
})

function observeCovers() {
  type Entry = { target: HTMLElement; isIntersecting: boolean }
  const observed = new Map<HTMLElement, (entries: Entry[]) => void>()
  vi.stubGlobal('IntersectionObserver', class {
    constructor(private callback: (entries: Entry[]) => void) {}
    observe(target: HTMLElement) { observed.set(target, this.callback) }
    disconnect() {
      for (const [target, callback] of observed) if (callback === this.callback) observed.delete(target)
    }
  })
  return async (...visible: string[]) => {
    for (const callback of new Set(observed.values())) {
      callback([...observed].filter(([, fn]) => callback === fn).map(([target]) => ({
        target, isIntersecting: visible.some(gid => target.closest('li')!.textContent!.includes('GID ' + gid + ' ·')),
      })))
    }
    await flushPromises()
  }
}
const phoneCalls = () => call.mock.calls.filter(([method]) => method.endsWith('.EHPhoneCovers')).map(([, ...args]) => args)
const localCover = 'data:image/jpeg;base64,YQ=='
const phoneCover = 'data:image/jpeg;base64,Yg=='

it('接收确认时显示可见的待同步、仅建档和补回原件缩略图', async () => {
  const show = observeCovers()
  call.mockImplementation(async (method: string) => {
    if (method.endsWith('.EHCover')) return localCover
    if (method.endsWith('.EHPhoneCovers')) return { '11': phoneCover, '33': phoneCover }
    return selection
  })
  await flushPromises()
  await click('核对清单')
  expect(dialog().text()).toContain('仅建档从电脑取图')
  expect(phoneCalls()).toEqual([])
  await show('11', '22', '33')
  expect(panel.findAll('li img').map(img => img.attributes('src'))).toEqual([phoneCover, localCover, phoneCover])
  expect(call).toHaveBeenCalledWith(expect.stringMatching(/\.EHCover$/), selection.batch, '22')
  expect(phoneCalls()).toEqual([[selection.batch, ['11', '33']], [selection.batch, []]])
  await panel.get('li img').trigger('error')
  expect(panel.findAll('li img')).toHaveLength(2)
  await vi.advanceTimersByTimeAsync(3000)
  expect(phoneCalls()).toHaveLength(2)
  expect(panel.get('footer .primary').attributes('disabled')).toBeUndefined()
})

async function openWithPendingCover(firstCover: string) {
  const show = observeCovers()
  let resolve!: (covers: Record<string, string>) => void
  const delayed = new Promise<Record<string, string>>(done => { resolve = done })
  call.mockImplementation(async (method: string, _batch: string, gids: string[]) => {
    if (!method.endsWith('.EHPhoneCovers')) return selection
    if (gids.includes('11')) return { '11': firstCover }
    return gids.length ? delayed : {}
  })
  await flushPromises()
  await click('核对清单')
  await show('11', '33')
  await vi.advanceTimersByTimeAsync(1000)
  return { show, resolve }
}

it('只轮询尚未就绪的可见缩略图，缺图不重试，移出视野后忽略迟到结果', async () => {
  const { show, resolve } = await openWithPendingCover('')
  expect(phoneCalls()).toEqual([[selection.batch, ['11', '33']], [selection.batch, ['33']]])
  await show('11')
  expect(phoneCalls().at(-1)).toEqual([selection.batch, []])
  resolve({ '33': phoneCover })
  await vi.advanceTimersByTimeAsync(2000)
  expect(panel.find('li img').exists()).toBe(false)
  expect(phoneCalls()).toHaveLength(3)
  await show('11', '33')
  expect(phoneCalls().at(-2)).toEqual([selection.batch, ['33']])
  expect(panel.get('li img').attributes('src')).toBe(phoneCover)
})

it('页面隐藏时撤回手机缩略图请求，恢复后只补取仍可见且未加载的图', async () => {
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  const { show, resolve } = await openWithPendingCover(phoneCover)
  expect(phoneCalls().at(-1)).toEqual([selection.batch, ['33']])
  hidden.mockReturnValue(true)
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  expect(phoneCalls().at(-1)).toEqual([selection.batch, []])
  resolve({ '33': phoneCover })
  await show('11', '33')
  await vi.advanceTimersByTimeAsync(2000)
  expect(panel.findAll('li img')).toHaveLength(1)
  hidden.mockReturnValue(false)
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  await show('11')
  expect(phoneCalls()).toHaveLength(3)
  await show('11', '33')
  expect(phoneCalls().at(-2)).toEqual([selection.batch, ['33']])
  expect(panel.findAll('li img')).toHaveLength(2)
})

it('换批或关闭确认页时撤回请求，同一 GID 不复用旧批次的结果，接收成功后改取电脑图', async () => {
  const show = observeCovers()
  let current = selection
  call.mockImplementation(async (method: string, batch: string) => {
    if (method.endsWith('.EHCover')) return localCover
    if (method.endsWith('.EHPhoneCovers')) return batch === selection.batch ? { '11': phoneCover } : {}
    return current
  })
  await flushPromises()
  await click('核对清单')
  await show('11', '33')
  expect(panel.get('li img').attributes('src')).toBe(phoneCover)
  current = { ...selection, batch: 'next' }
  await vi.advanceTimersByTimeAsync(1250)
  expect(phoneCalls().at(-1)).toEqual([selection.batch, []])
  expect(panel.find('li img').exists()).toBe(false)
  await show('11')
  expect(phoneCalls().at(-1)).toEqual(['next', ['11']])
  await panel.get('[aria-label="关闭同步详情"]').trigger('click')
  expect(phoneCalls().at(-1)).toEqual(['next', []])
  const count = phoneCalls().length
  current = { ...current, state: 'ready', succeeded: 1,
    books: selection.books.map(book => ({ ...book, result: book.gid === '11' ? '成功' : '未处理' })) }
  await vi.advanceTimersByTimeAsync(1300)
  await click('查看进度')
  await show('11', '22', '33')
  expect(phoneCalls()).toHaveLength(count)
  expect(panel.findAll('li img').map(img => img.attributes('src'))).toEqual([localCover, localCover])
})

it('上千本可按标题和 GID 筛选，翻页和搜索及时撤回旧的缩略图请求', async () => {
  const show = observeCovers()
  const books = Array.from({length: 1300}, (_, i) => ({
    gid: String(i+5000), title: i === 1272 ? '最后一本合成样本' : '样本' + i,
    kind: i === 1272 ? 'register' : 'new', result: '未处理',
  }))
  call.mockImplementation(async (method: string) => {
    if (method.endsWith('.EHCover')) return localCover
    if (method.endsWith('.EHPhoneCovers')) return {}
    return { ...selection, total: books.length, books }
  })
  await flushPromises()
  await click('核对清单')
  expect(panel.findAll('li')).toHaveLength(25)
  await show('5001', '5002')
  expect(phoneCalls()).toEqual([[selection.batch, ['5001', '5002']]])
  await click('下一页')
  expect(phoneCalls().at(-1)).toEqual([selection.batch, []])
  expect(dialog().text()).toContain('GID 5025')
  await panel.get('input[inputmode=numeric]').setValue('52')
  await click('跳转')
  expect(panel.findAll('li')).toHaveLength(25)
  expect(dialog().text()).toContain('GID 6299')
  await show('6299')
  expect(phoneCalls().at(-1)).toEqual([selection.batch, ['6299']])
  const search = panel.get('input[type=search]')
  await search.setValue('合成样本')
  expect(panel.findAll('li')).toHaveLength(1)
  expect(dialog().text()).toContain('GID 6272')
  expect(phoneCalls().at(-1)).toEqual([selection.batch, []])
  expect(call.mock.calls.some(([method]) => method.endsWith('.EHCover'))).toBe(false)
  await show('6272')
  expect(call).toHaveBeenLastCalledWith(expect.stringMatching(/\.EHCover$/), selection.batch, '6272')
  expect(panel.find('li img').exists()).toBe(true)
  await search.setValue('ehv:6080')
  expect(panel.findAll('li')).toHaveLength(1)
  expect(dialog().text()).toContain('GID 6080')
  expect(panel.find('li img').exists()).toBe(false)
})

it('同步记录出现单独读错时可立即重试加载', async () => {
  await flushPromises()
  call.mockRejectedValueOnce(new Error('电脑无法核实上次同步记录'))
  window.dispatchEvent(new Event('ucm:eh-sync'))
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toContain('无法核实')
  await click('重试加载')
  expect(call).toHaveBeenCalledWith(expect.stringMatching(/\.Retry$/))
  expect(panel.find('[role=alert]').exists()).toBe(false)
  expect(dialog().text()).toContain('GID 22')
})

it('跳页后切换失败筛选回到第一页，失败结果缩减后回到有效页', async () => {
  await flushPromises()
  const books = Array.from({length: 1300}, (_, i) => ({
    gid: String(i + 5000), title: '合成样本', kind: 'new', result: i % 2 ? '失败' : '成功',
  }))
  call.mockResolvedValue({ ...selection, state: 'ready', failed: 650, succeeded: 650, total: books.length, books })
  await click('核对清单')
  const field = panel.get('input[inputmode=numeric]')
  await field.setValue('51')
  await field.trigger('keydown', {key: 'Enter'})
  expect(dialog().text()).toContain('GID 6250')
  await panel.get('input[type=checkbox]').setValue(true)
  expect(panel.findAll('li')[0].text()).toContain('GID 5001')
  await field.setValue('100')
  await click('跳转')
  expect(dialog().text()).toContain('GID 6299')
  call.mockResolvedValue({ ...selection, state: 'ready', failed: 1, books: books.slice(0, 2) })
  await vi.advanceTimersByTimeAsync(1300)
  expect(panel.findAll('li')).toHaveLength(1)
  expect(panel.find('input[inputmode=numeric]').exists()).toBe(false)
})
