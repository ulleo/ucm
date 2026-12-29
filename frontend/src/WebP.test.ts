import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import App from './App.vue'
import { dialogs, service } from './bridge'
import './test/dialog'

const { invoke, subscribe } = vi.hoisted(() => ({ invoke: vi.fn(), subscribe: vi.fn() }))
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: invoke }, Events: { On: subscribe } }))

const page = {
  name: '工作库.db', writable: true, total: 0, page: 1, page_size: 20, items: [],
  stats: { total: 0, pending: 0, organized: 0, packed: 0, error: 0 },
}
const spring = { gid: '1', title: '春', path: '四季/春.cbz', bytes: 1500000, status: 'ready', backup: true, problem: '' }
const items = [
  spring,
  { ...spring, gid: '2', title: '夏', path: '四季/夏.cbz', bytes: 800000, backup: false },
  { ...spring, gid: '3', title: '秋', path: '四季/秋.cbz', status: 'skip', backup: false },
  { ...spring, gid: '4', title: '冬', path: '四季/冬.cbz', status: 'error', backup: false, problem: '文件已变化' },
]
const inventory = { task_id: 'I', phase: 'webp_inventory', status: 'completed', result: { total: 4 } }
const progress = vi.fn()
const search = vi.fn()
const list = vi.fn()
const inventoryTask = vi.fn()
const choose = vi.fn()
const stopTask = vi.fn()
const trial = { task_id: 'T', phase: 'webp_trial', status: 'running', current: 1, total: 2, message: '正在处理 春' }
const webp = { before_bytes: 2000000, after_bytes: 2500000, backup_bytes: 0, backup_dir: '', retained_pages: 1, elapsed_ms: 4200, stopped: false }

let app: VueWrapper
beforeEach(() => {
  vi.resetAllMocks()
  subscribe.mockReturnValue(() => {})
  search.mockResolvedValue(page)
  list.mockResolvedValue({ items, backup_dir: '' })
  inventoryTask.mockResolvedValueOnce('I').mockResolvedValue('I2')
  stopTask.mockResolvedValue(true)
  progress.mockResolvedValueOnce({ task_id: '' }).mockResolvedValueOnce(inventory)
  let paths = { database: '/work.db', kavita_library: '/books' }
  invoke.mockImplementation(async (method: string, id: string | { paths: typeof paths }) => {
    switch (method) {
      case service + '.Resume': return page
      case service + '.Search': return search()
      case service + '.Detail': return {
        gid: id, title: '冬', status: 'packed', target_folder: '四季', tags: [], series: [],
        source_exists: true, source_path: '/originals/冬', packed_path: '四季/冬.cbz',
      }
      case service + '.Cover': return ''
      case service + '.Tree': return []
      case service + '.Settings': return { ...paths }
      case service + '.Configure':
        if (typeof id === 'object') paths = id.paths
        return { ...page, library_changed: true }
      case dialogs + '.AppVersion': return 'dev'
      case service + '.LocalSources': return []
      case service + '.TaskProgress': return progress(id)
      case service + '.TaskSeen': return true
      case service + '.StartWebPInventory': return inventoryTask()
      case service + '.WebPInventoryResult': return list(id)
      case service + '.StartWebPTrial': return 'T'
      case service + '.StartWebPConversion': return 'C'
      case service + '.StopWebPTask': return stopTask(id)
      case service + '.StartWebPRestore': return 'R'
      case dialogs + '.Select': return choose(id)
      default: throw new Error(method)
    }
  })
})
afterEach(() => app.unmount())

async function push(data: unknown) {
  subscribe.mock.calls[0][1]({ data })
  await flushPromises()
}

function button(label: string) {
  const found = app.findAll('button').find(b => b.text() === label)
  expect(found, label).toBeDefined()
  return found!
}
async function click(label: string) {
  await button(label).trigger('click')
  await flushPromises()
}
const dialog = () => app.get('dialog[open]')
const bar = () => app.get('[aria-label="后台任务"]')
async function openInventory() {
  app = mount(App, { attachTo: document.body })
  await flushPromises()
  await click('更多工具')
  await click('转换为 WebP')
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPInventory')
  expect(bar().text()).toContain('WebP 盘点完成')
  await click('查看盘点')
}

it('从更多工具盘点已入库作品，列出异常原因，全选只勾选待转换项', async () => {
  await openInventory()
  expect(list).toHaveBeenCalledWith('I')
  for (const text of ['待转换 2', '需备份 1', '1.5 MB', '无需处理 1', '异常 1', '文件已变化', '试转不会改动书库']) {
    expect(dialog().text()).toContain(text)
  }
  expect(button('试转').element.disabled).toBe(true)
  expect(button('正式转换').element.disabled).toBe(true)
  await click('全选待转换')
  expect(dialog().findAll('input:checked')).toHaveLength(2)
  expect(dialog().text()).toContain('已选 2 本')
  await dialog().get('[aria-label="选择 四季/春.cbz"]').setValue(false)
  expect(dialog().text()).toContain('已选 1 本')
  expect(dialog().get('footer').text()).toContain('需备份 0 本')
  await click('清空勾选')
  expect(dialog().findAll('input:checked')).toHaveLength(0)
  expect(invoke).not.toHaveBeenCalledWith(service + '.Search', 1, '', '')
})

it('异常项按 GID 打开当前列表外的详情，返回盘点保留筛选和其他作品的勾选', async () => {
  const winter = { ...items[3], gid: 'local:4', problem: '第 2 页 WebP 数据不完整' }
  list.mockResolvedValue({ items: [spring, winter], backup_dir: '' })
  await openInventory()
  expect(dialog().findAll('button').filter(b => b.text() === '查看详情')).toHaveLength(1)
  await click('全选待转换')
  await dialog().get('[aria-label="盘点状态"]').setValue('error')
  expect(dialog().get('input[type="checkbox"]').attributes('disabled')).toBeDefined()
  await click('查看详情')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(invoke).toHaveBeenCalledWith(service + '.Detail', winter.gid)
  const detail = app.get('[aria-label="漫画详情"]')
  expect(detail.get('h2').text()).toBe('冬')
  expect(detail.get('[aria-label="打开源目录"]').attributes('title')).toBe('/originals/冬')
  expect(detail.get('[aria-label="打开上次打包目录"]').attributes('title')).toContain(winter.path)
  expect(invoke).not.toHaveBeenCalledWith(service + '.Pack', winter.gid)
  await click('查看盘点')
  expect(list).toHaveBeenCalledTimes(1)
  expect(dialog().text()).toContain(winter.problem)
  expect(dialog().text()).toContain('筛选外 1 本')
  await dialog().get('[aria-label="盘点状态"]').setValue('')
  expect(dialog().get('input:checked').attributes('value')).toBe(spring.gid)
})

it('从目录树跳转，先前的列表搜索晚到也不会关闭新打开的详情', async () => {
  await openInventory()
  await click('关闭')
  let finish!: (result: typeof page) => void
  search.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await app.get('form[role="search"]').trigger('submit')
  expect(search).toHaveBeenCalledTimes(1)
  await click('目录树')
  await click('查看盘点')
  await click('查看详情')
  expect(app.get('[aria-label="漫画详情"]').text()).toContain('冬')
  finish(page)
  await flushPromises()
  expect(app.get('[aria-label="漫画详情"]').text()).toContain('冬')
  expect(search).toHaveBeenCalledTimes(1)
})

it('全选试转不要求备份，显示变大和保留页，返回后可改选并再次试转', async () => {
  progress.mockResolvedValue(trial)
  await openInventory()
  await click('全选待转换')
  await click('试转')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPTrial', 'I', ['1', '2'])
  expect(bar().text()).toContain('WebP 试转')
  expect(bar().text()).toContain('1 / 2')
  expect(button('更多工具').element.disabled).toBe(true)
  expect(button('搜索').element.disabled).toBe(false)
  await push({ ...trial, status: 'completed', result: {
    total: 2, success: 1, skipped: 1, failed: 0, webp, warnings: ['春（1）：第 2 页 02.gif 已保留原图：动画超限'],
  } })
  for (const text of ['试转完成', '成功 1', '跳过 1', '保留原图 1 页', '第 2 页 02.gif', '动画超限', '4.2 秒', '2 MB', '2.5 MB', '增加 25%', '未写入书库']) {
    expect(bar().text()).toContain(text)
  }
  expect(bar().text()).not.toMatch(/释放|净节省|新增备份/)
  await click('返回选择')
  expect(dialog().findAll('input:checked')).toHaveLength(2)
  await dialog().get('[aria-label="选择 四季/夏.cbz"]').setValue(false)
  await click('试转')
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPTrial', 'I', ['1'])
})

it('正式转换集中确认选中范围、风险与备份位置，返回修改后按新范围执行一次', async () => {
  choose.mockResolvedValueOnce('').mockResolvedValueOnce('/backup')
  progress.mockResolvedValue({ task_id: 'C', phase: 'webp_convert', status: 'running', current: 1, total: 1 })
  await openInventory()
  await click('全选待转换')
  await click('正式转换')
  expect(document.activeElement).toBe(dialog().get('h2').element)
  for (const text of ['/books', '2 本', '需备份 1 本', '1.5 MB', '可能有损', '体积可能增加', '原件保持不变']) {
    expect(dialog().text()).toContain(text)
  }
  expect(button('确认转换').element.disabled).toBe(true)
  await click('选择备份目录')
  expect(choose).toHaveBeenCalledWith('directory')
  expect(button('确认转换').element.disabled).toBe(true)
  await click('选择备份目录')
  expect(dialog().text()).toContain('/backup')
  await dialog().trigger('cancel')
  expect(document.activeElement).toBe(dialog().get('h2').element)
  expect(dialog().findAll('input:checked')).toHaveLength(2)
  expect(invoke.mock.calls.some(([name]) => name.endsWith('.StartWebPConversion'))).toBe(false)
  await dialog().get('[aria-label="选择 四季/夏.cbz"]').setValue(false)
  await click('正式转换')
  expect(dialog().text()).toContain('已选 1 本')
  const confirm = button('确认转换')
  await Promise.all([confirm.trigger('click'), confirm.trigger('click')])
  await flushPromises()
  expect(invoke.mock.calls.filter(([name]) => name.endsWith('.StartWebPConversion')))
    .toEqual([[service + '.StartWebPConversion', 'I', ['1'], '/backup']])
  expect(bar().text()).toContain('WebP 转换')
})

it('重开接续转换进度，停止只发一次，分列未处理、备份占用与净增加量', async () => {
  const running = { task_id: 'C', phase: 'webp_convert', status: 'running', current: 2, total: 4, estimated_end_ms: Date.now() + 60000 }
  progress.mockReset().mockResolvedValue(running)
  app = mount(App)
  await flushPromises()
  const stop = button('安全停止')
  expect(bar().text()).toContain('预计剩余')
  await Promise.all([stop.trigger('click'), stop.trigger('click')])
  await flushPromises()
  expect(invoke.mock.calls.filter(([name]) => name.endsWith('.StopWebPTask'))).toEqual([[service + '.StopWebPTask', 'C']])
  expect(bar().text()).toContain('当前一本完成后停止')
  expect(bar().text()).not.toContain('预计剩余')
  expect(button('设置').element.disabled).toBe(false)
  await push({ ...running, status: 'completed', result: {
    total: 4, success: 1, skipped: 0, failed: 1, errors: ['冬（4）：文件已变化'],
    webp: { ...webp, after_bytes: 1500000, backup_bytes: 2000000, backup_dir: '/backup/batch1', stopped: true },
  } })
  for (const text of ['WebP 转换已停止', '未处理 2', '失败 1', '文件已变化', '减少 25%', '新增备份 2 MB', '净增加 1.5 MB', '/backup/batch1']) {
    expect(bar().text()).toContain(text)
  }
  expect(button('设置').element.disabled).toBe(false)
  await click('更多工具')
  await click('转换为 WebP')
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPInventory')
})

it('单独选择转换备份，取消不写入，确认后报告还原冲突并支持重试', async () => {
  const path = '/backup/春.cbz.bak'
  choose.mockResolvedValueOnce('').mockResolvedValueOnce('/books/春.cbz').mockResolvedValue(path)
  const restore = { task_id: 'R', phase: 'webp_restore' }
  progress.mockReset().mockResolvedValueOnce({ task_id: '' })
    .mockResolvedValueOnce({ ...restore, status: 'failed', message: '备份不匹配' })
    .mockResolvedValueOnce({ ...restore, status: 'completed', result: { total: 1, success: 1, webp } })
  app = mount(App)
  await flushPromises()
  const pick = async () => {
    await click('更多工具')
    await click('还原 WebP 转换备份')
    expect(choose).toHaveBeenCalledWith('file')
  }
  await pick()
  expect(app.find('dialog[open]').exists()).toBe(false)
  await pick()
  expect(app.get('[role=alert]').text()).toContain('.cbz.bak')
  await pick()
  for (const text of [path, '/books', '核验', '工作库登记', '保留备份']) expect(dialog().text()).toContain(text)
  await click('取消')
  expect(invoke.mock.calls.some(([name]) => name.endsWith('.StartWebPRestore'))).toBe(false)
  await pick()
  await click('确认还原')
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPRestore', path)
  expect(bar().get('[role=alert]').text()).toContain('还原 WebP 转换备份失败 · 备份不匹配')
  await pick()
  await click('确认还原')
  expect(bar().text()).toContain('还原 WebP 转换备份完成')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartTargetScan')
})

it('分页和筛选保留跨页勾选，明确提示筛选外范围，试转按盘点顺序提交', async () => {
  const volumes = Array.from({ length: 10259 }, (_, i) =>
    ({ ...spring, gid: String(i + 10), title: '四季', path: '四季/卷' + i + '.cbz' }))
  list.mockResolvedValue({ items: volumes, backup_dir: '/backup' })
  progress.mockReset().mockResolvedValueOnce({ task_id: '' })
    .mockResolvedValueOnce({ ...inventory, result: { total: volumes.length } }).mockResolvedValue(trial)
  await openInventory()
  await click('全选待转换')
  expect(dialog().text()).toContain('已选 10259 本')
  await click('清空勾选')
  await dialog().get('[aria-label="选择 四季/卷0.cbz"]').setValue(true)
  await dialog().get('[aria-label="盘点下一页"]').trigger('click')
  await dialog().get('[aria-label="选择 四季/卷42.cbz"]').setValue(true)
  await dialog().get('[aria-label="筛选已入库作品"]').setValue('卷18.cbz')
  expect(dialog().text()).toContain('筛选外 2 本')
  await click('全选筛选结果')
  expect(dialog().text()).toContain('已选 3 本')
  await click('试转')
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPTrial', 'I', ['10', '28', '52'])
})

it('按原始字节数排序再跳页，返回选择保留所在页，试转仍按盘点顺序提交', async () => {
  const volumes = Array.from({ length: 51 }, (_, i) =>
    ({ ...spring, gid: String(i), path: '卷' + i + '.cbz', bytes: (51 - i) * 500000 }))
  const missing = { ...items[3], gid: 'missing', bytes: 0, problem: '文件缺失' }
  list.mockResolvedValue({ items: [...volumes, missing], backup_dir: '/backup' })
  progress.mockResolvedValue(trial)
  await openInventory()
  const first = () => dialog().get('input[type="checkbox"]').attributes('value')
  expect(first()).toBe('0')
  await dialog().get('[aria-label="排序字段"]').setValue('bytes')
  expect(first()).toBe('50')
  await dialog().get('[aria-label="选择 卷50.cbz"]').setValue(true)
  const target = dialog().get('[aria-label="盘点页码"]')
  await target.setValue('3')
  await target.trigger('keydown.enter')
  expect(dialog().findAll('input[type="checkbox"]').map(input => input.attributes('value'))).toEqual(['0', 'missing'])
  await dialog().get('[aria-label="选择 卷0.cbz"]').setValue(true)
  await click('正式转换')
  await click('返回选择')
  expect(dialog().get('[aria-label="盘点翻页"]').text()).toContain('3 / 3')
  expect(dialog().get('input:checked').attributes('value')).toBe('0')
  await dialog().get('[aria-label="切换排序方向"]').trigger('click')
  expect(dialog().get('[aria-label="盘点翻页"]').text()).toContain('1 / 3')
  expect(first()).toBe('0')
  await dialog().get('[aria-label="切换排序方向"]').trigger('click')
  expect(first()).toBe('50')
  await click('试转')
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPTrial', 'I', ['0', '50'])
})

it('盘点读取失效能重新盘点，选择免备份作品时不带入上次目录，启动失败能返回', async () => {
  list.mockRejectedValueOnce(new Error('盘点已失效')).mockResolvedValue({ items, backup_dir: '/backup' })
  progress.mockResolvedValueOnce({ ...inventory, task_id: 'I2' })
    .mockResolvedValueOnce({ task_id: 'C', phase: 'webp_convert', status: 'failed', message: '磁盘不可用' })
  await openInventory()
  expect(dialog().get('[role=alert]').text()).toContain('盘点已失效')
  await click('重新盘点')
  await click('查看盘点')
  await click('全选待转换')
  await click('正式转换')
  expect(dialog().text()).toContain('/backup')
  await click('返回选择')
  await dialog().get('[aria-label="选择 四季/春.cbz"]').setValue(false)
  await click('正式转换')
  expect(dialog().text()).not.toContain('/backup')
  await click('确认转换')
  expect(invoke).toHaveBeenCalledWith(service + '.StartWebPConversion', 'I2', ['2'], '')
  expect(bar().text()).toContain('磁盘不可用')
  await click('返回选择')
  expect(dialog().findAll('input:checked')).toHaveLength(1)
})

it('恢复未读试转后没有旧勾选，可以直接重新盘点，保存不同书库目录后旧盘点失效', async () => {
  progress.mockReset().mockResolvedValueOnce({ ...trial, status: 'completed',
    result: { total: 2, success: 2, skipped: 0, failed: 0, webp } }).mockResolvedValueOnce(inventory)
    .mockResolvedValue({ ...inventory, task_id: 'I2' })
  app = mount(App, { attachTo: document.body })
  await flushPromises()
  expect(bar().text()).toContain('试转完成')
  await click('重新盘点')
  await click('查看盘点')
  expect(dialog().findAll('input:checked')).toHaveLength(0)
  await click('全选待转换')
  await click('关闭')
  await click('设置')
  await dialog().get('[aria-label="书库"]').setValue('/other')
  await click('保存设置')
  expect(app.get('header').text()).toContain('/other')
  expect(app.text()).not.toContain('查看盘点')
  await click('更多工具')
  await click('转换为 WebP')
  expect(inventoryTask).toHaveBeenCalledTimes(2)
})

it('重载后接续已请求的安全停止，不再倒数整批时间', async () => {
  progress.mockReset().mockResolvedValue({ ...trial, stopping: true })
  app = mount(App)
  await flushPromises()
  expect(button('当前一本完成后停止').element.disabled).toBe(true)
  expect(bar().text()).not.toContain('预计剩余')
})

it('试转的停止请求失败后可重试，最终完成仍保留错误，手动清除不影响本次结果', async () => {
  progress.mockReset().mockResolvedValue(trial)
  stopTask.mockRejectedValueOnce(new Error('暂时无法停止'))
  app = mount(App)
  await flushPromises()
  await click('安全停止')
  expect(button('安全停止').element.disabled).toBe(false)
  expect(bar().get('[role=alert]').text()).toContain('暂时无法停止')
  await push({ ...trial, status: 'completed', result: { total: 2, success: 2, skipped: 0, failed: 0, webp } })
  expect(bar().text()).toContain('试转完成')
  expect(bar().text()).toContain('暂时无法停止')
  await click('清除警告和错误')
  expect(bar().text()).toContain('试转完成')
  expect(bar().text()).not.toContain('暂时无法停止')
})
