import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import App from './App.vue'
import { dialogs, service } from './bridge'
import './test/dialog'

const { invoke, copy } = vi.hoisted(() => ({ invoke: vi.fn(), copy: vi.fn() }))
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: invoke }, Clipboard: { SetText: copy }, Events: { On: () => () => {} },
}))

const source = { id: 'disk', name: '移动硬盘', root: '/漫画', rules: [], ignored: [], disabled: false }
const page = {
  name: '工作库.db', writable: true, total: 0, page: 1, page_size: 20, items: [],
  stats: { total: 0, pending: 0, organized: 0, packed: 0, error: 0 },
}

let app: VueWrapper
afterEach(() => {
  app.unmount()
  vi.resetAllMocks()
})

function button(label: string) {
  const found = app.findAll('button').find(b => b.text() === label)
  expect(found, label).toBeDefined()
  return found!
}

async function click(label: string) {
  await button(label).trigger('click')
  await flushPromises()
}

async function open(results: Record<string, unknown> = {}) {
  const defaults: Record<string, unknown> = {
    Resume: page, Search: page, TaskProgress: { task_id: '' },
    LocalSources: [source], Select: source.root, SaveLocalSource: source, ...results,
  }
  invoke.mockImplementation(async (name: string) => {
    const method = name.split('.').pop()!
    if (!(method in defaults)) throw new Error(name)
    if (defaults[method] instanceof Error) throw defaults[method]
    return defaults[method]
  })
  app = mount(App, { attachTo: document.body })
  await flushPromises()
}

it('空工作库可单独添加本地来源，保存配置不会扫描或建档', async () => {
  await open({ LocalSources: [] })
  await click('本地来源')
  await click('添加来源')
  await app.get('[aria-label="来源名称"]').setValue('移动硬盘')
  await click('选择目录')
  expect(invoke).toHaveBeenCalledWith(dialogs + '.Select', 'directory')
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', { ...source, id: '' })
  expect(app.get('dialog').text()).toContain('/漫画')
  expect(invoke).not.toHaveBeenCalledWith(service + '.PreviewLocal', 'disk')
})

it('按原身份更换根目录、配置子目录规则与解除单本忽略，列明已导入作品的冲突', async () => {
  const disk = { ...source, ignored: [{ path: '封面', hash: 'original' }] }
  const message = '不能合并 四季/春 · local:123'
  await open({ LocalSources: [disk], SaveLocalSource: new Error(message) })
  await click('本地来源')
  await click('编辑')
  await app.get('[aria-label="根目录"]').setValue('/新盘')
  expect(app.get('dialog').text()).toContain('封面')
  await click('取消忽略')
  await click('添加规则')
  await app.get('[aria-label="相对目录"]').setValue('四季')
  await app.get('[aria-label="识别方式"]').setValue('images')
  await app.get('[aria-label="直接子目录"]').setValue('artist')
  await app.get('[aria-label="系列"]').setValue('四季')
  await app.get('[aria-label="合并图片"]').setValue(true)
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', {
    ...source, root: '/新盘', rules: [{
      path: '四季', mode: 'images', children: 'artist', series: '四季',
      artist: '', language: '', folder: '', group: '', merge: true,
    }],
  })
  expect(app.get('dialog [role=alert]').text()).toContain(message)
  await click('取消')
  await click('编辑')
  expect(app.get('dialog').text()).toContain('封面')
  expect(app.get<HTMLInputElement>('[aria-label="根目录"]').element.value).toBe('/漫画')
})

it('停用保留配置，移除前给出保留和删除数量并允许取消，确认携带预览标识', async () => {
  await open({ PreviewLocalRemoval: { token: 'check', keep: 5, remove: 2 }, RemoveLocalSource: undefined,
    SaveLocalSource: { ...source, disabled: true } })
  await click('本地来源')
  await click('停用')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', { ...source, disabled: true })
  expect(button('扫描预览').attributes('disabled')).toBeDefined()
  expect(button('启用')).toBeDefined()
  await click('移除')
  expect(invoke).toHaveBeenCalledWith(service + '.PreviewLocalRemoval', 'disk')
  expect(app.get('dialog').text()).toContain('保留 5 本')
  expect(app.get('dialog').text()).toContain('删除 2 本')
  await click('取消')
  expect(invoke).not.toHaveBeenCalledWith(service + '.RemoveLocalSource', 'disk', 'check')
  await click('移除')
  await click('确认移除')
  expect(invoke).toHaveBeenCalledWith(service + '.RemoveLocalSource', 'disk', 'check')
  expect(app.get('dialog').text()).not.toContain(source.name)
})

const metadata = {
  title: '四季', language: 'zh', category: '', series: '四季', number: '2-3', volume: '1',
  folder: '作者', url: '', notes: '', tags: [{ namespace: 'artist', name: '春' }],
}
function candidate(path: string, state = 'new', gid = '', mixed = false) {
  const item = { path, kind: path.endsWith('.zip') ? 'zip' : 'dir', pages: 18, mixed,
    metadata, warnings: ['XML 与目录规则冲突'] }
  return { item, state, gid, matches: null, current: null }
}

async function scan(...items: object[]) {
  await open({ PreviewLocal: { token: 'review', items, warnings: ['未扫描离线目录'] }, ApplyLocal: undefined })
  await click('本地来源')
  await click('扫描预览')
  expect(invoke).toHaveBeenCalledWith(service + '.PreviewLocal', 'disk')
}

it('预览混放图片与 ZIP，勾选导入或持续忽略，取消勾选仅本次跳过', async () => {
  await scan(candidate('四季', 'new', '', true), candidate('四季/春.zip', 'new', '', true), candidate('夏'))
  const dialog = app.get('dialog')
  for (const text of ['移动硬盘', '未扫描离线目录', 'XML 与目录规则冲突', '图片目录', 'ZIP', '18 页', '混放', '待整理', '未分组']) {
    expect(dialog.text()).toContain(text)
  }
  const pick = (path: string) => app.get<HTMLInputElement>('[aria-label="选择 ' + path + '"]')
  expect(pick('四季').element.checked).toBe(false)
  expect(pick('四季/春.zip').element.checked).toBe(false)
  expect(pick('夏').element.checked).toBe(true)
  await pick('夏').setValue(false)
  await app.get('[aria-label="处理 四季"]').setValue('ignore')
  await pick('四季/春.zip').setValue(true)
  await click('确认处理')
  expect(invoke).toHaveBeenCalledWith(service + '.ApplyLocal', 'disk', 'review', [
    { path: '四季', action: 'ignore', gid: '' },
    { path: '四季/春.zip', action: 'import', gid: '' },
  ])
  expect(invoke).toHaveBeenCalledWith(service + '.Search', 1, '', '')
})

it('修正识别资料与标签后仅提交本书修正值，重用规则要先展示差异并单独选择', async () => {
  const previous = { ...metadata, title: '旧标题', language: 'ja', tags: [] }
  await scan(candidate('春'), { ...candidate('夏', 'same', 'local:2'), current: previous })
  expect(app.get('dialog').text()).toContain('旧标题')
  expect(app.get('dialog').text()).toContain('ja')
  expect(app.get<HTMLInputElement>('[aria-label="选择 夏"]').element.checked).toBe(false)
  await click('修正资料')
  await app.get('[aria-label="原标题"]').setValue('春日')
  await app.get('[aria-label="标签原名"]').setValue('画师')
  await app.get('[aria-label="选择 夏"]').setValue(true)
  await click('确认处理')
  expect(invoke).toHaveBeenCalledWith(service + '.ApplyLocal', 'disk', 'review', [
    { path: '春', action: 'import', gid: '', metadata: { ...metadata, title: '春日', tags: [{ namespace: 'artist', name: '画师' }] } },
    { path: '夏', action: 'reapply', gid: 'local:2' },
  ])
})

it('换图默认跳过，只批量接受筛选范围内的替换，可改为另建新书', async () => {
  await scan(candidate('四季/春', 'changed', 'local:1'), candidate('四季/夏', 'changed', 'local:2'),
    candidate('别册', 'changed', 'local:3'), candidate('特典', 'changed', 'local:4'))
  expect(app.get('dialog').text()).toContain('原件变化')
  expect(button('确认处理').attributes('disabled')).toBeDefined()
  await app.get('[aria-label="筛选候选"]').setValue('四季/')
  await click('接受筛选中的替换')
  await app.get('[aria-label="筛选候选"]').setValue('')
  await app.get('[aria-label="处理 特典"]').setValue('import')
  expect(app.get('dialog').text()).toContain('保留旧记录')
  expect(app.get('dialog [role=status]').text()).toContain('接受替换 2')
  await click('确认处理')
  expect(invoke).toHaveBeenCalledWith(service + '.ApplyLocal', 'disk', 'review', [
    { path: '四季/春', action: 'replace', gid: 'local:1' },
    { path: '四季/夏', action: 'replace', gid: 'local:2' },
    { path: '特典', action: 'import', gid: 'local:4' },
  ])
})

it('唯一移动和接回默认勾选，重复不默认导入，非唯一接回选择编号并阻止多本抢占同一编号', async () => {
  const pending = { ...candidate('冬', 'reconnect'), matches: ['local:4'] }
  const other = { ...candidate('冬.zip', 'reconnect'), matches: ['local:4', 'local:5'] }
  await scan(candidate('春', 'moved', 'local:1'), candidate('夏', 'reconnect', 'local:2'),
    { ...candidate('秋', 'duplicate'), matches: ['local:3'] }, pending, other)
  expect(app.get('dialog').text()).toContain('local:3')
  expect(app.get<HTMLInputElement>('[aria-label="选择 冬"]').element.checked).toBe(false)
  await app.get('[aria-label="接回编号 冬"]').setValue('local:4')
  await app.get('[aria-label="接回编号 冬.zip"]').setValue('local:4')
  expect(button('确认处理').attributes('disabled')).toBeDefined()
  expect(app.get('dialog [role=alert]').text()).toContain('local:4')
  await app.get('[aria-label="接回编号 冬.zip"]').setValue('local:5')
  await click('确认处理')
  expect(invoke).toHaveBeenCalledWith(service + '.ApplyLocal', 'disk', 'review', [
    { path: '春', action: 'move', gid: 'local:1' },
    { path: '夏', action: 'reconnect', gid: 'local:2' },
    { path: '冬', action: 'reconnect', gid: 'local:4' },
    { path: '冬.zip', action: 'reconnect', gid: 'local:5' },
  ])
})

it('确认合并目录移动后，编辑来源看到新路径的合并规则', async () => {
  const moved = candidate('新名', 'moved', 'local:1')
  moved.item.kind = 'merge'
  await scan(moved)
  const rules = [{ path: '新名', merge: true, artist: '', language: '', folder: '', group: '', children: '', mode: '', series: '' }]
  invoke.mockImplementation(async (name: string) => {
    if (name === service + '.LocalSources') return [{ ...source, rules }]
    if (name === service + '.Search') return page
  })
  await click('确认处理')
  await click('编辑')
  expect(app.get<HTMLInputElement>('[aria-label="相对目录"]').element.value).toBe('新名')
  expect(app.get<HTMLInputElement>('[aria-label="合并图片"]').element.checked).toBe(true)
})

it('清理失效记录需再次确认，原件恢复时保留错误提示与选择', async () => {
  const items = [candidate('旧书', 'missing', 'local:1')]
  const warnings = ['有登记 原件缺失，保留入库登记：local:2']
  await open({ PreviewLocal: { token: 'missing', items, warnings }, ApplyLocal: new Error('预览已失效') })
  await click('本地来源')
  await click('扫描预览')
  expect(button('确认处理').attributes('disabled')).toBeDefined()
  expect(app.get('dialog').text()).toContain(warnings[0])
  expect(app.find('[aria-label="选择 有登记"]').exists()).toBe(false)
  await app.get('[aria-label="选择 旧书"]').setValue(true)
  await click('确认处理')
  expect(app.get('dialog').text()).toContain('删除 1 本')
  const request = [service + '.ApplyLocal', 'disk', 'missing', [{ path: '旧书', action: 'cleanup', gid: 'local:1' }]]
  expect(invoke).not.toHaveBeenCalledWith(...request)
  await click('确认清理并处理')
  expect(invoke).toHaveBeenCalledWith(...request)
  expect(app.get('dialog [role=alert]').text()).toContain('预览已失效')
  expect(app.get<HTMLInputElement>('[aria-label="选择 旧书"]').element.checked).toBe(true)
})

it('分页保留选择，批量勾选普通新书排除混放项，并提示筛选外的提交范围', async () => {
  await scan(...Array.from({ length: 26 }, (_, i) => candidate('卷/' + i)), candidate('封面', 'new', '', true))
  await click('取消筛选内勾选')
  expect(button('确认处理').attributes('disabled')).toBeDefined()
  await click('勾选普通新书')
  expect(app.get('dialog [role=status]').text()).toContain('作为新书导入 26')
  await app.get('[aria-label="预览翻页"]').findAll('button')[1].trigger('click')
  await app.get('[aria-label="选择 卷/25"]').setValue(false)
  await app.get('[aria-label="筛选候选"]').setValue('卷/1')
  expect(app.get('dialog [role=status]').text()).toContain('筛选外 14 本')
  await click('取消')
  expect(invoke.mock.calls.some(([method]) => method === service + '.ApplyLocal')).toBe(false)
})

const zip = {
  gid: 'local:26a8dd4b-83f0-4157-9ad9-9fa90f484749', title: '四季合包', final_title: '', status: 'pending',
  source_kind: 'zip', source_name: source.name, source_path: '/漫画/春.zip', source_exists: true,
  has_token: false, suggested_folder: '温室', tags: [{ id: 1, namespace: 'artist', name: '甲', origin: 'local' }], series: [],
}
const result = { ...page, total: 1, items: [zip], stats: { ...page.stats, pending: 1, total: 1 } }

it('来源类型和名称可与关键词、状态和精确标签搭配筛选，清除后回到全库', async () => {
  await open({ Resume: result, SearchSource: result, Detail: zip })
  const filter = app.get('[aria-label="漫画来源"]')
  expect(filter.text()).toContain(source.name)
  await app.get('[aria-label="搜索标题"]').setValue(zip.gid)
  await filter.setValue('local')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(service + '.SearchSource', 1, zip.gid, '', 'local', null)
  await filter.setValue('disk')
  await flushPromises()
  await app.get('[aria-label="仪表盘"]').findAll('button')[1].trigger('click')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(service + '.SearchSource', 1, zip.gid, 'pending', 'disk', null)
  await click(zip.title)
  await click('甲')
  expect(invoke).toHaveBeenCalledWith(service + '.SearchSource', 1, '', '', 'disk', { namespace: 'artist', name: '甲' })
  await click('清除筛选')
  expect(invoke).toHaveBeenCalledWith(service + '.Search', 1, '', '')
})

it.each([
  ['zip', '/漫画/春.zip', '/漫画', 'ZIP'],
  ['zip', 'E:\\秋.zip', 'E:\\', 'ZIP'],
  ['dir', '/漫画/春', '/漫画/春', '图片目录'],
  ['merge', '/漫画/冬', '/漫画/冬', '合并目录'],
])('本地 %s 详情可复制完整编号、查看来源和建议分组，打开 %s 的目录，无 EhViewer 提示',
  async (source_kind, source_path, root, label) => {
    const detail = { ...zip, source_kind, source_path }
    await open({ Resume: { ...result, items: [detail] }, Detail: detail, Reveal: undefined })
    const list = app.get('[aria-label="漫画列表"]')
    expect(list.text()).toContain(source.name)
    expect(list.text()).not.toContain('无EHV')
    await click(zip.title)
    const aside = app.get('aside').text()
    for (const text of [source_path, label, source.name, '建议分组', '温室']) expect(aside).toContain(text)
    expect(aside).not.toMatch(/EhViewer|刷新标签|导出库|原站/)
    await click('复制编号')
    expect(copy).toHaveBeenCalledWith(zip.gid)
    await app.get('[aria-label="打开源目录"]').trigger('click')
    expect(invoke).toHaveBeenCalledWith(dialogs + '.Reveal', root)
  })

const folder = { name: '温室', children: [{ name: zip.title, gid: zip.gid, status: 'organized' }] }

it('按完整本地编号在树中定位，目录刷新跳过本地作品，系列预览区分特典', async () => {
  const detected = {
    name: '四季', target_folder: '温室', candidates: [],
    members: [{ gid: zip.gid, chapter: '2', is_special: true, title: '番外' }],
  }
  await open({ Tree: [folder], DetectSeries: { token: 'series', groups: [detected], skipped: [], singles: [] } })
  await click('目录树')
  await app.get('[aria-label="搜索目录树"]').setValue(zip.gid)
  const tree = app.get('[aria-label="漫画目录树"]')
  expect(tree.text()).toContain(zip.title)
  await tree.get('[data-folder="温室"]').trigger('click')
  expect(app.text()).not.toContain('刷新目录标签')
  await click('识别系列 · 本目录')
  expect(app.get('[aria-label="系列识别预览"]').text()).toContain('SP2')
})

it('只读库的本地作品在后续页面时仍可按来源名筛选，禁止管理来源', async () => {
  const first = { ...result, writable: false, total: 2, page_size: 1,
    items: [{ gid: 'ehv:1', title: '旧书', status: 'pending', has_token: true }] }
  await open({ Resume: first, SearchSource: { ...result, writable: false } })
  const filter = app.get('[aria-label="漫画来源"]')
  expect(filter.text()).toContain(source.name)
  await filter.setValue('disk')
  await flushPromises()
  expect(app.get('tbody').text()).toContain(zip.title)
  expect(app.get('header').text()).not.toContain('本地来源')
})

it('重用资料规则时可修正识别出的原始卷章，只有勾选才提交', async () => {
  await scan({ ...candidate('夏', 'same', 'local:2'), current: metadata })
  await click('修正资料')
  await app.get('[aria-label="章节号"]').setValue('4')
  expect(button('确认处理').attributes('disabled')).toBeDefined()
  await app.get('[aria-label="选择 夏"]').setValue(true)
  await click('确认处理')
  expect(invoke).toHaveBeenCalledWith(service + '.ApplyLocal', 'disk', 'review', [
    { path: '夏', action: 'reapply', gid: 'local:2', metadata: { ...metadata, number: '4' } },
  ])
})
