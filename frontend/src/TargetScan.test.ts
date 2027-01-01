import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import App from './App.vue'
import SourceCandidates from './SourceCandidates.vue'
import { dialogs, service } from './bridge'
import './test/dialog'

const { invoke, subscribe } = vi.hoisted(() => ({ invoke: vi.fn(), subscribe: vi.fn() }))
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: invoke }, Events: { On: subscribe } }))

const book = {
  gid: 'ehv:101', title: '', final_title: '四季 2-3', status: 'packed', tags: [], notes: '',
  is_special: false, target_folder: '作者', source_path: '', source_exists: false, packed_path: '作者/四季/2-3.cbz',
  series: [{ id: 1, name: '四季', chapter: '2-3' }],
}
const page = {
  name: '工作库.db', writable: true, total: 1, page: 1, page_size: 20, items: [book],
  stats: { total: 1, pending: 0, organized: 0, packed: 1, error: 0 },
}
const scan = { task_id: 'T', phase: 'target_scanning' }
const runningScan = { ...scan, status: 'running', current: 2, total: 6 }

function expectTargetScan(app: VueWrapper) {
  expect(invoke).toHaveBeenCalledWith(service + '.StartTargetScan')
  const bar = app.get('[aria-label="后台任务"]')
  expect(bar.text()).toContain('扫描目标书库')
  expect(bar.text()).toContain('2 / 6')
  return bar
}

function button(app: Pick<VueWrapper, 'findAll'>, name: string) {
  const found = app.findAll('button').find(b => b.text() === name)
  expect(found, name).toBeDefined()
  return found!
}
async function click(app: Pick<VueWrapper, 'findAll'>, name: string) {
  await button(app, name).trigger('click')
  await flushPromises()
}

async function restoreFromCBZ(app: VueWrapper) {
  const menu = app.get('#library-tools')
  expect(menu.isVisible()).toBe(false)
  await click(app, '更多工具')
  const restore = menu.findAll('button').find(b => b.text().startsWith('从 CBZ 恢复'))!
  expect(restore.text()).toContain('扫描目标书库')
  expect(restore.isVisible()).toBe(true)
  await restore.trigger('click')
  await flushPromises()
  expect(menu.isVisible()).toBe(false)
  return restore
}

beforeEach(() => {
  vi.resetAllMocks()
  subscribe.mockReturnValue(() => {})
})

it.each(['关闭', '从 CBZ 恢复'])('仅在保存成功且书库变更后提醒，由用户选择「%s」', async action => {
  const configure = vi.fn()
    .mockRejectedValueOnce(new Error('书库不可用'))
    .mockResolvedValueOnce(page)
    .mockResolvedValueOnce({ ...page, library_changed: true })
  invoke.mockImplementation(async (method: string, id?: string) => {
    switch (method) {
      case service + '.Resume':
      case service + '.Search': return page
      case service + '.Settings': return { database: '/sample/work.db', kavita_library: '/sample/library' }
      case dialogs + '.AppVersion': return 'dev'
      case service + '.Configure': return configure()
      case service + '.StartTargetScan': return 'T'
      case service + '.TaskProgress': return id ? runningScan : { task_id: '' }
      default: throw new Error(method)
    }
  })
  const app = mount(App)
  const reminder = '[aria-label="书库变更提醒"]'
  async function save(path: string) {
    await app.get('input[aria-label="书库"]').setValue(path)
    await app.get('dialog form').trigger('submit')
    await flushPromises()
  }
  await flushPromises()
  await click(app, '设置')
  await save('/sample/invalid')
  expect(app.get('dialog [role=alert]').text()).toContain('书库不可用')
  expect(app.find(reminder).exists()).toBe(false)
  await save('/sample/library/.')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(app.find(reminder).exists()).toBe(false)

  await click(app, '设置')
  await save('/sample/moved')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartTargetScan')
  await click(app.get(reminder), action)
  expect(app.find(reminder).exists()).toBe(false)
  if (action === '关闭') {
    expect(invoke).not.toHaveBeenCalledWith(service + '.StartTargetScan')
  } else {
    expectTargetScan(app)
  }
  app.unmount()
})

it('首次打开空库且未设置目标时区分 UCM 备份和 CBZ 的恢复路径', async () => {
  invoke.mockImplementation(async (method: string) => {
    switch (method) {
      case service + '.Settings': return { database: '/sample/workspace.db', kavita_library: '' }
      case service + '.Resume': return { ...page, total: 0, items: [], stats: { ...page.stats, total: 0, packed: 0 } }
      case service + '.TaskProgress': return { task_id: '' }
      default: throw new Error(method)
    }
  })
  const app = mount(App)
  await flushPromises()
  const list = app.get('[aria-label="漫画列表"]')
  expect(list.text()).toContain('设置 → 备份与恢复')
  expect(list.text()).toContain('先在「设置」中选择目标书库')
  expect(list.text()).toContain('更多工具 → 从 CBZ 恢复')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartTargetScan')
  app.unmount()
})

it('只有书库时手动发现 CBZ，浏览不受影响，按扫描结果刷新列表并区分发现与完整校验', async () => {
  invoke.mockImplementation(async (method: string, id?: string) => {
    switch (method) {
      case service + '.Settings': return { database: '/sample/work.db', kavita_library: '/sample/library' }
      case service + '.Resume': return { ...page, total: 0, items: [], stats: { ...page.stats, total: 0, packed: 0 } }
      case service + '.TaskProgress': return id ? runningScan : { task_id: '' }
      case service + '.StartTargetScan': return 'T'
      case service + '.TaskSeen': return true
      case service + '.Search': return page
      case service + '.Detail': return book
      default: throw new Error(method)
    }
  })
  const app = mount(App, { attachTo: document.body })
  await flushPromises()
  expect(app.text()).toContain('工作库中还没有漫画')
  expect(app.text()).toContain('在「更多工具」中选择「从 CBZ 恢复」')
  expect(app.get('[aria-label="漫画列表"]').text()).not.toContain('备份与恢复')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartTargetScan')
  const restore = await restoreFromCBZ(app)
  const bar = expectTargetScan(app)
  expect(restore.element.matches(':disabled')).toBe(true)
  expect(button(app, '设置').element.matches(':disabled')).toBe(false)
  for (const name of ['漫画来源', '添加漫画来源', '更多工具', '深度扫描', '批量打包', '只读打开…']) {
    expect(button(app, name).element.matches(':disabled'), name).toBe(true)
  }
  expect(button(app, '搜索').element.matches(':disabled')).toBe(false)
  subscribe.mock.calls[0][1]({ data: { ...scan, status: 'completed', result: {
    total: 6, verified: 1, new: 1, moved: 0, missing: 0, unverified: 1, review: 5,
    warnings: ['社团/春.cbz 缺少 ComicInfo.xml', '社团/夏 无法访问'],
  } } })
  await flushPromises()
  for (const label of ['发现 6', '完整校验通过 1', '恢复或补录 1', '跟随移动 0', '缺包 0', '未核验 1', '需核对 5']) {
    expect(bar.text()).toContain(label)
  }
  expect(bar.text()).not.toContain('清理')
  expect(bar.get('details').text()).toContain('社团/春.cbz 缺少 ComicInfo.xml')
  expect(button(app, '更多工具').element.matches(':disabled')).toBe(false)
  expect(restore.element.matches(':disabled')).toBe(false)
  await click(app, book.final_title)
  expect(app.get('aside').text()).toContain('已入库')
  expect(app.get('aside').text()).toContain(book.packed_path)
  expect(app.get('aside').text()).not.toContain('原标题')
  expect(app.get('aside').text()).toContain('未关联下载源')
  app.unmount()
})

it.each(['scanning', 'deep_scanning'])('%s 发现内容不同的同号原件，取消保持无源，逐本确认后刷新详情且保留草稿', async phase => {
  const source = { gid: book.gid, source_path: '/下载/101-四季', reason: '附件内容与 CBZ 不一致', fingerprint: 'abcd' }
  let linked = false
  invoke.mockImplementation(async (method: string, arg?: unknown) => {
    switch (method) {
      case service + '.Settings': return { database: '/sample/work.db', kavita_library: '/sample/library' }
      case service + '.Resume':
      case service + '.Search': return page
      case service + '.TaskProgress': return { task_id: 'S', phase, status: 'completed', result: {
        total: 1, new: 0, updated: 0, removed: 0, stale_packed: 0, restored_packed: 0, source_candidates: [source],
      } }
      case service + '.TaskSeen': return true
      case service + '.Detail': return linked ? { ...book, source_path: source.source_path, source_exists: true } : book
      case service + '.ConfirmSource':
        expect(arg).toEqual(source)
        linked = true
        return
      default: throw new Error(method)
    }
  })
  const app = mount(App)
  await flushPromises()
  await click(app, book.final_title)
  await click(app, '编辑')
  await app.get('[aria-label="备注"]').setValue('草稿')
  const bar = app.get('[aria-label="后台任务"]')
  for (const value of [book.gid, source.source_path, source.reason]) expect(bar.text()).toContain(value)
  await click(app, '核对原件')
  const dialog = app.get('dialog[open]')
  for (const value of [book.gid, source.source_path, source.reason, '重新打包', '图片和附件']) expect(dialog.text()).toContain(value)
  await click(app, '取消')
  expect(linked).toBe(false)
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(app.get('aside').text()).toContain('未关联下载源')
  await click(app, '核对原件')
  await click(app, '确认接回')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(bar.text()).toContain('已接回')
  expect(app.get('aside').text()).toContain(source.source_path)
  expect(app.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('草稿')
  app.unmount()
})

it('候选原件全量排序后跳页，确认接回的编号、路径和指纹保持对应', async () => {
  const candidates = Array.from({ length: 26 }, (_, i) => ({
    gid: 'ehv:' + i, source_path: '/下载/作品' + (26 - i), reason: '内容变化', fingerprint: '指纹' + i,
  }))
  const view = mount(SourceCandidates, { props: { candidates, disabled: false } })
  expect(view.findAll('li')).toHaveLength(25)
  await view.get('[aria-label="候选原件排序字段"]').setValue('source_path')
  expect(view.get('li').text()).toContain('ehv:25 · /下载/作品1')
  await view.get('[aria-label="候选原件页码"]').setValue('2')
  await click(view, '跳转')
  expect(view.findAll('li')).toHaveLength(1)
  await click(view, '核对原件')
  expect(view.get('dialog[open]').text()).toContain(candidates[0].source_path)
  await click(view, '确认接回')
  expect(invoke).toHaveBeenCalledExactlyOnceWith(service + '.ConfirmSource', candidates[0])
  expect(view.get('li').text()).toContain('已接回')
  await view.get('[aria-label="候选原件排序字段"]').setValue('connected')
  await view.get('[aria-label="候选原件切换排序方向"]').trigger('click')
  expect(view.get('li').text()).toContain('已接回')
  expect(view.get('li').text()).toContain(candidates[0].gid)
  view.unmount()
})

it('复扫期间可继续输入草稿，提交失败后仍能修改，不显示成功汇总', async () => {
  invoke.mockImplementation(async (method: string, id?: string) => {
    switch (method) {
      case service + '.Settings': return { database: '/sample/work.db', kavita_library: '/sample/library' }
      case service + '.Resume':
      case service + '.Search': return page
      case service + '.Detail': return book
      case service + '.TaskProgress': return id ? { ...scan, status: 'running' } : { task_id: '' }
      case service + '.StartTargetScan': return 'T'
      case service + '.TaskSeen': return true
      default: throw new Error(method)
    }
  })
  const app = mount(App, { attachTo: document.body })
  await flushPromises()
  await click(app, book.final_title)
  await click(app, '编辑')
  await restoreFromCBZ(app)
  await app.get('[aria-label="备注"]').setValue('复扫中的草稿')
  expect(button(app, '保存修改').element.matches(':disabled')).toBe(true)
  subscribe.mock.calls[0][1]({ data: { ...scan, status: 'failed', message: '提交失败' } })
  await flushPromises()
  const bar = app.get('[aria-label="后台任务"]')
  expect(bar.get('[role=alert]').text()).toContain('扫描目标书库失败 · 提交失败')
  expect(bar.text()).not.toContain('校验通过')
  expect(app.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('复扫中的草稿')
  expect(button(app, '保存修改').element.matches(':disabled')).toBe(false)
  app.unmount()
})

it('连续更改再清空目标目录会移除旧提醒，等待路径期间也不能打包或扫描书库', async () => {
  let release!: () => void
  const wait = new Promise<void>(resolve => { release = resolve })
  let saved = { database: '/sample/work.db', kavita_library: '/old', ehviewer_download: '' }
  invoke.mockImplementation(async (method: string, req: { paths: typeof saved }) => {
    switch (method) {
      case service + '.Resume':
      case service + '.Search': return page
      case service + '.Settings': await wait; return { ...saved }
      case dialogs + '.AppVersion': return 'dev'
      case service + '.Configure':
        saved = { ...req.paths }
        return { ...page, library_changed: !!saved.kavita_library }
      case service + '.TaskProgress': return { task_id: '' }
      case service + '.LocalSources': return []
      default: throw new Error(method)
    }
  })
  const app = mount(App, { attachTo: document.body })
  await flushPromises()
  expect(button(app, '批量打包').element.matches(':disabled')).toBe(true)
  expect(app.get('#library-tools button').element.matches(':disabled')).toBe(true)
  release()
  await flushPromises()
  expect(button(app, '批量打包').element.matches(':disabled')).toBe(false)
  const saveTarget = async (value: string) => {
    await click(app, '设置')
    await app.get('[aria-label="书库"]').setValue(value)
    await click(app, '保存设置')
  }
  await saveTarget('/new')
  expect(app.get('header').text()).toContain('目标目录 · /new')
  expect(button(app, '从 CBZ 恢复')).toBeDefined()
  await saveTarget('')
  expect(app.find('[aria-label="书库变更提醒"]').exists()).toBe(false)
  expect(button(app, '批量打包').element.matches(':disabled')).toBe(true)
  expect(app.get('#library-tools button').element.matches(':disabled')).toBe(true)
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartTargetScan')
  app.unmount()
})
