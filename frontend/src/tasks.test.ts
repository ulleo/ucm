import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import App from './App.vue'
import './test/dialog'

const api = vi.hoisted(() => ({
  repackCandidates: vi.fn(), startBatchRepack: vi.fn(), revealPacked: vi.fn(), revealPackedGroup: vi.fn(),
  resume: vi.fn(), currentPaths: vi.fn(), configure: vi.fn(), getDetail: vi.fn(), getCover: vi.fn(async () => ''), searchManga: vi.fn(),
  openLibrary: vi.fn(), loadTree: vi.fn(), startBatchPack: vi.fn(), startPackAll: vi.fn(), startFetchTags: vi.fn(),
  startScan: vi.fn(), startDeepScan: vi.fn(), startDeepScanWithWebP: vi.fn(), taskProgress: vi.fn(), taskSeen: vi.fn(),
  getSeries: vi.fn(), saveManga: vi.fn(), packManga: vi.fn(), setTagManual: vi.fn(), setChapter: vi.fn(),
}))
vi.mock('./settings', () => ({ ...api, appVersion: async () => 'dev' }))
vi.mock('./library', () => api)
vi.mock('./local', () => ({ localSources: async () => [], pendingLocalPreview: async () => null }))
vi.mock('./taskApi', () => api)
vi.mock('./series', () => api)

const listeners = new Set<(event: { data: unknown }) => void>()
vi.mock('@wailsio/runtime', () => ({
  Events: {
    On(name: string, listener: (event: { data: unknown }) => void) {
      expect(name).toBe('ehv:task-progress')
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
  },
}))
function push(data: unknown) {
  for (const listener of listeners) listener({ data })
}

const manga = {
  gid: 'ehv:1', status: 'pending', title: '按目录建档', final_title: '', has_token: false,
  category: '', language: '', updated_at: '2026-01-01', tags: [], notes: '', series: [], is_special: false,
}
const page = {
  name: '工作库.db', writable: true, total: 1, page: 1, page_size: 20, items: [manga],
  stats: { total: 1, pending: 1, organized: 0, packed: 0, error: 0 },
}
const completed = {
  task_id: 'A', phase: 'scanning', status: 'completed',
  result: { total: 2, new: 1, updated: 1, stale_packed: 0, restored_packed: 0, removed: 0, warnings: ['一条扫描提示'] },
}
function button(app: Pick<VueWrapper, 'findAll'>, label: string) {
  const buttons = app.findAll('button')
  const button = buttons.find(b => b.text() === label) ?? buttons.find(b => b.text().includes(label))
  expect(button, label).toBeDefined()
  return button!
}
async function click(app: Pick<VueWrapper, 'findAll'>, label: string) {
  await button(app, label).trigger('click')
  await flushPromises()
}

async function scanEhViewer(app: VueWrapper) {
  const attempts = api.startScan.mock.calls.length
  await click(app.get('header'), '漫画来源')
  const source = app.get('dialog[open] [aria-label="EhViewer"]')
  expect(source.text()).toContain('/sample/downloads')
  expect(api.startScan).toHaveBeenCalledTimes(attempts)
  await click(source, '快速扫描')
  expect(api.startScan).toHaveBeenCalledTimes(attempts + 1)
  expect(app.find('dialog[open]').exists()).toBe(false)
}

async function expectEditPaused(app: VueWrapper) {
  expect(button(app, '编辑').element.matches(':disabled')).toBe(true)
  await click(app, '编辑')
  expect(app.find('aside textarea').exists()).toBe(false)
}

beforeEach(() => {
  api.currentPaths.mockResolvedValue({ database: '/sample/work.db', ehviewer_download: '/sample/downloads', kavita_library: '/sample/library' })
})

afterEach(() => { listeners.clear(); vi.resetAllMocks(); vi.useRealTimers() })

it('按阶段显示预计剩余，重开后从原截止时间倒数，不靠重复查询刷新', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  const task = { task_id: 'T', phase: 'webp_inventory', status: 'running', current: 4, total: 20 }
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ ...task, estimated_end_ms: Date.now() + 3601500 })
  const app = mount(App)
  try {
    await flushPromises()
    const bar = app.get('[aria-label="后台任务"]')
    expect(bar.text()).toContain('预计剩余 01:00:02')
    await vi.advanceTimersByTimeAsync(1500)
    expect(bar.text()).toContain('预计剩余 01:00:00')
    expect(api.taskProgress).toHaveBeenCalledTimes(1)
    push({ ...task, current: 0, total: 0 })
    await flushPromises()
    expect(bar.text()).toContain('预计剩余 估算中')
    push({ ...task, current: 1, total: 2, estimated_end_ms: Date.now() + 2000 })
    await flushPromises()
    expect(bar.text()).toContain('预计剩余 00:02')
    await vi.advanceTimersByTimeAsync(2000)
    expect(bar.text()).toContain('预计剩余 估算中')
    api.taskSeen.mockResolvedValue(true)
    push({ ...task, status: 'failed', message: '无法继续' })
    await flushPromises()
    expect(bar.text()).not.toContain('预计剩余')
  } finally {
    app.unmount()
  }
})

it('通用任务栏在计数旁显示阶段预计剩余，完成后移除', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  const task = { task_id: 'A', phase: 'organizing', status: 'running', current: 3, total: 5 }
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ ...task, estimated_end_ms: Date.now() + 62000 })
  api.taskSeen.mockResolvedValue(true)
  const app = mount(App)
  try {
    await flushPromises()
    const bar = app.get('[aria-label="后台任务"]')
    expect(bar.text()).toContain('预计剩余 01:02')
    push({ ...completed, phase: task.phase })
    await flushPromises()
    expect(bar.text()).not.toContain('预计剩余')
    expect(vi.getTimerCount()).toBe(0)
  } finally {
    app.unmount()
  }
})

it('从 CBZ 恢复先显示盘点序号，核验和核对登记各用本阶段的总数', async () => {
  const task = { task_id: 'T', phase: 'target_scanning', status: 'running' }
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ ...task, current: 0, total: 0, message: '正在盘点目标书库' })
  const app = mount(App)
  try {
    await flushPromises()
    const bar = app.get('[aria-label="后台任务"]')
    const meter = () => bar.get('progress')
    expect(meter().attributes('value')).toBeUndefined()
    expect(bar.text()).not.toContain('0 / 0')
    push({ ...task, current: 1234, total: 0, message: '正在盘点 四季.cbz' })
    await flushPromises()
    expect(bar.text()).toContain('第 1,234 个 CBZ · 总数统计中')
    expect(meter().attributes('value')).toBeUndefined()
    push({ ...task, current: 8, total: 1234, message: '正在核验 四季.cbz' })
    await flushPromises()
    expect(bar.text()).not.toContain('统计中')
    expect(bar.text()).toContain('当前 8 / 1,234 项')
    expect(meter().attributes('max')).toBe('1234')
    push({ ...task, current: 1, total: 32, message: '核对入库登记 · ehv:1' })
    await flushPromises()
    expect(bar.text()).toContain('当前 1 / 32 项')
    expect(meter().attributes('value')).toBe('1')
    expect(meter().attributes('max')).toBe('32')
  } finally {
    app.unmount()
  }
})

it('只剩一项的打包在收到首份写入统计前显示准备状态', async () => {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: 'P', phase: 'packing', status: 'running', current: 1, total: 1 })
  const app = mount(App)
  await flushPromises()
  expect(app.get('[aria-label="任务进度"]').attributes('value')).toBeUndefined()
  expect(app.get('[aria-label="后台任务"]').text()).not.toContain('1 / 1')
  expect(app.get('[aria-label="后台任务"]').text()).toContain('预计剩余 估算中')
  app.unmount()
})

it('首组尚未提交时也按写入进度估算打包用时，超过预计时间不显示零秒', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'performance', 'Date'] })
  const packing = {
    all: false, stage: 'writing', group_size: 1, group_done: 0, success: 0, skipped: 0, failed: 0,
    bytes: 500000, elapsed_ms: 4000, rate: 125000, fraction: 0.5, reported_at_ms: Date.now() - 1000,
  }
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: 'P', phase: 'packing', status: 'running', total: 1, packing })
  const app = mount(App)
  try {
    await flushPromises()
    const bar = app.get('[aria-label="后台任务"]')
    expect(bar.text()).toContain('预计剩余 00:03')
    expect(bar.text()).toContain('已用 00:05')
    expect(bar.text()).toContain('已入库 0')
    await vi.advanceTimersByTimeAsync(3000)
    expect(bar.text()).toContain('预计剩余 估算中')
  } finally {
    app.unmount()
  }
})

it('组内写入推进进度和速度，等待同步时只显示真实提交数，终态前不到 100%', async () => {
  api.resume.mockResolvedValue(page)
  const pack = {
    all: true, stage: 'writing', group_size: 16, group_done: 6, success: 9, skipped: 5, failed: 2,
    bytes: 2400000000, elapsed_ms: 20000, rate: 120000000, fraction: 0.25,
  }
  const running = { task_id: 'P', phase: 'packing', status: 'running', total: 80, seq: 1, packing: pack }
  api.taskProgress.mockResolvedValue(running)
  const app = mount(App)
  try {
    await flushPromises()
    const bar = app.get('[aria-label="后台任务"]')
    for (const text of ['全库打包', '25.0%', '写入临时包', '本组 6 / 16', '已处理 16 / 80', '已入库 9', '120.0 MB/s', '已用 00:20', '预计剩余 01:00']) {
      expect(bar.text()).toContain(text)
    }
    push({ ...running, seq: 2, packing: { ...pack, fraction: 0.285, group_done: 9 } })
    await flushPromises()
    expect(bar.get('[role="progressbar"]').attributes('aria-valuenow')).toBe('28.5')
    expect(bar.text()).toContain('已入库 9')
    push({ ...running, seq: 3, packing: { ...pack, stage: 'syncing', fraction: 0.99999 } })
    await flushPromises()
    expect(bar.text()).toContain('同步到磁盘')
    expect(bar.text()).toContain('99.9%')
    const publishing = { ...pack, stage: 'publishing', group_done: 1, success: 10, fraction: 0.99999 }
    push({ ...running, seq: 4, packing: publishing })
    await flushPromises()
    expect(bar.text()).toContain('提交入库')
    expect(bar.text()).not.toContain('下一组写入')
    push({ ...running, seq: 5, packing: { ...publishing, next_group_size: 8 } })
    await flushPromises()
    expect(bar.text()).toContain('下一组写入 0 / 8')
    const overlap = { ...publishing, next_group_size: 8, next_group_done: 3 }
    push({ ...running, seq: 6, packing: overlap })
    await flushPromises()
    expect(bar.text()).toContain('本组 1 / 16')
    expect(bar.text()).toContain('下一组写入 3 / 8')
    expect(bar.text()).toContain('已处理 17 / 80')
    expect(bar.text()).toContain('已入库 10')
    push({ ...running, seq: 7, packing: { ...overlap, stage: 'writing' } })
    await flushPromises()
    expect(bar.text()).not.toContain('下一组写入')
    expect(api.taskProgress).toHaveBeenCalledTimes(1)
  } finally {
    app.unmount()
  }
})

it('扫描中可筛选、搜索并打开详情，禁止写入和切库，完成后刷新当前查询并保留草稿', async () => {
  const detail = {
    ...manga, target_folder: '作者', is_special: false, series: [{ id: 1, name: '四季', chapter: '1' }],
    tags: [{ id: 1, namespace: 'group', name: '甲', origin: 'manual' }],
  }
  api.resume.mockResolvedValue(page)
  api.getDetail.mockResolvedValue(detail)
  api.searchManga.mockResolvedValue(page)
  api.startScan.mockResolvedValue('A')
  api.taskProgress.mockResolvedValueOnce({ task_id: '' })
    .mockResolvedValueOnce({ ...completed, status: 'running', result: null })
  api.taskSeen.mockResolvedValue(true)
  const app = mount(App)
  await flushPromises()
  await click(app, manga.title)
  await click(app, '编辑')
  await app.get('[aria-label="备注"]').setValue('保留草稿')
  await app.get('[aria-label="四季章节"]').setValue('2-3')
  await scanEhViewer(app)
  expect(app.get('header').text()).toContain('暂停写入')
  expect(app.get('[aria-label="后台任务"]').text()).toContain('EhViewer 快速扫描')
  await click(app, '待整理')
  await app.get('[aria-label="搜索标题"]').setValue('建档')
  await app.get('form[role=search]').trigger('submit')
  await flushPromises()
  expect(api.searchManga).toHaveBeenLastCalledWith(1, '建档', 'pending')
  await click(app, manga.title)
  expect(button(app, '设置').element.matches(':disabled')).toBe(false)
  for (const label of ['漫画来源', '更多工具', '从 CBZ 恢复', '深度扫描', '补全标签', '批量打包', '只读打开', '自动整理', '打包入库', '刷新标签', '保存修改', '手动', '更新章节', '退出系列']) {
    expect(button(app, label).element.matches(':disabled'), label).toBe(true)
  }
  await app.get('[aria-label="四季章节"]').trigger('keydown', { key: 'Enter' })
  for (const label of ['打包入库', '保存修改', '手动']) await click(app, label)
  for (const write of [api.saveManga, api.setTagManual, api.packManga, api.setChapter]) expect(write).not.toHaveBeenCalled()
  api.searchManga.mockClear()
  api.getDetail.mockResolvedValue({ ...detail, title: '扫描后的标题' })
  push(completed)
  await flushPromises()
  expect(api.searchManga).toHaveBeenCalledWith(1, '建档', 'pending')
  expect(app.get('aside h2').text()).toBe('扫描后的标题')
  expect(app.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('保留草稿')
  expect(app.get<HTMLInputElement>('[aria-label="四季章节"]').element.value).toBe('2-3')
  for (const label of ['漫画来源', '更多工具', '设置', '打包入库', '保存修改', '手动', '更新章节']) {
    expect(button(app, label).element.matches(':disabled'), label).toBe(false)
  }
  app.unmount()
})

it('深度扫描默认检查原件 WebP，扫描中可浏览，原件、登记包与同步结果分列，下次快速扫描直接启动', async () => {
  const deep = { task_id: 'D', phase: 'deep_scanning' }
  api.resume.mockResolvedValue(page)
  api.getDetail.mockResolvedValue(manga)
  api.searchManga.mockResolvedValue(page)
  api.startDeepScanWithWebP.mockResolvedValue('D')
  api.startScan.mockResolvedValue('A')
  api.taskProgress.mockResolvedValueOnce({ task_id: '' })
    .mockResolvedValueOnce({ ...deep, status: 'running', current: 1, total: 3, message: '核对源目录和 CBZ' })
    .mockResolvedValueOnce({ ...completed, result: { ...completed.result, stale_packed: 1, missing: 1, unverified: 2 } })
  api.taskSeen.mockResolvedValue(true)
  const app = mount(App)
  await flushPromises()
  await click(app, '更多工具')
  expect(button(app, '更多工具').attributes('aria-expanded')).toBe('true')
  await click(app, '深度扫描')
  expect(button(app, '更多工具').attributes('aria-expanded')).toBe('false')
  const dialog = app.get('dialog[open]')
  for (const text of ['EhViewer 和本地漫画已登记的 CBZ', '下载目录可用时', '未登记 CBZ', '清理对应记录', '逐页校验', 'CRC',
    '只读检查已登记的 EhViewer 和本地原件', '按阅读器限制逐页解码 WebP', '不会清理本地漫画记录或导入本地新书',
    '耗时较长', '待重打', '不会修改原件或 CBZ 文件']) {
    expect(dialog.text()).toContain(text)
  }
  const option = dialog.get<HTMLInputElement>('[aria-label="检查原件 WebP 能否解码"]')
  expect(option.element.checked).toBe(true)
  await option.setValue(false)
  await click(app, '取消')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(api.startDeepScan).not.toHaveBeenCalled()
  expect(api.startDeepScanWithWebP).not.toHaveBeenCalled()
  await click(app, '更多工具')
  expect(button(app, '深度扫描').isVisible()).toBe(true)
  await click(app, '深度扫描')
  expect(app.get<HTMLInputElement>('dialog[open] input[type=checkbox]').element.checked).toBe(true)
  await click(app, '开始扫描')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(api.startDeepScanWithWebP.mock.calls).toEqual([[]])
  expect(api.startDeepScan).not.toHaveBeenCalled()
  expect(api.startScan).not.toHaveBeenCalled()
  const bar = app.get('[aria-label="后台任务"]')
  expect(bar.text()).toContain('深度扫描')
  expect(bar.text()).toContain('1 / 3')
  await click(app, manga.title)
  expect(app.get('aside h2').text()).toBe(manga.title)
  await expectEditPaused(app)
  for (const label of ['漫画来源', '更多工具', '深度扫描', '只读打开']) {
    expect(button(app, label).element.matches(':disabled'), label).toBe(true)
  }
  push({ ...deep, status: 'completed', result: {
    ...completed.result, total: 0, new: 0, updated: 0, ehv_archives: 3, local_archives: 4,
    verified: 2, stale_packed: 2, missing: 1, restored_packed: 1, unverified: 3, warnings: ['ehv:1 图片损坏'],
    source_webp: { checked: 35, damaged: 1, unverified: 2 },
  } })
  await flushPromises()
  for (const text of ['深度扫描完成 · 同步 EhViewer 0 本', '已登记 EhViewer 3 本、本地 4 本', '完整校验通过 2 本',
    '缺包 1 本', '退回「已整理」2 本', '恢复「已入库」1 本', '未核验 3 本']) expect(bar.text()).toContain(text)
  expect(bar.findAll('p').map(p => p.text())).toContain('原件 WebP · 已检查 35 页 · 损坏 1 页 · 未核验 2 项')
  expect(button(app, '编辑').element.matches(':disabled')).toBe(false)
  expect(bar.get('details').text()).toContain('ehv:1 图片损坏')
  await scanEhViewer(app)
  expect(api.startScan).toHaveBeenCalledTimes(1)
  expect(api.startDeepScanWithWebP).toHaveBeenCalledTimes(1)
  expect(api.startDeepScan).not.toHaveBeenCalled()
  const summary = app.get('[aria-label="后台任务"]').text()
  expect(summary).toContain('快速扫描完成 · 同步 EhViewer 2 本')
  expect(summary).toContain('缺包 1 本 · 退回「已整理」1 本 · 未核验 2 本')
  expect(summary).not.toContain('完整校验通过')
  expect(summary).not.toContain('原件 WebP')
  expect(summary).not.toContain('本地')
  app.unmount()
})

it.each([
  { download: '', target: '/书库', included: '跳过下载同步和缺源清理', skipped: '清理对应记录' },
  { download: '/下载', target: '', included: '未设置目标目录，跳过 CBZ 核验', skipped: '逐页校验' },
])('仅设置 $download $target 时也可取消勾选原件检查，按原流程深度扫描', async ({ download, target, included, skipped }) => {
  api.currentPaths.mockResolvedValue({ database: '/work.db', ehviewer_download: download, kavita_library: target })
  api.resume.mockResolvedValue(page)
  api.startDeepScan.mockResolvedValue('D')
  api.taskProgress.mockResolvedValueOnce({ task_id: '' })
    .mockResolvedValueOnce({ task_id: 'D', phase: 'deep_scanning', status: 'running' })
  const app = mount(App)
  await flushPromises()
  await click(app, '更多工具')
  await click(app, '深度扫描')
  const dialog = app.get('dialog[open]')
  expect(dialog.text()).toContain(included)
  expect(dialog.text()).not.toContain(skipped)
  const option = dialog.get<HTMLInputElement>('[aria-label="检查原件 WebP 能否解码"]')
  expect(option.element.checked).toBe(true)
  await option.setValue(false)
  expect(dialog.text()).toContain('本次跳过原件解码')
  await click(app, '开始扫描')
  expect(api.startDeepScan.mock.calls).toEqual([[]])
  expect(api.startDeepScanWithWebP).not.toHaveBeenCalled()
  expect(api.startScan).not.toHaveBeenCalled()
  app.unmount()
})

it('重开窗口恢复旧版深度扫描结果，显示零本通过，省略未知的登记数量', async () => {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ ...completed, phase: 'deep_scanning' })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  const summary = app.get('[aria-label="后台任务"]').text()
  expect(summary).toContain('深度扫描完成')
  expect(summary).toContain('完整校验通过 0 本')
  expect(summary).not.toContain('已登记')
  expect(summary).not.toContain('原件 WebP')
  app.unmount()
})

it('重开后恢复深度扫描的原件 WebP 统计，即便三项均为零也显示', async () => {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({
    ...completed, phase: 'deep_scanning', result: { ...completed.result, source_webp: { checked: 0, damaged: 0, unverified: 0 } },
  })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  expect(app.get('[aria-label="后台任务"]').text()).toContain('原件 WebP · 已检查 0 页 · 损坏 0 页 · 未核验 0 项')
  app.unmount()
})

it('重开后等待任务进度时可浏览，确认没有运行中任务后恢复写入', async () => {
  let finish!: (progress: { task_id: string }) => void
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockReturnValue(new Promise(done => { finish = done }))
  api.getDetail.mockResolvedValue({ ...manga, target_folder: '作者' })
  const app = mount(App)
  await flushPromises()
  await click(app, manga.title)
  await expectEditPaused(app)
  expect(button(app, '设置').element.matches(':disabled')).toBe(false)
  for (const label of ['打包入库', '漫画来源', '更多工具', '深度扫描', '只读打开']) {
    expect(button(app, label).element.matches(':disabled'), label).toBe(true)
  }
  finish({ task_id: '' })
  await flushPromises()
  expect(button(app, '打包入库').element.matches(':disabled')).toBe(false)
  expect(button(app, '编辑').element.matches(':disabled')).toBe(false)
  app.unmount()
})

it('启动时合并提前到达的推送，忽略过期进度，持续有新进度时不补查', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const running = { task_id: 'A', phase: 'scanning', status: 'running', current: 1, total: 5, seq: 1 }
  let started!: (id: string) => void
  api.resume.mockResolvedValue(page)
  api.startScan.mockReturnValueOnce(new Promise(resolve => { started = resolve }))
  api.taskProgress.mockResolvedValueOnce({ task_id: '' }).mockResolvedValueOnce(running)
    .mockResolvedValueOnce({ ...completed, seq: 6 })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  await scanEhViewer(app)
  expect(button(app, '漫画来源').element.matches(':disabled')).toBe(true)
  push({ ...running, seq: 3, current: 3 })
  push({ ...running, seq: 2, current: 2 })
  started('A')
  await flushPromises()
  expect(app.text()).toContain('3 / 5')
  await vi.advanceTimersByTimeAsync(4000)
  push({ ...running, seq: 4, current: 4 })
  push({ ...running, seq: 4, current: 2 })
  push(running)
  await vi.advanceTimersByTimeAsync(4000)
  expect(app.text()).toContain('4 / 5')
  expect(api.taskProgress.mock.calls).toEqual([[''], ['A']])
  push({ ...completed, task_id: 'B' })
  await vi.advanceTimersByTimeAsync(1000)
  expect(api.taskProgress.mock.calls).toEqual([[''], ['A'], ['A']])
  expect(app.text()).toContain('一条扫描提示')
  await vi.advanceTimersByTimeAsync(10000)
  expect(api.taskProgress).toHaveBeenCalledTimes(3)
  app.unmount()
})

it('恢复读快照期间已收到终态，按任务编号匹配后只确认和刷新一次', async () => {
  let finish!: (value: unknown) => void
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  const running = { task_id: 'A', phase: 'scanning', status: 'running', seq: 1 }
  push({ ...completed, seq: 3 })
  push({ ...running, seq: 2 })
  push({ ...completed, task_id: 'B', seq: 9 })
  expect(api.taskSeen).not.toHaveBeenCalled()
  finish(running)
  await flushPromises()
  expect(app.text()).toContain('一条扫描提示')
  expect(api.taskSeen.mock.calls).toEqual([['A']])
  expect(api.searchManga).toHaveBeenCalledTimes(1)
  app.unmount()
})

it('启动接口返回前已经完成，拿到编号就显示结果，无需等待首次快照', async () => {
  let finish!: (value: unknown) => void
  api.resume.mockResolvedValue(page)
  api.startScan.mockImplementationOnce(async () => {
    push({ ...completed, seq: 3 })
    return 'A'
  })
  api.taskProgress.mockResolvedValueOnce({ task_id: '' })
    .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  await scanEhViewer(app)
  expect(api.taskProgress.mock.calls).toEqual([[''], ['A']])
  expect(app.text()).toContain('一条扫描提示')
  finish({ ...completed, seq: 2, status: 'running' })
  await flushPromises()
  expect(api.taskSeen.mock.calls).toEqual([['A']])
  expect(api.searchManga).toHaveBeenCalledTimes(1)
  expect(button(app, '漫画来源').attributes('disabled')).toBeUndefined()
  app.unmount()
})

it('推送比补查先返回，终态去重，迟到的快照和卸载后的通知均无效', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  let finish!: (value: unknown) => void
  const running = { task_id: 'A', phase: 'scanning', status: 'running', seq: 1 }
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValueOnce(running)
    .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  await vi.advanceTimersByTimeAsync(5000)
  expect(api.taskProgress).toHaveBeenCalledTimes(2)
  push({ ...completed, seq: 3 })
  push({ ...completed, seq: 3 })
  push({ ...running, seq: 2 })
  finish({ ...completed, seq: 3 })
  await flushPromises()
  expect(app.text()).toContain('一条扫描提示')
  expect(api.taskSeen.mock.calls).toEqual([['A']])
  expect(api.searchManga).toHaveBeenCalledTimes(1)
  app.unmount()
  expect(listeners.size).toBe(0)
})

it('设置关闭 WebP 时禁用强制转换，仍可按原规则单本打包', async () => {
  api.resume.mockResolvedValue(page)
  api.currentPaths.mockResolvedValue({ kavita_library: '/books', disable_webp: true })
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.getDetail.mockResolvedValue({ ...manga, target_folder: '作者' })
  api.searchManga.mockResolvedValue(page)
  api.packManga.mockResolvedValue({ path: '作者/首本.cbz', pages: 1, skipped: [] })
  const app = mount(App)
  await flushPromises()
  await click(app, manga.title)
  await app.get('button[aria-label="更多打包选项"]').trigger('click')
  const force = app.get<HTMLButtonElement>('button[aria-label="强制转换打包"]')
  expect(force.element.disabled).toBe(true)
  expect(app.get('aside').text()).toContain('请先在设置中开启「转换图片为 WebP」')
  await force.trigger('click')
  expect(api.packManga).not.toHaveBeenCalled()
  await click(app, '打包入库')
  expect(api.packManga).toHaveBeenCalledExactlyOnceWith(manga.gid, false)
  app.unmount()
})

it.each([true, false])('单本打包中搜索并查看另一本，保持禁写，完成后刷新当前详情，打包成功 %s', async success => {
  const first = { ...manga, target_folder: '作者' }
  const second = { ...first, gid: 'ehv:2', title: '第二本' }
  let finish!: () => void
  api.resume.mockResolvedValue({ ...page, items: [first, second], total: 2 })
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.getDetail.mockImplementation(async gid => gid === first.gid ? first : second)
  api.searchManga.mockImplementation(async (_, title) => title ? { ...page, items: [second] } : page)
  api.packManga.mockReturnValue(new Promise((resolve, reject) => {
    finish = () => success
      ? resolve({ path: '作者/首本.cbz', pages: 3, skipped: ['旧件清理失败'] })
      : reject(new Error('入库路径冲突'))
  }))
  const app = mount(App)
  await flushPromises()
  await click(app, second.title)
  await click(app, '编辑')
  await app.get('[aria-label="备注"]').setValue('第二本草稿')
  await click(app, first.title)
  await click(app, '打包入库')
  expect(app.get('aside').text()).toContain('打包中')
  await expectEditPaused(app)
  await app.get('[aria-label="搜索标题"]').setValue('第二')
  await app.get('form[role=search]').trigger('submit')
  await flushPromises()
  await click(app, second.title)
  expect(app.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('第二本草稿')
  expect(button(app, '设置').element.matches(':disabled')).toBe(false)
  for (const label of ['打包入库', '保存修改', '漫画来源', '更多工具', '深度扫描', '批量打包', '只读打开']) {
    expect(button(app, label).element.matches(':disabled'), label).toBe(true)
  }
  await click(app, '打包入库')
  expect(api.packManga).toHaveBeenCalledTimes(1)
  expect(api.packManga).toHaveBeenCalledWith(first.gid, false)
  api.searchManga.mockClear()
  api.getDetail.mockResolvedValueOnce({ ...second, title: '第二本刷新后' })
  finish()
  await flushPromises()
  expect(api.searchManga).toHaveBeenCalledWith(1, '第二', '')
  expect(app.get('aside h2').text()).toBe('第二本刷新后')
  expect(app.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('第二本草稿')
  expect(button(app, '保存修改').element.matches(':disabled')).toBe(false)
  expect(button(app, '批量打包').element.matches(':disabled')).toBe(false)
  const feedback = success ? '旧件清理失败' : '入库路径冲突'
  expect(app.get('aside').text()).not.toContain(feedback)
  await click(app, '清除筛选')
  await click(app, first.title)
  expect(app.get('aside').text()).toContain(feedback)
  expect(button(app, '打包入库').element.matches(':disabled')).toBe(false)
  expect(button(app, '编辑').element.matches(':disabled')).toBe(false)
  app.unmount()
})

async function viewSeries(packedDirs: { gid: string; path: string }[]) {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.loadTree.mockResolvedValue([{ name: '作者', children: [
    { name: '四季', series_id: 1, children: [{ gid: manga.gid, name: '春' }] },
  ] }])
  api.getSeries.mockResolvedValue({
    id: 1, name: '四季', cross_folder: true, packed_dirs: packedDirs,
    members: [
      { ...manga, target_folder: '作者' }, { ...manga, gid: 'ehv:2', target_folder: '其他' },
      { ...manga, gid: 'ehv:3', target_folder: '_unknown' }, { ...manga, gid: 'ehv:4', target_folder: '' },
    ],
  })
  const app = mount(App)
  await flushPromises()
  await click(app, '目录树')
  await click(app, '作者')
  await click(app, '四季')
  return app
}

it.each([false, true])('从系列详情打包跨目录的已分组成员，强制转换为 %s', async force => {
  api.startBatchPack.mockResolvedValue('pack')
  api.startBatchRepack.mockResolvedValue('pack')
  const app = await viewSeries([])
  const panel = app.get('[aria-label="系列详情"]')
  expect(panel.get('header [aria-label="打开目标目录"]').attributes('disabled')).toBeDefined()
  expect(panel.text()).toContain('2 本未分组')
  const footer = panel.get('footer')
  const options = footer.get('button.secondary + button.secondary[aria-label="更多打包选项"]')
  expect(options.element.previousElementSibling?.textContent).toContain('打包系列')
  if (force) {
    await options.trigger('click')
    expect(panel.get('[aria-label="强制转换打包"]').text()).toContain('替换原包')
    await click(panel, '强制转换打包')
    expect(api.startBatchRepack).toHaveBeenCalledWith(['ehv:1', 'ehv:2'], true)
    expect(api.startBatchPack).not.toHaveBeenCalled()
  } else {
    await click(footer, '打包系列')
    expect(api.startBatchPack).toHaveBeenCalledWith(['ehv:1', 'ehv:2'])
    expect(api.startBatchRepack).not.toHaveBeenCalled()
  }
  expect(api.startPackAll).not.toHaveBeenCalled()
  app.unmount()
})

it('系列顶部的目标目录在管理时仍能打开，完成后恢复打包组合按钮', async () => {
  const app = await viewSeries([{ gid: 'ehv:2', path: '/B/四季' }])
  const panel = app.get('[aria-label="系列详情"]')
  const open = panel.get('header [aria-label="打开目标目录"]')
  expect(open.text()).toBe('目标目录')
  expect(open.attributes('title')).toContain('/B/四季')
  await click(panel, '管理系列')
  expect(panel.text()).not.toContain('打包系列')
  expect(panel.find('[aria-label="更多打包选项"]').exists()).toBe(false)
  await click(panel.get('header'), '目标目录')
  expect(api.revealPacked).toHaveBeenCalledExactlyOnceWith('ehv:2')
  expect(api.startBatchPack).not.toHaveBeenCalled()
  expect(api.startBatchRepack).not.toHaveBeenCalled()
  await click(panel, '完成')
  expect(panel.findAll('[aria-label="打开目标目录"]')).toHaveLength(1)
  expect(panel.get('footer [aria-label="更多打包选项"]').isVisible()).toBe(true)
  app.unmount()
})

it('系列关闭 WebP 时禁用强制转换并保留普通打包', async () => {
  api.currentPaths.mockResolvedValue({ kavita_library: '/books', disable_webp: true })
  const app = await viewSeries([])
  const panel = app.get('[aria-label="系列详情"]')
  await panel.get('[aria-label="更多打包选项"]').trigger('click')
  const force = panel.get<HTMLButtonElement>('[aria-label="强制转换打包"]')
  expect(force.element.disabled).toBe(true)
  expect(force.text()).toContain('请先在设置中开启「转换图片为 WebP」')
  await force.trigger('click')
  expect(api.startBatchRepack).not.toHaveBeenCalled()
  expect(button(panel, '打包系列').attributes('disabled')).toBeUndefined()
  app.unmount()
})

it('系列打包结束后，目录树未刷新完成时不能沿用旧筛选和旧目录', async () => {
  const app = await viewSeries([{ gid: 'ehv:1', path: '/A/四季' }])
  const panel = app.get('[aria-label="系列详情"]')
  const open = panel.get('[aria-label="打开目标目录"]')
  expect(open.attributes('disabled')).toBeUndefined()
  let rejectTree!: (reason: Error) => void
  api.loadTree.mockReturnValueOnce(new Promise((_, reject) => { rejectTree = reject }))
  api.searchManga.mockResolvedValue(page)
  api.startBatchPack.mockResolvedValue('pack')
  api.taskProgress.mockResolvedValue({ task_id: 'pack', phase: 'packing', status: 'completed' })
  api.taskSeen.mockResolvedValue(true)
  await click(panel, '打包系列')
  expect(open.attributes('disabled')).toBeDefined()
  await click(app, '批量打包')
  await click(app, '指定漫画重打')
  expect(app.get('dialog[open]').text()).toContain('请等待目录树加载完成')
  await click(app, '取消')
  rejectTree(new Error('刷新中断'))
  await flushPromises()
  expect(button(panel, '打包系列').attributes('disabled')).toBeDefined()
  expect(open.attributes('disabled')).toBeDefined()
  await click(app, '重试')
  expect(open.attributes('disabled')).toBeUndefined()
  app.unmount()
})

it.each([1, 2])('系列有 %i 个已登记目录，按成员打开并显示离线错误', async count => {
  const folders = [{ gid: 'ehv:1', path: '/A/四季' }, { gid: 'ehv:2', path: '/B/四季' }].slice(0, count)
  const app = await viewSeries(folders)
  const panel = app.get('[aria-label="系列详情"]')
  api.revealPacked.mockRejectedValueOnce(new Error('目录离线'))
  const open = panel.get('[aria-label="打开目标目录"]')
  await open.trigger('click')
  if (count === 2) {
    expect(api.revealPacked).not.toHaveBeenCalled()
    expect(panel.get('dialog[open] h2').text()).toBe('选择目标目录')
    await click(panel.get('dialog[open]'), '/B/四季')
  }
  await flushPromises()
  expect(api.revealPacked).toHaveBeenCalledWith(folders[count - 1].gid)
  expect(panel.get('[role="alert"]').text()).toContain('目录离线')
  if (count === 2) await click(panel.get('dialog[open]'), '/A/四季')
  else await open.trigger('click')
  await flushPromises()
  expect(api.revealPacked).toHaveBeenLastCalledWith('ehv:1')
  expect(panel.find('dialog[open], [role="alert"]').exists()).toBe(false)
  app.unmount()
})

it('打包期间可浏览筛选目录、系列和成员，禁止新增系列、修改成员和拖放', async () => {
  const series = { name: '四季', series_id: 1, children: [{ gid: manga.gid, name: '春' }] }
  api.resume.mockResolvedValue(page)
  api.getDetail.mockResolvedValue(manga)
  api.searchManga.mockResolvedValue(page)
  api.loadTree.mockResolvedValue([{ name: '作者', children: [series] }])
  api.getSeries.mockResolvedValue({ ...series, members: [{ ...manga, target_folder: '作者' }], packed_dirs: [{ gid: manga.gid, path: '/A/四季' }] })
  api.taskProgress.mockResolvedValueOnce({ task_id: 'P', phase: 'packing', status: 'running' })
  api.taskSeen.mockResolvedValue(false)
  const app = mount(App)
  await flushPromises()
  await click(app, '目录树')
  await app.get('[aria-label="搜索目录树"]').setValue('春')
  await click(app, '作者')
  await click(app, '全选')
  for (const label of ['打包整个目录', '整理所选', '新建系列', '加入系列', '识别系列']) {
    expect(button(app, label).element.matches(':disabled'), label).toBe(true)
  }
  await click(app, '四季')
  expect(api.getSeries).toHaveBeenCalledWith(1)
  expect(button(app, '管理系列').element.matches(':disabled')).toBe(true)
  expect(button(app, '打包系列').element.matches(':disabled')).toBe(true)
  expect(app.get('[aria-label="系列详情"] [aria-label="打开目标目录"]').attributes('disabled')).toBeDefined()
  expect(app.get('[aria-label="系列详情"]').text()).not.toMatch(/改名|删除系列|移出/)
  expect(app.get('[data-gid]').attributes('draggable')).toBe('false')
  await app.get('button[aria-label="查看 ' + manga.title + '"]').trigger('click')
  await flushPromises()
  expect(app.get('aside h2').text()).toBe(manga.title)
  await expectEditPaused(app)
  push({ task_id: 'P', phase: 'packing', status: 'failed', message: '打包失败' })
  await flushPromises()
  expect(app.text()).not.toContain('打包失败')
  expect(api.loadTree).toHaveBeenCalledTimes(2)
  expect(app.get('[data-gid]').attributes('draggable')).toBe('true')
  expect(button(app, '编辑').element.matches(':disabled')).toBe(false)
  expect(app.get<HTMLInputElement>('[aria-label="搜索目录树"]').element.value).toBe('春')
  app.unmount()
})

it('首条进度即完成时只提示一次，刷新名单与打开的详情并保留未保存备注', async () => {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValueOnce({ task_id: '' }).mockResolvedValue(completed)
  api.startScan.mockResolvedValue('A')
  api.taskSeen.mockResolvedValueOnce(true).mockResolvedValue(false)
  api.searchManga.mockResolvedValue({ ...page, stats: { ...page.stats, total: 2 }, total: 2 })
  api.getDetail.mockResolvedValueOnce(manga).mockResolvedValue({ ...manga, title: '导出库原标题' })
  const app = mount(App)
  await flushPromises()
  await click(app, '按目录建档')
  await click(app, '编辑')
  await app.get('textarea[aria-label="备注"]').setValue('编辑中')
  await scanEhViewer(app)
  expect(app.text()).toContain('一条扫描提示')
  expect(app.text()).toContain('新增 1')
  expect(app.text()).not.toContain('来源冲突')
  expect(app.get('[aria-label="仪表盘"]').text()).toMatch(/全部漫画\s*2/)
  expect(app.get<HTMLInputElement>('input[aria-label="原标题"]').element.value).toBe('导出库原标题')
  expect(app.get<HTMLTextAreaElement>('textarea[aria-label="备注"]').element.value).toBe('编辑中')
  app.unmount()
  const reopened = mount(App)
  await flushPromises()
  expect(reopened.text()).not.toContain('一条扫描提示')
  reopened.unmount()
})

it('扫描摘要单独统计来源冲突，展开提示可逐行核对完整目录名', async () => {
  const conflict = `ehv:1 对应多个下载目录\n1-版本  A\n1-${'B'.repeat(100)}`
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({
    ...completed, result: { ...completed.result, source_conflicts: 1, warnings: [conflict, '其他提示'] },
  })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  const bar = app.get('[aria-label="后台任务"]')
  expect(bar.get('p').text()).toContain('因来源冲突跳过 1 本，展开提示查看目录')
  expect(bar.get('details summary').text()).toContain('查看 2 条提示')
  const list = bar.get('details ul')
  expect(list.classes()).toEqual(expect.arrayContaining(['whitespace-pre-wrap', 'wrap-anywhere']))
  expect(list.get('li').element.textContent).toBe(conflict)
  await click(bar, '清除警告和错误')
  expect(bar.text()).toContain('因来源冲突跳过 1 本')
  expect(bar.text()).not.toContain('展开提示查看目录')
  expect(bar.find('details').exists()).toBe(false)
  app.unmount()
})

it('没有来源冲突时也能在扫描提示中逐行核对缺少下载记录的作品', async () => {
  const warning = 'EhViewer 导出库缺少 2 本漫画的下载记录，其中 0 本待整理。\n· ehv:1 · 已入库 · 保留原资料 · 春\n· ehv:2 · 已入库 · 保留原资料 · 夏'
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ ...completed, result: { ...completed.result, warnings: [warning] } })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  const details = app.get('[aria-label="后台任务"] details')
  await details.get('summary').trigger('click')
  expect(details.get('ul').classes()).toContain('whitespace-pre-wrap')
  expect(details.get('li').element.textContent).toBe(warning)
  expect(details.findAll('button').map(b => b.text())).toEqual(['ehv:1', 'ehv:2'])
  api.getDetail.mockResolvedValue({ ...manga, gid: 'ehv:2', title: '夏' })
  await click(details, 'ehv:2')
  expect(api.getDetail).toHaveBeenCalledWith('ehv:2')
  expect(app.get('[aria-label="漫画详情"] h2').text()).toBe('夏')
  expect(details.element.hasAttribute('open')).toBe(true)
  app.unmount()
})

it('从旧包提示按完整 GID 查看列表外作品，不把路径、页码或损坏的编号变成链接', async () => {
  const gid = 'local:12345678-1234-4abc-89ab-123456789abc'
  const warning = `夏（${gid}）：第 3 页 0003.jpg 已保留原图`
  const plain = '目录/ehv:98.jpg、ehv:32x、local:1234 <em>原文</em>'
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({
    ...completed, phase: 'webp_trial',
    result: { total: 1, success: 1, warnings: [warning, plain], webp: { elapsed_ms: 20 } },
  })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  api.getDetail.mockResolvedValue({ ...manga, gid, title: '夏' })
  const app = mount(App)
  await flushPromises()
  const details = app.get('[aria-label="后台任务"] details')
  await details.get('summary').trigger('click')
  expect(details.findAll('li').map(li => li.element.textContent)).toEqual([warning, plain])
  expect(details.findAll('button').map(b => b.text())).toEqual([gid])
  expect(details.find('em').exists()).toBe(false)
  expect(api.getDetail).not.toHaveBeenCalled()
  api.searchManga.mockClear()
  await click(details, gid)
  expect(api.getDetail).toHaveBeenCalledWith(gid)
  expect(app.get('[aria-label="漫画详情"] h2').text()).toBe('夏')
  expect(api.searchManga).not.toHaveBeenCalled()
  expect(app.get('[aria-label="后台任务"] details').element.hasAttribute('open')).toBe(true)
  app.unmount()
})

it('后续扫描中、完成及关闭成功提示后仍能查看打包警告和错误，按编号跳转并手动清除', async () => {
  const warning = 'ehv:1：旧件清理失败：旧件.cbz'
  const error = 'ehv:2：名称冲突或路径不安全'
  api.resume.mockResolvedValue(page)
  api.searchManga.mockResolvedValue(page)
  api.getDetail.mockResolvedValue({ ...manga, gid: 'ehv:2', title: '重名的书' })
  api.taskSeen.mockResolvedValue(true)
  api.taskProgress.mockResolvedValueOnce({
    task_id: 'P', phase: 'packing', status: 'completed',
    result: { total: 2, success: 1, failed: 1, skipped: 0, warnings: [warning], errors: [error] },
  }).mockResolvedValueOnce({ task_id: 'A', phase: 'scanning', status: 'running', message: '正在同步下载记录' })
  api.startScan.mockResolvedValue('A')
  const app = mount(App)
  await flushPromises()
  const expectIssues = () => {
    expect(app.text()).toContain(warning)
    expect(app.text()).toContain(error)
  }
  expectIssues()
  await scanEhViewer(app)
  expect(app.text()).toContain('正在同步下载记录')
  expectIssues()
  push({ ...completed, result: { ...completed.result, warnings: [] } })
  await flushPromises()
  expect(app.text()).toContain('快速扫描完成')
  expectIssues()
  await click(app, '关闭提示')
  expect(app.text()).not.toContain('快速扫描完成')
  expectIssues()
  await click(app, 'ehv:2')
  expect(app.get('[aria-label="漫画详情"] h2').text()).toBe('重名的书')
  await click(app, '清除警告和错误')
  expect(app.text()).not.toContain(warning)
  expect(app.text()).not.toContain(error)
  app.unmount()
})

it('刷新标签成功保留打包问题，单本与后台独立清除，切库清空记录', async () => {
  api.resume.mockResolvedValue(page)
  api.searchManga.mockResolvedValue(page)
  api.getDetail.mockResolvedValue({ ...manga, target_folder: '作者' })
  api.taskSeen.mockResolvedValue(true)
  api.taskProgress.mockResolvedValueOnce({
    task_id: 'P', phase: 'packing', status: 'completed',
    result: { total: 2, success: 1, failed: 1, skipped: 0, errors: ['ehv:2：图片数据不完整'], warnings: ['ehv:1：动画超限'] },
  }).mockResolvedValueOnce({
    task_id: 'T', phase: 'fetching_tags', status: 'completed', result: { total: 1, fetched: 1, skipped: 0 },
  })
  api.startFetchTags.mockResolvedValueOnce('T')
  api.packManga.mockRejectedValueOnce(new Error('路径冲突'))
  const app = mount(App)
  await flushPromises()
  await click(app, manga.title)
  await click(app.get('aside'), '刷新标签')
  expect(app.text()).toContain('拉取标签 1 本 · 成功 1')
  expect(app.text()).toContain('ehv:2：图片数据不完整')
  expect(app.text()).toContain('ehv:1：动画超限')
  await click(app.get('aside'), '打包入库')
  expect(app.get('aside').text()).toContain('路径冲突')
  await click(app, '清除此书的警告和错误')
  expect(app.get('aside').text()).not.toContain('路径冲突')
  expect(app.text()).toContain('ehv:1：动画超限')
  api.openLibrary.mockResolvedValue({ ...page, name: '另一库.db', writable: false })
  await click(app, '更多工具')
  await click(app, '只读打开')
  expect(app.get('header').text()).toContain('另一库.db')
  expect(app.find('[aria-label="后台任务"]').exists()).toBe(false)
  app.unmount()
})

it('重开窗口后追踪原任务，忽略其他 ID 并显示实际失败原因', async () => {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValueOnce({ ...completed, status: 'running', current: 1, total: 2, message: '核对 CBZ', result: null })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  expect(app.text()).toContain('核对 CBZ')
  const sources = button(app, '漫画来源')
  expect(sources.attributes('disabled')).toBeDefined()
  push({ ...completed, task_id: 'B' })
  push({ ...completed, status: 'failed', result: null, message: '提交失败' })
  await flushPromises()
  expect(app.get('[aria-label="后台任务"] [role=alert]').text()).toContain('EhViewer 快速扫描失败 · 提交失败')
  expect(app.text()).not.toContain('一条扫描提示')
  expect(sources.attributes('disabled')).toBeUndefined()
  app.unmount()
})

it('拒绝启动与任务过期后可再次扫描，忽略迟到的旧结果，重试成功保留错误原因', async () => {
  let resolve!: (v: boolean) => void
  const late = new Promise<boolean>(done => { resolve = done })
  api.resume.mockResolvedValue(page)
  api.searchManga.mockResolvedValue(page)
  api.taskProgress.mockResolvedValueOnce(completed)
    .mockRejectedValueOnce(new Error('任务已过期'))
    .mockResolvedValueOnce({ ...completed, task_id: 'C', status: 'failed', result: null, message: '导出库损坏' })
  api.taskSeen.mockResolvedValueOnce(late).mockResolvedValue(true)
  api.startScan.mockRejectedValueOnce(new Error('工作库正忙')).mockResolvedValueOnce('B').mockResolvedValueOnce('C')
  const app = mount(App)
  await flushPromises()
  await scanEhViewer(app)
  expect(app.text()).toContain('工作库正忙')
  await scanEhViewer(app)
  expect(app.text()).toContain('任务已过期')
  await scanEhViewer(app)
  resolve(true)
  await flushPromises()
  expect(app.text()).toContain('导出库损坏')
  expect(app.text()).not.toContain('一条扫描提示')
  api.startScan.mockResolvedValueOnce('D')
  api.taskProgress.mockResolvedValueOnce({ ...completed, task_id: 'D', result: { ...completed.result, warnings: [] } })
  await scanEhViewer(app)
  expect(app.text()).toContain('快速扫描完成')
  for (const message of ['工作库正忙', '任务已过期', '导出库损坏']) expect(app.text()).toContain(message)
  app.unmount()
})

it('全库打包从点击开始到结束都不能进入编辑，其他作品仍可浏览', async () => {
  const second = { ...manga, gid: 'ehv:2', title: '第二本' }
  const books = { ...page, items: [manga, second], total: 2 }
  api.resume.mockResolvedValue(books)
  api.searchManga.mockResolvedValue(books)
  api.getDetail.mockImplementation(async gid => gid === second.gid ? second : { ...manga, target_folder: '作者' })
  let started!: (id: string) => void
  api.startPackAll.mockReturnValue(new Promise(resolve => { started = resolve }))
  api.taskProgress.mockResolvedValueOnce({ task_id: '' })
    .mockResolvedValueOnce({ task_id: 'P', phase: 'packing', status: 'running' })
  api.taskSeen.mockResolvedValue(false)
  const app = mount(App)
  await flushPromises()
  await click(app, manga.title)
  const options = app.get<HTMLButtonElement>('button[aria-label="更多打包选项"]')
  await options.trigger('click')
  expect(options.attributes('aria-expanded')).toBe('true')
  await click(app, '批量打包')
  expect(app.find('dialog[open] input[type=checkbox]').exists()).toBe(false)
  await click(app, '开始打包')
  expect(api.startPackAll.mock.calls).toEqual([[]])
  expect(api.packManga).not.toHaveBeenCalled()
  expect(options.element.disabled).toBe(true)
  expect(options.attributes('aria-expanded')).toBe('false')
  expect(app.find('button[aria-label="强制转换打包"]').exists()).toBe(false)
  expect(api.startDeepScan).not.toHaveBeenCalled()
  expect(api.startDeepScanWithWebP).not.toHaveBeenCalled()
  await expectEditPaused(app)
  started('P')
  await flushPromises()
  await click(app, second.title)
  expect(app.get('aside h2').text()).toBe(second.title)
  await expectEditPaused(app)
  push({ task_id: 'P', phase: 'packing', status: 'completed' })
  await flushPromises()
  await click(app, '编辑')
  expect(app.find('aside textarea').exists()).toBe(true)
  app.unmount()
})

it('全库打包先确认，完成后分开报告失败和警告，保留未保存的草稿', async () => {
  const packed = { ...manga, status: 'packed', packed_path: '作者/已入库.cbz' }
  const result = {
    total: 4, success: 2, skipped: 1, failed: 1,
    warnings: ['ehv:1：旧件清理失败：旧件.cbz'], errors: ['ehv:2：名称冲突或路径不安全'],
  }
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValueOnce({ task_id: '' }).mockResolvedValue({
    task_id: 'P', phase: 'packing', status: 'completed', result,
  })
  api.startPackAll.mockResolvedValue('P')
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue({ ...page, stats: { ...page.stats, packed: 2 } })
  api.getDetail.mockResolvedValueOnce(manga).mockResolvedValue(packed)

  const app = mount(App)
  await flushPromises()
  await click(app, '按目录建档')
  await click(app, '编辑')
  await app.get('textarea[aria-label="备注"]').setValue('未提交')
  await click(app, '批量打包')
  expect(app.get('dialog[open]').text()).toContain('全部已分组漫画，不受当前筛选影响')
  await click(app, '取消')
  expect(app.find('[aria-label="后台任务"]').exists()).toBe(false)
  await click(app, '批量打包')
  await click(app, '开始打包')
  const bar = app.get('[aria-label="后台任务"]')
  expect(bar.text()).toContain('打包 4 本 · 成功 2 · 未变化跳过 1 · 失败 1')
  const [errors, warnings] = bar.findAll('details')
  expect(errors.text()).toContain('ehv:2：名称冲突')
  expect(warnings.text()).toContain('ehv:1：旧件清理失败')
  expect(app.get('[aria-label="漫画详情"]').text()).toContain('作者/已入库.cbz')
  expect(app.get('[aria-label="仪表盘"]').text()).toMatch(/已入库\s*2/)
  expect(app.get<HTMLTextAreaElement>('textarea[aria-label="备注"]').element.value).toBe('未提交')
  api.getDetail.mockImplementation(async (gid: string) => gid === manga.gid ? packed : { ...manga, gid, title: '打包失败的书' })
  await click(errors, 'ehv:2')
  expect(app.get('[aria-label="漫画详情"] h2').text()).toBe('打包失败的书')
  await click(warnings, 'ehv:1')
  expect(app.get<HTMLTextAreaElement>('textarea[aria-label="备注"]').element.value).toBe('未提交')
  app.unmount()
})

it.each([false, true])('按保留原图及关键词跨页重打只提交勾选的已分组漫画，强制转换为 %s', async force => {
  const first = { ...manga, status: 'packed', has_warning: true, kept_original: true }
  const filtered = { ...page, items: [first], warning_count: 30, original_count: 27 }
  api.resume.mockResolvedValue(filtered)
  api.searchManga.mockResolvedValue(filtered)
  api.getDetail.mockResolvedValue({ ...first, pack_warnings: ['第 2 页已保留原图：色彩不支持'] })
  api.taskSeen.mockResolvedValue(true)
  api.taskProgress.mockResolvedValueOnce({ task_id: '' }).mockResolvedValue({
    task_id: 'repack', phase: 'packing', status: 'completed',
    result: { total: 2, success: 2, failed: 0, skipped: 0, force_color: force, forced_color_pages: 3 },
  })
  const items = Array.from({ length: 27 }, (_, i) => ({
    ...first, gid: 'ehv:' + (i + 1), title: '山海' + (i + 1), folder: i === 1 ? '_unknown' : i === 2 ? '' : '作品',
  }))
  api.repackCandidates.mockResolvedValue(items)
  api.startBatchRepack.mockResolvedValue('repack')
  const app = mount(App)
  await flushPromises()
  await app.get('input[type="search"]').setValue('山海')
  await click(app, '打包有警告')
  expect(api.searchManga).toHaveBeenCalledWith(1, '山海', 'warning')
  await click(app, '保留原图')
  expect(api.searchManga).toHaveBeenCalledWith(1, '山海', 'original')
  await click(app, manga.title)
  expect(app.get('aside details').text()).toContain('第 2 页已保留原图：色彩不支持')
  await click(app, '批量打包')
  expect(api.repackCandidates).not.toHaveBeenCalled()
  await click(app, '指定漫画重打')
  expect(api.repackCandidates).toHaveBeenCalledWith('山海', 'original', '', undefined, { key: '', descending: false })
  const dialog = app.get('dialog[open]')
  expect(button(dialog, '重打 0 本').attributes('disabled')).toBeDefined()
  expect(dialog.findAll('input[type=checkbox]:disabled')).toHaveLength(2)
  await dialog.get('input[type=checkbox]').setValue(true)
  expect(dialog.text()).toContain('重打 25 本')
  await dialog.get('input[type=checkbox]').setValue(false)
  await dialog.get('input[value="ehv:1"]').setValue(true)
  await click(dialog, '下一页')
  await dialog.get('input[value="ehv:26"]').setValue(true)
  const trigger = dialog.get('[aria-label="更多打包选项"]')
  await trigger.trigger('keydown', { key: 'ArrowDown' })
  const forceAction = dialog.get('[aria-label="强制转换打包"]')
  expect(forceAction.text()).toMatch(/2 本.*偏色/)
  await forceAction.trigger('keydown', { key: 'Escape' })
  expect(app.find('dialog[open]').exists()).toBe(true)
  expect(trigger.attributes('aria-expanded')).toBe('false')
  if (force) {
    await trigger.trigger('click')
    await click(dialog, '强制转换打包')
  } else await click(dialog, '重打 2 本')
  expect(api.startBatchRepack).toHaveBeenCalledWith(['ehv:1', 'ehv:26'], force)
  expect(app.get('[aria-label="后台任务"]').text().includes('强制转换 3 页')).toBe(force)
  expect(api.startPackAll).not.toHaveBeenCalled()
  expect(api.startBatchPack).not.toHaveBeenCalled()
  app.unmount()
})

it('未提交的搜索词或候选查询失败不能误重打整个库', async () => {
  api.resume.mockResolvedValue(page)
  api.searchManga.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.repackCandidates.mockRejectedValue(new Error('查询中断'))
  const app = mount(App)
  await flushPromises()
  await app.get('input[type="search"]').setValue('待查')
  for (const text of ['请先完成搜索', '查询中断']) {
    await click(app, '批量打包')
    await click(app, '指定漫画重打')
    const dialog = app.get('dialog[open]')
    expect(dialog.text()).toContain(text)
    expect(button(dialog, '重打 0 本').attributes('disabled')).toBeDefined()
    await click(dialog, '取消')
    await app.get('form[role="search"]').trigger('submit')
    await flushPromises()
  }
  expect(api.repackCandidates).toHaveBeenCalledTimes(1)
  expect(api.startBatchRepack).not.toHaveBeenCalled()
  expect(api.startPackAll).not.toHaveBeenCalled()
  app.unmount()
})

it('重打所选取目录勾选与树筛选的交集，跨系列去重并排除隐藏作品', async () => {
  api.currentPaths.mockResolvedValue({ kavita_library: '/books', disable_webp: true })
  const first = { gid: 'ehv:1', name: '第一册', target_folder: '目录甲', status: 'packed', has_warning: true, kept_original: true }
  api.loadTree.mockResolvedValue([{ name: '目录甲', children: [
    { ...first, gid: 'ehv:2', name: '第二册', kept_original: false },
    { series_id: 1, name: '系列甲', children: [first] },
    { series_id: 2, name: '系列乙', children: [first] },
  ] }])
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.startBatchRepack.mockResolvedValue('repack')
  const app = mount(App)
  await flushPromises()
  await click(app, '目录树')
  await app.get('select[aria-label="目录树状态"]').setValue('original')
  await click(app, '目录甲')
  await click(app, '全选')
  await click(app, '重打所选')
  const dialog = app.get('dialog[open]')
  expect(dialog.text()).toContain('1 本不符合筛选')
  expect(dialog.text()).not.toContain('第二册')
  expect(dialog.text()).not.toContain('全库打包')
  await dialog.get('[aria-label="更多打包选项"]').trigger('click')
  const forceAction = dialog.get('[aria-label="强制转换打包"]')
  expect(forceAction.attributes('disabled')).toBeDefined()
  expect(forceAction.text()).toContain('请先在设置中开启')
  await click(dialog, '重打 1 本')
  expect(api.startBatchRepack).toHaveBeenCalledWith(['ehv:1'], false)
  expect(api.repackCandidates).not.toHaveBeenCalled()
  app.unmount()
})

it.each([0, 1, 2])('分类目录有 %i 个打包位置，只按对应的成员编号打开分组', async count => {
  const folders = [{ gid: 'ehv:1', path: '/旧库/乙' }, { gid: 'ehv:2', path: '/新库/甲' }].slice(0, count)
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.loadTree.mockResolvedValue([{ name: '甲', packed_dirs: folders, children: [
    { gid: 'ehv:1', name: '春' }, { series_id: 1, name: '四季', children: [{ gid: 'ehv:2', name: '夏' }] },
  ] }])
  const app = mount(App)
  await flushPromises()
  await click(app, '目录树')
  await click(app, '甲')
  expect(app.findAll('[aria-label="打开目标目录"]')).toHaveLength(1)
  const open = app.get<HTMLButtonElement>('header [aria-label="打开目标目录"]')
  expect(open.text()).toContain('目标目录')
  expect(open.element.disabled).toBe(!count)
  await open.trigger('click')
  if (count === 2) {
    expect(api.revealPackedGroup).not.toHaveBeenCalled()
    expect(app.get('dialog[open] h2').text()).toBe('选择目标目录')
    await click(app.get('dialog[open]'), '/新库/甲')
  }
  await flushPromises()
  if (count) expect(api.revealPackedGroup).toHaveBeenCalledExactlyOnceWith(folders[count - 1].gid)
  else expect(api.revealPackedGroup).not.toHaveBeenCalled()
  expect(api.revealPacked).not.toHaveBeenCalled()
  expect(api.startBatchPack).not.toHaveBeenCalled()
  expect(app.find('dialog[open]').exists()).toBe(false)
  app.unmount()
})

it.each([true, false])('整目录强制转换覆盖隐藏项和已入库的重复成员，WebP 开启为 %s', async webp => {
  const repeated = { gid: 'ehv:2', name: '夏', status: 'packed' }
  api.loadTree.mockResolvedValue([{ name: '作者', children: [
    { gid: 'ehv:1', name: '春', status: 'organized' },
    { series_id: 1, name: '系列甲', children: [repeated] },
    { series_id: 2, name: '系列乙', children: [repeated] },
  ] }])
  api.currentPaths.mockResolvedValue({ kavita_library: '/books', disable_webp: !webp })
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.startBatchRepack.mockResolvedValue('pack')
  const app = mount(App)
  await flushPromises()
  await click(app, '目录树')
  await app.get('[aria-label="搜索目录树"]').setValue('春')
  await click(app, '作者')
  await app.get('input[aria-label="选择春"]').setValue(true)
  const actions = app.get('footer[aria-label="批量操作"] [aria-describedby="directory-scope"]')
  const options = actions.get('button.secondary + button.secondary[aria-label="更多打包选项"]')
  expect(options.element.previousElementSibling?.textContent).toContain('打包整个目录')
  await options.trigger('click')
  const force = actions.get<HTMLButtonElement>('[aria-label="强制转换打包"]')
  expect(force.text()).toContain('2 本')
  expect(force.element.disabled).toBe(!webp)
  await force.trigger('click')
  await flushPromises()
  if (webp) expect(api.startBatchRepack).toHaveBeenCalledExactlyOnceWith(['ehv:1', 'ehv:2'], true)
  else expect(api.startBatchRepack).not.toHaveBeenCalled()
  expect(api.startBatchPack).not.toHaveBeenCalled()
  app.unmount()
})

it('目录打包覆盖全部作品，重复系列成员只计一次，重开窗口后继续跟踪并只提示一次', async () => {
  const second = { gid: 'ehv:2', name: '第二册' }
  api.loadTree.mockResolvedValue([{ name: '目录甲', children: [
    { gid: 'ehv:1', name: '第一册' },
    { series_id: 1, name: '系列甲', children: [second] },
    { series_id: 2, name: '系列乙', children: [second] },
  ] }])
  api.resume.mockResolvedValue(page)
  api.searchManga.mockResolvedValue(page)
  api.startBatchPack.mockImplementation(async (gids: string[]) => {
    if (gids.join(',') !== 'ehv:1,ehv:2') throw new Error('目录范围有误')
    return 'P'
  })
  const running = { task_id: 'P', phase: 'packing', status: 'running', current: 1, total: 2, message: '正在打包 · ehv:1' }
  const done = { ...running, status: 'completed', current: 2, result: { total: 2, success: 1, skipped: 1, failed: 0 } }
  api.taskProgress.mockResolvedValueOnce({ task_id: '' }).mockResolvedValueOnce(running).mockResolvedValueOnce(running)
    .mockResolvedValue(done)
  api.taskSeen.mockResolvedValueOnce(true).mockResolvedValue(false)
  const app = mount(App)
  await flushPromises()
  await click(app, '目录树')
  await click(app, '目录甲')
  await app.get('input[aria-label="选择第一册"]').setValue(true)
  await click(app, '打包整个目录')
  expect(app.text()).toContain('正在打包 · ehv:1')
  for (const label of ['打包整个目录', '批量打包']) {
    expect(app.findAll('button').find(b => b.text() === label)?.attributes('disabled')).toBeDefined()
  }
  app.unmount()
  const continued = mount(App)
  await flushPromises()
  expect(continued.text()).toContain('1 / 2')
  push(completed)
  push(done)
  await flushPromises()
  expect(continued.text()).not.toContain('一条扫描提示')
  expect(continued.text()).toContain('打包 2 本 · 成功 1 · 未变化跳过 1 · 失败 0')
  continued.unmount()
  const reopened = mount(App)
  await flushPromises()
  expect(reopened.text()).not.toContain('打包 2 本')
  reopened.unmount()
})

it.each([true, false])('待整理和未分组目录不提供目录打包或系列入口，含待整理作品 %s', async populated => {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  const children = [{ gid: 'ehv:1', name: '样本' }]
  api.loadTree.mockResolvedValue([
    { name: '待整理', status: populated ? 'pending' : '', children: populated ? children : [] },
    { name: '_unknown', status: 'organized', children },
  ])
  const app = mount(App)
  await flushPromises()
  await click(app, '目录树')
  for (const root of app.get('[aria-label="漫画目录树"]').findAll('button')) {
    await root.trigger('click')
    expect(app.text()).not.toContain('打包整个目录')
    expect(app.text()).not.toContain('识别系列')
    expect(app.text()).not.toContain('新建系列')
  }
  app.unmount()
})

it('工作库恢复完成后再读取该库的未读任务', async () => {
  let finish!: (p: typeof page) => void
  api.resume.mockReturnValue(new Promise(done => { finish = done }))
  let ready = false
  api.taskProgress.mockImplementation(async () => ready ? completed : { task_id: '' })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  ready = true
  finish(page)
  await flushPromises()
  expect(app.text()).toContain('一条扫描提示')
  app.unmount()
})

it('只读打开前先确认其他作品的未保存草稿，取消后保留编辑，确认才切换工作库', async () => {
  const second = { ...manga, gid: 'ehv:2', title: '第二本' }
  api.resume.mockResolvedValue({ ...page, items: [manga, second], total: 2 })
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.getDetail.mockImplementation(async gid => gid === manga.gid ? manga : second)
  api.openLibrary.mockResolvedValue({ ...page, name: '旧版.db', writable: false })
  const app = mount(App)
  await flushPromises()
  await click(app, manga.title)
  await click(app, '编辑')
  await app.get('[aria-label="备注"]').setValue('未保存的草稿')
  await click(app, second.title)
  await click(app, '更多工具')
  await click(app, '只读打开')
  const dialog = app.get('dialog[open]')
  expect(dialog.text()).toContain('1 本漫画的编辑尚未保存')
  expect(api.openLibrary).not.toHaveBeenCalled()
  await click(dialog, '取消')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(api.openLibrary).not.toHaveBeenCalled()
  await click(app, manga.title)
  expect(app.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('未保存的草稿')
  await click(app, '更多工具')
  await click(app, '只读打开')
  await click(app.get('dialog[open]'), '仍然打开')
  expect(api.openLibrary).toHaveBeenCalledOnce()
  expect(api.saveManga).not.toHaveBeenCalled()
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(app.get('header').text()).toContain('旧版.db')
  expect(app.get('header').text()).toContain('只读模式')
  app.unmount()
})

it('保存当前工作库设置后保留未提交的备注和正在查看的详情', async () => {
  api.resume.mockResolvedValue(page)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  api.searchManga.mockResolvedValue(page)
  api.getDetail.mockResolvedValue(manga)
  api.currentPaths.mockResolvedValue({ database: '/sample/work.db' })
  api.configure.mockResolvedValue(page)
  const app = mount(App)
  await flushPromises()
  await click(app, '按目录建档')
  await click(app, '编辑')
  await app.get('textarea[aria-label="备注"]').setValue('未保存的草稿')
  await click(app, '设置')
  await app.get('dialog[open] input[aria-label="转换图片为 WebP"]').setValue(false)
  await app.get('[role="dialog"] form').trigger('submit')
  await flushPromises()
  expect(app.find('[role="dialog"]').exists()).toBe(false)
  expect(api.configure).toHaveBeenCalledWith(expect.objectContaining({
    mode: 'save', paths: expect.objectContaining({ database: '/sample/work.db', disable_webp: true }),
  }))
  expect(app.get<HTMLTextAreaElement>('textarea[aria-label="备注"]').element.value).toBe('未保存的草稿')
  app.unmount()
})
