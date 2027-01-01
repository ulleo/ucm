import { shallowMount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { dialogs, enableActionLogging, service } from './bridge'
import { openLibrary, packManga, saveManga, searchByTag, searchManga, searchSorted } from './library'
import { appVersion, configure, revealPacked, revealPackedGroup, selectPath, syncTags, type Setup } from './settings'
import { startDeepScan, startDeepScanWithWebP, startScan, taskProgress } from './taskApi'
import { updateSeries } from './series'
import { remoteState, setPassword } from './remote'
import LibraryBrowser from './LibraryBrowser.vue'

const { invoke, log } = vi.hoisted(() => ({ invoke: vi.fn(), log: vi.fn() }))
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: (method: string, ...args: unknown[]) =>
    method === dialogs + '.RecordAction' ? log(...args) : invoke(method, ...args) },
}))

beforeEach(() => {
  vi.resetAllMocks()
  invoke.mockResolvedValue(undefined)
  enableActionLogging()
})
afterEach(() => { vi.useRealTimers() })

it('未启用记录时直接返回原生调用', async () => {
  vi.resetModules()
  const { Call } = await import('./bridge')
  const request = Promise.resolve('原值')
  invoke.mockReturnValueOnce(request)
  expect(Call.ByName(service + '.Search', 1, '标题', '')).toBe(request)
  expect(log).not.toHaveBeenCalled()
})

it('只记录方法、结果和耗时，不传搜索词、返回内容、路径或网络设置', async () => {
  vi.useFakeTimers()
  const result = { name: '私人库.db', items: [{ title: '秘密' }] }
  invoke.mockResolvedValueOnce(result)
  const query = searchManga(1, '搜索词', 'packed')
  vi.advanceTimersByTime(7)
  expect(await query).toBe(result)
  expect(invoke).toHaveBeenCalledWith(service + '.Search', 1, '搜索词', 'packed')
  for (const mode of ['create', 'import', 'open', 'save', '/private/path']) {
    await configure({ mode, cookie: '机密', paths: { database: '/private/work.db' } } as Setup)
  }
  expect(log.mock.calls).toEqual([
    ['Search', 'ok', 7], ['Configure.create', 'ok', 0], ['Configure.import', 'ok', 0],
    ['Configure.open', 'ok', 0], ['Configure.save', 'ok', 0],
  ])
})

it('点标签仅发送分类和原名作为匹配条件，操作记录不含标签内容', async () => {
  const tag = { namespace: 'artist', name: 'alpha', display_name: '甲', id: 5, origin: 'manual' }
  await searchByTag(2, tag, 'packed')
  expect(invoke.mock.calls).toEqual([[service + '.SearchByTag', 2, { namespace: 'artist', name: 'alpha' }, 'packed']])
  expect(log.mock.calls).toEqual([['SearchByTag', 'ok', expect.any(Number)]])
})

it('排序查询同时传递筛选条件和页码，日志仅记录查询动作', async () => {
  const order = { key: 'title', descending: true }
  const tag = { namespace: 'artist', name: 'alpha' }
  await searchSorted(3, '春', '', '', undefined, order)
  await searchSorted(1, '', 'packed', 'disk', tag, order)
  expect(invoke.mock.calls).toEqual([
    [service + '.SearchSorted', 3, '春', '', '', null, order],
    [service + '.SearchSorted', 1, '', 'packed', 'disk', tag, order],
  ])
  expect(log.mock.calls).toEqual(Array(2).fill(['SearchSorted', 'ok', expect.any(Number)]))
})

it('单本和系列打开包所在目录，分类打开一级分组，两者只向桌面传作品编号', async () => {
  await revealPacked('ehv:1')
  await revealPackedGroup('ehv:1')
  expect(invoke.mock.calls).toEqual([
    [dialogs + '.RevealPacked', 'ehv:1'],
    [dialogs + '.RevealPackedGroup', 'ehv:1'],
  ])
  expect(log).toHaveBeenLastCalledWith('RevealPackedGroup', 'ok', expect.any(Number))
})

it('通过桌面接口直接获取版本，无需提供工作库信息', async () => {
  invoke.mockResolvedValueOnce('0.2.0-preview.3')
  expect(await appVersion()).toBe('0.2.0-preview.3')
  expect(invoke.mock.calls).toEqual([[dialogs + '.AppVersion']])
})

it('远程阅读不记录成功的状态轮询、密码、设备或校验码', async () => {
  invoke.mockResolvedValue({ code: 'ABCD-1234-ABCD-1234-ABCD', devices: [{ name: '安卓手机' }] })
  await remoteState()
  await setPassword('访问密码')
  expect(log.mock.calls).toEqual([['SetPassword', 'ok', expect.any(Number)]])
})

it('EhViewer 快速扫描和两种深度扫描分别调用对应的无参数任务入口', async () => {
  await startScan()
  await startDeepScan()
  await startDeepScanWithWebP()
  expect(invoke.mock.calls).toEqual([[service + '.StartScan'], [service + '.StartDeepScan'], [service + '.StartDeepScanWithWebP']])
})

it('单本打包只在本次明确强制转换时切换接口，保留原图仍记录为部分成功', async () => {
  invoke.mockResolvedValue({ skipped: ['第 1 页已保留原图'] })
  await packManga('local:1', true)
  await packManga('local:1')
  expect(invoke.mock.calls).toEqual([[service + '.PackForceColor', 'local:1'], [service + '.Pack', 'local:1']])
  expect(log.mock.calls).toEqual([['PackForceColor', 'partial', expect.any(Number)], ['Pack', 'partial', expect.any(Number)]])
})

it('区分主动取消、部分成功和轮询故障，略过成功的轮询', async () => {
  invoke.mockResolvedValueOnce(null).mockResolvedValueOnce('')
    .mockResolvedValueOnce({ errors: ['不存在 /private/tags.json'] })
    .mockResolvedValueOnce({ status: 'running' }).mockRejectedValueOnce(new Error('工作库正忙'))
  await openLibrary()
  await selectPath('directory')
  await syncTags()
  await taskProgress('任务编号')
  await expect(taskProgress('任务编号')).rejects.toThrow('工作库正忙')
  expect(log.mock.calls).toEqual([
    ['Open', 'cancelled', expect.any(Number)], ['Select', 'cancelled', expect.any(Number)],
    ['SyncTags', 'partial', expect.any(Number)], ['TaskProgress', 'busy', expect.any(Number)],
  ])
})

it('日志写入挂起、拒绝或同步抛错都不改变原调用结果和异常', async () => {
  const failure = new Error('名称冲突 /private/book.cbz')
  const result = { title: '原题' }
  log.mockReturnValueOnce(new Promise(() => {})).mockRejectedValueOnce(new Error('日志写入失败'))
    .mockImplementationOnce(() => { throw new Error('日志接口不可用') })
  invoke.mockResolvedValueOnce(result).mockRejectedValueOnce(failure).mockResolvedValueOnce(result)
  const save = () => saveManga('ehv:123', { title: '新题' })
  expect(await save()).toBe(result)
  await expect(updateSeries(2, '系列名')).rejects.toBe(failure)
  expect(await save()).toBe(result)
  expect(log.mock.calls).toEqual([
    ['SaveManga', 'ok', expect.any(Number)], ['UpdateSeries', 'conflict', expect.any(Number)],
    ['SaveManga', 'ok', expect.any(Number)],
  ])
})

it('错误只记录分类，分类本身异常时仍原样抛出', async () => {
  const cases = [
    ['permission denied', 'permission'], ['漫画不存在', 'not_found'], ['名称无效', 'invalid'],
    ['网络请求失败', 'network'], ['database error', 'database'], ['no space left on device', 'disk_full'],
    ['未知错误', 'error'],
  ]
  for (const [message, outcome] of cases) {
    const error = new Error(message + ' /private/book.cbz')
    invoke.mockRejectedValueOnce(error)
    await expect(openLibrary()).rejects.toBe(error)
    expect(log).toHaveBeenLastCalledWith('Open', outcome, expect.any(Number))
  }
  const broken = Object.defineProperty(new Error(), 'message', { get() { throw new Error('不可读取') } })
  invoke.mockRejectedValueOnce(broken)
  await expect(openLibrary()).rejects.toBe(broken)
})

it('窗口异常只记录固定名称，不吞掉事件或写入异常原文', () => {
  const error = new ErrorEvent('error', { message: '私人标题', cancelable: true })
  const rejection = Object.assign(new Event('unhandledrejection', { cancelable: true }), { reason: '/private' })
  expect(window.dispatchEvent(error)).toBe(true)
  expect(window.dispatchEvent(rejection)).toBe(true)
  expect(log.mock.calls).toEqual([['WindowError', 'error', 0], ['UnhandledRejection', 'error', 0]])
})

it('切换视图只记录视图名，一轮树筛选只记录一次且不含输入内容', async () => {
  vi.useFakeTimers()
  const app = shallowMount(LibraryBrowser, { props: { initial: {
    name: '私人库.db', page: 1, page_size: 20, total: 0, items: [],
    stats: { total: 0, pending: 0, organized: 0, packed: 0, error: 0 },
  } } })
  const [list, tree] = app.findAll('[aria-label="浏览方式"] button')
  await tree.trigger('click')
  await app.get('[aria-label="搜索目录树"]').setValue('私人标题')
  vi.advanceTimersByTime(200)
  await app.get('[aria-label="目录树状态"]').setValue('pending')
  vi.advanceTimersByTime(200)
  expect(log).toHaveBeenCalledTimes(1)
  vi.advanceTimersByTime(100)
  await list.trigger('click')
  expect(log.mock.calls).toEqual([['TreeView', 'ok', 0], ['TreeFilter', 'ok', 0], ['ListView', 'ok', 0]])
  app.unmount()
})
