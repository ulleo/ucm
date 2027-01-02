import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import App from './App.vue'
import { dialogs, service } from './bridge'
import './test/dialog'

const { invoke, copy, events } = vi.hoisted(() => ({ invoke: vi.fn(), copy: vi.fn(), events: vi.fn() }))
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: invoke }, Clipboard: { SetText: copy }, Events: { On: events },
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
  events.mockReturnValue(() => {})
  const defaults: Record<string, unknown> = {
    Resume: page, Search: page, Settings: { database: '/work.db', kavita_library: '/书库', ehviewer_download: '', ehviewer_database: '' }, TaskProgress: { task_id: '' },
    StartLocalPreview: 'scan', StartLocalApply: 'apply', TaskSeen: true, PendingLocalPreview: null,
    LocalSources: [source], Select: source.root, SaveLocalSource: source,
    EHHistory: { pending: false, key: '', previous: '' }, ...results,
  }
  invoke.mockImplementation(async (name: string, arg) => {
    const method = name.split('.').pop()!
    if (method === 'TaskProgress' && arg && !(method in results)) {
      const preview = defaults.LocalPreviewResult as { source: typeof source; items: unknown[] }
      return {
        task_id: arg, phase: arg === 'scan' ? 'local_preview' : 'local_apply', status: 'completed',
        result: { source_id: preview.source.id, source_name: preview.source.name, total: preview.items.length, new: 1 },
      }
    }
    if (!(method in defaults)) throw new Error(name)
    if (defaults[method] instanceof Error) throw defaults[method]
    if (typeof defaults[method] === 'function') return defaults[method](arg)
    if (method === 'Configure') defaults.Settings = { ...arg.paths, ehviewer_download: arg.paths.ehviewer_download.replace(/^~/, '/home') }
    return defaults[method]
  })
  app = mount(App, { attachTo: document.body })
  await flushPromises()
}

it('空工作库可单独添加本地来源，保存配置不会扫描或建档', async () => {
  await open({ LocalSources: [] })
  await click('漫画来源')
  await click('添加本地目录')
  await app.get('[aria-label="来源名称"]').setValue('移动硬盘')
  await click('选择目录')
  expect(invoke).toHaveBeenCalledWith(dialogs + '.Select', 'directory')
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', { ...source, id: '' })
  expect(app.get('dialog').text()).toContain('/漫画')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartLocalPreview', 'disk')
})

it('本地目录按全量排序和跳页，编辑定位到保存后的来源，移除末页最后一项回到有效页', async () => {
  const sources = Array.from({ length: 51 }, (_, i) =>
    ({ ...source, id: 'disk' + i, name: '来源' + (51 - i), root: '/漫画' + i }))
  const saved = { ...sources[0], name: '来源0' }
  await open({ LocalSources: sources, SaveLocalSource: saved,
    PreviewLocalRemoval: { token: 'check', keep: 0, remove: 0 }, RemoveLocalSource: undefined })
  await click('漫画来源')
  const rows = () => app.findAll('dialog article h4').map(h => h.text())
  const jump = async () => {
    const target = app.get('[aria-label="本地目录页码"]')
    await target.setValue('3')
    await target.trigger('keydown.enter')
  }
  expect(rows()).toHaveLength(25)
  expect(rows()[0]).toBe('来源51')
  await app.get('dialog [aria-label="排序字段"]').setValue('name')
  expect(rows().slice(0, 3)).toEqual(['来源1', '来源2', '来源3'])
  await jump()
  expect(rows()).toEqual(['来源51'])
  await click('编辑')
  await app.get('[aria-label="来源名称"]').setValue(saved.name)
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', saved)
  expect(rows()[0]).toBe('来源0')
  await jump()
  await click('移除')
  await click('确认移除')
  expect(invoke).toHaveBeenCalledWith(service + '.RemoveLocalSource', 'disk1', 'check')
  expect(app.get('[aria-label="本地目录翻页"]').text()).toContain('2 / 2')
  expect(rows().at(-1)).toBe('来源49')
})

it('按原身份更换根目录、配置子目录规则与解除单本忽略，列明已导入作品的冲突', async () => {
  const disk = { ...source, ignored: [{ path: '封面', hash: 'original' }] }
  const message = '不能合并 四季/春 · local:123'
  await open({ LocalSources: [disk], SaveLocalSource: new Error(message) })
  await click('漫画来源')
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
  await click('漫画来源')
  await click('停用')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', { ...source, disabled: true })
  expect(button('快速扫描并预览').attributes('disabled')).toBeDefined()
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

it('点击本地预览警告中的 GID 查看详情，再打开预览保留勾选', async () => {
  const gid = 'local:12345678-1234-4abc-89ab-123456789abc'
  await open({
    LocalPreviewResult: { source, token: 'review', items: [candidate('夏')], warnings: ['春 原件缺失，保留入库登记：' + gid] },
    Detail: { gid, title: '春', status: 'packed', tags: [], series: [], source_exists: false }, Cover: '',
  })
  await click('漫画来源')
  await click('快速扫描并预览')
  await click('查看预览')
  const choice = () => app.get<HTMLInputElement>('dialog[open] [aria-label="选择 夏"]')
  await choice().setValue(false)
  await click(gid)
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(invoke).toHaveBeenCalledWith(service + '.Detail', gid)
  expect(app.get('[aria-label="漫画详情"] h2').text()).toBe('春')
  await click('查看预览')
  expect(choice().element.checked).toBe(false)
  expect(invoke.mock.calls.filter(([method]) => method === service + '.LocalPreviewResult')).toHaveLength(1)
})

async function scan(...items: object[]) {
  await open({ LocalPreviewResult: { source, token: 'review', items, warnings: ['未扫描离线目录'] } })
  await click('漫画来源')
  await click('快速扫描并预览')
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalPreview', 'disk')
  expect(app.find('dialog[open]').exists()).toBe(false)
  await click('查看预览')
  expect(invoke).toHaveBeenCalledWith(service + '.LocalPreviewResult', 'scan')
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
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'review', [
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
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'review', [
    { path: '春', action: 'import', gid: '', metadata: { ...metadata, title: '春日', tags: [{ namespace: 'artist', name: '画师' }] } },
    { path: '夏', action: 'reapply', gid: 'local:2' },
  ])
})

it('批量设置仅暂存筛选内已选的可编辑项，保留单本修正，并可按作品撤销', async () => {
  await scan(candidate('卷/春'), candidate('卷/夏', 'same', 'local:2'), candidate('卷/秋'), candidate('卷/冬'),
    candidate('卷/别册', 'moved', 'local:3'), candidate('合集'))
  await app.get('[aria-label="选择 卷/夏"]').setValue(true)
  await app.get('[aria-label="选择 卷/秋"]').setValue(false)
  await app.get('[aria-label="筛选候选"]').setValue('卷/')
  await click('修正资料')
  await app.get('[aria-label="原标题"]').setValue('春日')
  const modal = () => app.get('dialog[aria-label="批量设置标签"]')
  await click('批量设置标签')
  expect(button('应用到 3 本').attributes('disabled')).toBeDefined()
  await modal().get('[aria-label="标签名称"]').setValue(' 甲 ')
  await click('添加')
  await modal().get('[aria-label="标签类型"]').setValue('group')
  await modal().get('[aria-label="标签名称"]').setValue('春光社')
  await modal().get('[aria-label="语言"]').setValue('zh')
  await modal().get('[aria-label="分类"]').setValue('Manga')
  await modal().get('input[value="replace"]').setValue()
  await click('应用到 3 本')
  expect(app.findAll('[aria-label^="撤销 "]')).toHaveLength(3)
  expect(app.get('article').text()).toContain('社团 · 春光社')
  await app.get('[aria-label="撤销 卷/冬 的第 1 次批量设置"]').trigger('click')
  await app.get('[aria-label="处理 卷/春"]').setValue('ignore')
  expect(app.findAll('[aria-label^="撤销 "]')).toHaveLength(1)
  await app.get('[aria-label="处理 卷/春"]').setValue('import')
  await app.get('[aria-label="筛选候选"]').setValue('卷/夏')
  await click('批量设置标签')
  await modal().get('[aria-label="标签类型"]').setValue('')
  await modal().get('[aria-label="命名空间"]').setValue('语言')
  await modal().get('[aria-label="标签名称"]').setValue('中文')
  await click('应用到 1 本')
  expect(app.get('article').text()).toContain('语言 · zh')
  expect(app.get('article').text()).toContain('自定义「语言」 · 中文')
  expect(invoke.mock.calls.some(([name]) => /\.(StartLocalApply|BatchSetTags)$/.test(name))).toBe(false)
  await click('确认处理')
  const first = { tags: [{ namespace: 'artist', name: '甲' }, { namespace: 'group', name: '春光社' }],
    replace: true, language: 'zh', category: 'Manga' }
  const extra = { tags: [{ namespace: '语言', name: '中文' }], replace: false, language: '', category: '' }
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'review', [
    { path: '卷/春', action: 'import', gid: '', metadata: { ...metadata, title: '春日' }, batch: [first] },
    { path: '卷/夏', action: 'reapply', gid: 'local:2', batch: [first, extra] },
    { path: '卷/冬', action: 'import', gid: '' },
    { path: '卷/别册', action: 'move', gid: 'local:3' },
    { path: '合集', action: 'import', gid: '' },
  ])
})

it('预览批量标签跨页应用，改为忽略或取消勾选的作品不写入标签', async () => {
  await scan(...Array.from({ length: 27 }, (_, i) => candidate('卷/' + i)))
  await click('批量设置标签')
  await app.get('[aria-label="标签类型"]').setValue('language')
  await app.get('[aria-label="标签名称"]').setValue('chinese')
  await click('应用到 27 本')
  await click('取消')
  await click('继续核对')
  await app.get('[aria-label="预览翻页"]').findAll('button')[1].trigger('click')
  expect(app.get('article').text()).toContain('语言标签 · chinese')
  await app.get('[aria-label="处理 卷/25"]').setValue('ignore')
  await app.get('[aria-label="选择 卷/26"]').setValue(false)
  expect(button('批量设置标签').attributes('disabled')).toBeUndefined()
  await app.get('[aria-label="筛选候选"]').setValue('卷/25')
  expect(button('批量设置标签').attributes('disabled')).toBeDefined()
  await click('确认处理')
  const choices = invoke.mock.calls.find(([name]) => name === service + '.StartLocalApply')![3]
  expect(choices).toHaveLength(26)
  expect(choices[24].batch).toEqual([{ tags: [{ namespace: 'language', name: 'chinese' }],
    replace: false, language: '', category: '' }])
  expect(choices[25]).toEqual({ path: '卷/25', action: 'ignore', gid: '' })
})

it('扫描预览按页数和识别资料排序，跳页保留修正与勾选，按扫描顺序提交', async () => {
  const books = Array.from({ length: 51 }, (_, i) => {
    const book = candidate('卷/' + i)
    book.item.pages = 51 - i
    book.item.metadata = { ...metadata, volume: String(51 - i) }
    return { ...book, volume_rank: 50 - i }
  })
  const missing = candidate('失效', 'missing', 'local:1')
  missing.item.pages = 0
  await scan(...books, missing)
  await click('取消筛选内勾选')
  const sort = app.get('dialog[open] [aria-label="排序字段"]')
  await sort.setValue('pages')
  expect(app.get('article input').attributes('aria-label')).toBe('选择 卷/50')
  await app.get('[aria-label="选择 卷/50"]').setValue(true)
  await click('修正资料')
  await app.get('[aria-label="原标题"]').setValue('春日')
  await app.get('[aria-label="预览页码"]').setValue('3')
  await click('跳转')
  expect(app.findAll('article input').map(input => input.attributes('aria-label'))).toEqual(['选择 卷/0', '选择 失效'])
  await app.get('[aria-label="选择 卷/0"]').setValue(true)
  await sort.setValue('volume')
  expect(app.get('[aria-label="预览翻页"]').text()).toContain('1 / 3')
  expect(app.get<HTMLInputElement>('[aria-label="原标题"]').element.value).toBe('春日')
  await click('导入 2 本')
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'review', [
    { path: '卷/0', action: 'import', gid: '' },
    { path: '卷/50', action: 'import', gid: '', metadata: { ...metadata, volume: '1', title: '春日' } },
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
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'review', [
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
  const filter = app.get('[aria-label="筛选候选"]')
  await filter.setValue('local:3')
  expect(app.findAll('article')).toHaveLength(1)
  expect(app.find('[aria-label="选择 秋"]').exists()).toBe(true)
  await filter.setValue('  LOCAL:4  ')
  expect(app.findAll('article')).toHaveLength(2)
  await app.get('[aria-label="候选状态"]').setValue('duplicate')
  expect(app.findAll('article')).toHaveLength(0)
  await app.get('[aria-label="候选状态"]').setValue('reconnect')
  expect(app.get('dialog [role=status]').text()).toContain('含筛选外 2 本')
  await app.get('[aria-label="接回编号 冬.zip"]').setValue('local:5')
  await click('确认处理')
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'review', [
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
    if (name === service + '.StartLocalApply') return 'apply'
    if (name === service + '.TaskSeen') return true
    if (name === service + '.TaskProgress') return { task_id: 'apply', phase: 'local_apply', status: 'completed',
      result: { source_id: 'disk', source_name: source.name, total: 1, new: 0 } }
    if (name === service + '.Search') return page
  })
  await click('确认处理')
  await click('漫画来源')
  await click('编辑')
  expect(app.get<HTMLInputElement>('[aria-label="相对目录"]').element.value).toBe('新名')
  expect(app.get<HTMLInputElement>('[aria-label="合并图片"]').element.checked).toBe(true)
})

it('清理失效记录需再次确认，原件恢复时保留错误提示与选择', async () => {
  const items = [candidate('旧书', 'missing', 'local:1')]
  const warnings = ['有登记 原件缺失，保留入库登记：local:2']
  await open({ LocalPreviewResult: { source, token: 'missing', items, warnings }, StartLocalApply: new Error('预览已失效') })
  await click('漫画来源')
  await click('快速扫描并预览')
  await click('查看预览')
  expect(button('确认处理').attributes('disabled')).toBeDefined()
  expect(app.get('dialog').text()).toContain(warnings[0])
  expect(app.find('[aria-label="选择 有登记"]').exists()).toBe(false)
  await app.get('[aria-label="选择 旧书"]').setValue(true)
  await click('确认处理')
  expect(app.get('dialog').text()).toContain('删除 1 本')
  await app.get('dialog[open]').trigger('cancel')
  expect(app.findAll('dialog[open]')).toHaveLength(1)
  expect(app.get<HTMLInputElement>('[aria-label="选择 旧书"]').element.checked).toBe(true)
  await click('确认处理')
  const request = [service + '.StartLocalApply', 'disk', 'missing', [{ path: '旧书', action: 'cleanup', gid: 'local:1' }]]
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
  expect(app.findAll('dialog[open]')).toHaveLength(2)
  await click('继续核对')
  expect(app.get('dialog [role=status]').text()).toContain('筛选外 14 本')
  await app.get('dialog[open]').trigger('cancel')
  await click('放弃更改')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(invoke.mock.calls.some(([method]) => method === service + '.StartLocalApply')).toBe(false)
})

it.each([false, true])('展开资料后未改内容可直接关闭，手动恢复原值 %s', async restore => {
  const book = candidate('春')
  await scan({ ...book, item: { ...book.item, metadata: { ...metadata, tags: null } } })
  await click('修正资料')
  if (restore) {
    const title = app.get('[aria-label="原标题"]')
    await title.setValue('春日')
    await title.setValue(metadata.title)
    await click('添加标签')
    await click('删除标签')
  }
  await app.get('dialog[open]').trigger('cancel')
  expect(app.find('dialog[open]').exists()).toBe(false)
})

it('Esc 退出前确认单本修正，还原资料与勾选后直接关闭', async () => {
  await scan(candidate('春'))
  await click('修正资料')
  await app.get('[aria-label="原标题"]').setValue('春日')
  await app.get('dialog[open]').trigger('cancel')
  await click('继续核对')
  expect(app.get<HTMLInputElement>('[aria-label="原标题"]').element.value).toBe('春日')
  await app.get('[aria-label="原标题"]').setValue(metadata.title)
  await app.get('[aria-label="标签原名"]').setValue('春雪')
  await click('取消')
  await click('继续核对')
  expect(app.get<HTMLInputElement>('[aria-label="标签原名"]').element.value).toBe('春雪')
  await click('还原资料')
  const pick = app.get('[aria-label="选择 春"]')
  await pick.setValue(false)
  await pick.setValue(true)
  await click('取消')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(invoke.mock.calls.some(([method]) => method === service + '.StartLocalApply')).toBe(false)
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
    expect(list.text()).not.toContain('缺资料')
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
  expect(app.get('header').text()).not.toContain('漫画来源')
})

it('重用资料规则时可修正识别出的原始卷章，只有勾选才提交', async () => {
  await scan({ ...candidate('夏', 'same', 'local:2'), current: metadata })
  await click('修正资料')
  await app.get('[aria-label="章节号"]').setValue('4')
  expect(button('确认处理').attributes('disabled')).toBeDefined()
  await app.get('[aria-label="选择 夏"]').setValue(true)
  await click('确认处理')
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'review', [
    { path: '夏', action: 'reapply', gid: 'local:2', metadata: { ...metadata, number: '4' } },
  ])
})

it('未配置目标目录时可从工具栏进入工作库设置，不会直接发起打包', async () => {
  await open({ Settings: { database: '/work.db', kavita_library: '' } })
  await click('选择目标目录')
  expect(app.get('#tab-library').attributes('aria-selected')).toBe('true')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartPackAll')
})

it('空库入口直接给出两种原件类型，只有打包和从 CBZ 恢复依赖目标目录', async () => {
  await open({ LocalSources: [], Settings: { database: '/work.db', kavita_library: '' } })
  expect(app.get('header').text()).toContain('选择目标目录')
  expect(button('批量打包').attributes('disabled')).toBeDefined()
  await click('更多工具')
  expect(app.get('#library-tools button').text()).toContain('请先在设置中选择目标目录')
  expect(app.get('#library-tools button').attributes('disabled')).toBeDefined()
  await click('添加漫画来源')
  expect(button('添加本地目录').element.matches(':disabled')).toBe(false)
  expect(button('设置 EhViewer').element.matches(':disabled')).toBe(false)
  expect(app.get('dialog').text()).not.toContain('CBZ')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartScan')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartTargetScan')
})

it.each(['/mnt/书架/EX/', 'E:\\漫画\\EX'])('本地目录 %s 默认用文件夹名建源，保存并预览后确认才写入新书', async root => {
  const saved = { ...source, root, name: 'EX' }
  await open({ LocalSources: [], Select: root, SaveLocalSource: saved,
    LocalPreviewResult: { source: saved, token: 'trial', items: [candidate('四季.zip')] } })
  await click('漫画来源')
  await click('添加本地目录')
  expect(app.get('dialog details').attributes('open')).toBeUndefined()
  await click('选择目录')
  await click('保存并预览')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', { ...saved, id: '' })
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalPreview', 'disk')
  expect(app.get('[aria-label="后台任务"]').text()).toContain('EX')
  expect(invoke).not.toHaveBeenCalledWith(service + '.LocalPreviewResult', 'scan')
  await click('查看预览')
  expect(app.get('dialog h2').text()).toContain('扫描预览 · EX')
  expect(invoke.mock.calls.some(([name]) => name.endsWith('.StartLocalApply'))).toBe(false)
  await click('导入 1 本')
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalApply', 'disk', 'trial', [
    { path: '四季.zip', action: 'import', gid: '' },
  ])
  expect(app.get('[aria-label="后台任务"]').text()).toContain('1 本新书已加入「待整理」')
})

it('保存成功后预览失败保留新来源，可以只重试预览', async () => {
  await open({ StartLocalPreview: new Error('读取原件失败') })
  await click('漫画来源')
  await click('添加本地目录')
  await click('选择目录')
  await click('保存并预览')
  expect(app.get('[aria-label="后台任务"] [role=alert]').text()).toContain('读取原件失败')
  await click('漫画来源')
  await click('快速扫描并预览')
  expect(invoke.mock.calls.filter(([method]) => method.endsWith('.SaveLocalSource'))).toHaveLength(1)
  expect(invoke.mock.calls.filter(([method]) => method.endsWith('.StartLocalPreview'))).toHaveLength(2)
})

it('EhViewer 从同一个入口配置。保留书库和翻译路径，不读取凭据，不自动同步，不能添加第二个', async () => {
  const paths = { database: '/work.db', kavita_library: '/书库', translations: '/tags', ehviewer_download: '', ehviewer_database: '' }
  await open({ Settings: paths, Configure: page, Select: '~/下载/EhViewer' })
  expect(app.get('header').text()).toContain('目标目录 · /书库')
  await click('漫画来源')
  await click('设置 EhViewer')
  await click('选择目录')
  expect(invoke).toHaveBeenCalledWith(dialogs + '.Select', 'directory')
  await click('选择文件')
  expect(invoke).toHaveBeenCalledWith(dialogs + '.Select', 'file')
  await app.get('#export').setValue('/导出.db')
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.Configure', { mode: 'save', legacy_config: '', legacy_database: '',
    expected_ehviewer_database: '', paths: { ...paths, ehviewer_download: '~/下载/EhViewer', ehviewer_database: '/导出.db' } })
  expect(invoke).not.toHaveBeenCalledWith(service + '.NetworkSettings')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartScan')
  expect(app.get('dialog').text()).not.toContain('设置 EhViewer')
  expect(app.get('dialog').text()).toContain('直接同步')
  expect(button('快速扫描')).toBeDefined()
  expect(button('快速扫描并预览')).toBeDefined()
  expect(app.get('dialog').text()).toContain('直接更新入库状态')
  expect(app.get('dialog').text()).toContain(source.name)
  await click('编辑 EhViewer')
  await app.get('#downloads').setValue('/错误目录')
  await click('取消')
  expect(app.get('dialog').text()).not.toContain('/错误目录')
  expect(app.get('dialog').text()).toContain('/home/下载/EhViewer')
})

it('从上一份导出库手动回退只修改草稿，保存后切换路径，不触发扫描', async () => {
  const paths = { database: '/work.db', ehviewer_download: '/downloads', ehviewer_database: '/current.db' }
  await open({ Settings: paths, EHHistory: { previous: '/previous.db', key: '原回执', pending: false }, Configure: page })
  await click('漫画来源')
  await click('编辑 EhViewer')
  expect(app.get('dialog').text()).toContain('上一份导出库 · /previous.db')
  expect(app.get('dialog').text()).not.toContain('重试清理旧导出库')
  await click('改用上一份')
  expect(app.get<HTMLInputElement>('#export').element.value).toBe('/previous.db')
  expect(invoke.mock.calls.some(([name]) => name.endsWith('.Configure'))).toBe(false)
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.Configure', expect.objectContaining({
    expected_ehviewer_database: '/current.db', ehviewer_rollback_key: '原回执', paths: { ...paths, ehviewer_database: '/previous.db' },
  }))
  expect(app.get('dialog').text()).toContain('导出库 · /previous.db')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartScan')
})

it('从来源设置按当前工作库重试历史清理，回执过期时先重查，保留编辑内容且无需再次同步', async () => {
  const paths = { database: '/甲.db', ehviewer_download: '/下载', ehviewer_database: '/当前.db' }
  const history = vi.fn()
    .mockResolvedValueOnce({ pending: true, key: '甲-第一次', previous: '/上次.db' })
    .mockResolvedValueOnce({ pending: true, key: '甲-第二次', previous: '/上次.db' })
    .mockResolvedValue({ pending: false, key: '甲-第二次', previous: '/上次.db' })
  const retry = vi.fn().mockRejectedValueOnce(new Error('导出库回执已变化')).mockResolvedValue(undefined)
  await open({ Settings: paths, EHHistory: history, RetryEHHistory: retry })
  await click('漫画来源')
  await click('编辑 EhViewer')
  expect(app.get('dialog').text()).toContain('重试清理旧导出库')
  await app.get('#export').setValue('/手改.db')
  await click('重试清理旧导出库')
  expect(retry.mock.calls).toEqual([['甲-第一次']])
  expect(app.get('dialog [role=alert]').text()).toContain('回执已变化')
  expect(history).toHaveBeenCalledTimes(2)
  await click('重试清理旧导出库')
  expect(retry.mock.calls).toEqual([['甲-第一次'], ['甲-第二次']])
  expect(history).toHaveBeenCalledTimes(3)
  expect(app.get('dialog').text()).not.toContain('重试清理旧导出库')
  expect(app.get('dialog').text()).toContain('上一份导出库 · /上次.db')
  expect(app.get<HTMLInputElement>('#export').element.value).toBe('/手改.db')
  expect(invoke.mock.calls.some(([name]) => /\.(EHSync|Configure|StartScan)$/.test(name))).toBe(false)
})

it.each(['', '/外部.db'])('手动保存导出库为“%s”后重开来源，用新回执重试并核实回退版本', async path => {
  const paths = { database: '/工作库.db', ehviewer_download: '/下载', ehviewer_database: '/C.db' }
  const history = vi.fn()
    .mockResolvedValueOnce({ pending: true, key: '保存前', previous: '/B.db' })
    .mockResolvedValueOnce({ pending: true, key: '保存后', previous: '' })
    .mockResolvedValue({ pending: false, key: '保存后', previous: '/C.db' })
  const retry = vi.fn()
  await open({ Settings: paths, EHHistory: history, RetryEHHistory: retry, Configure: page, Select: path })
  await click('漫画来源')
  await click('编辑 EhViewer')
  await click('改用上一份')
  if (path) await click('选择文件')
  else await app.get('#export').setValue('')
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.Configure', expect.objectContaining({
    expected_ehviewer_database: '/C.db', paths: { ...paths, ehviewer_database: path },
  }))
  await click('编辑 EhViewer')
  expect(app.get('dialog').text()).toContain('无法核实旧导出库')
  expect(app.get('dialog').text()).not.toContain('改用上一份')
  await click('重试清理旧导出库')
  expect(retry.mock.calls).toEqual([['保存后']])
  expect(app.get('dialog').text()).not.toContain('重试清理旧导出库')
  expect(app.get<HTMLInputElement>('#export').element.value).toBe(path)
  await click('改用上一份')
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.Configure', expect.objectContaining({
    expected_ehviewer_database: path, ehviewer_rollback_key: '保存后', paths,
  }))
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartScan')
})

it('导出库历史暂时无法读取时可单独重查，不能用空回执清理', async () => {
  const history = vi.fn().mockRejectedValueOnce(new Error('磁盘离线'))
    .mockResolvedValue({ pending: true, key: '本库' })
  await open({ EHHistory: history })
  await click('漫画来源')
  await click('设置 EhViewer')
  expect(app.get('dialog').text()).not.toContain('重试清理旧导出库')
  await click('重新检查旧导出库')
  expect(button('重试清理旧导出库')).toBeDefined()
  expect(invoke.mock.calls.some(([name]) => name.endsWith('.RetryEHHistory'))).toBe(false)
})

it('新批复用同一路径时忽略迟到的历史查询结果', async () => {
  let finish!: (state: { key: string; pending: boolean }) => void
  const delayed = new Promise(resolve => { finish = resolve })
  const history = vi.fn().mockReturnValueOnce(delayed)
    .mockResolvedValueOnce({ pending: true, key: '新批次' })
    .mockResolvedValue({ pending: false, key: '' })
  const paths = { database: '/工作库.db', ehviewer_download: '/下载', ehviewer_database: '/相同.db' }
  await open({ Settings: paths, EHHistory: history, RetryEHHistory: undefined })
  await click('漫画来源')
  await click('编辑 EhViewer')
  invoke.mockResolvedValueOnce({ ...paths })
  await (app.vm as unknown as { refreshExport(): Promise<void> }).refreshExport()
  await flushPromises()
  finish({ pending: true, key: '旧批次' })
  await flushPromises()
  await click('重试清理旧导出库')
  expect(invoke).toHaveBeenCalledWith(service + '.RetryEHHistory', '新批次')
  expect(invoke).not.toHaveBeenCalledWith(service + '.RetryEHHistory', '旧批次')
})

it.each([true, false])('手机切换导出库后保留打开的来源编辑，旧设置不能意外回写，手改路径 %s', async edited => {
  const paths = { database: '/work.db', ehviewer_download: '/downloads', ehviewer_database: '/old.db' }
  await open({ Settings: paths, EHHistory: { previous: '/old.db', key: '回执', pending: false }, Configure: page })
  await click('漫画来源')
  await click('编辑 EhViewer')
  await app.get('#downloads').setValue('/draft-download')
  if (edited) await app.get('#export').setValue('/draft.db')
  invoke.mockResolvedValueOnce({ ...paths, ehviewer_database: '/new.db' })
  await (app.vm as unknown as { refreshExport(): Promise<void> }).refreshExport()
  await flushPromises()
  expect(app.get<HTMLInputElement>('#downloads').element.value).toBe('/draft-download')
  expect(app.get<HTMLInputElement>('#export').element.value).toBe(edited ? '/draft.db' : '/new.db')
  if (edited) {
    expect(button('保存来源').attributes('disabled')).toBeDefined()
    await app.get('#eh-form').trigger('submit')
    expect(invoke.mock.calls.some(([name]) => name.endsWith('.Configure'))).toBe(false)
    await click('使用当前路径')
  }
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.Configure', expect.objectContaining({
    expected_ehviewer_database: '/new.db',
    paths: { ...paths, ehviewer_download: '/draft-download', ehviewer_database: '/new.db' },
  }))
})

it('编辑 EhViewer 保存失败保留输入，既有目录和本地来源不受影响', async () => {
  await open({ Settings: { database: '/work.db', ehviewer_download: '/下载', ehviewer_database: '' },
    Configure: new Error('路径冲突') })
  await click('漫画来源')
  await click('编辑 EhViewer')
  await app.get('#downloads').setValue('/新下载')
  await click('保存来源')
  expect(app.get('dialog [role=alert]').text()).toBe('路径冲突')
  expect(app.get<HTMLInputElement>('#downloads').element.value).toBe('/新下载')
  await click('取消')
  expect(app.get('dialog').text()).toContain('下载目录 · /下载')
  expect(app.get('dialog').text()).toContain(source.name)
})

it('无目标目录可继续整理和扫描本地漫画，禁用单本和目录打包。两种路径均未设置时禁用深度扫描', async () => {
  await open({ Resume: result, Tree: [folder], Detail: { ...zip, target_folder: '温室', is_special: false },
    Settings: { database: '/work.db', kavita_library: '', ehviewer_download: '' } })
  await click(zip.title)
  expect(button('打包入库').attributes('disabled')).toBeDefined()
  expect(button('自动整理').element.matches(':disabled')).toBe(false)
  await click('目录树')
  await app.get('[data-folder="温室"]').trigger('click')
  expect(button('打包整个目录').attributes('disabled')).toBeDefined()
  await click('更多工具')
  const verify = app.findAll('#library-tools button').find(b => b.text().startsWith('深度扫描'))!
  expect(verify.attributes('disabled')).toBeDefined()
  expect(verify.text()).toContain('设置目标目录或 EhViewer 下载目录')
  await click('漫画来源')
  expect(button('快速扫描并预览').element.matches(':disabled')).toBe(false)
})

it('左侧来源与窄窗口下拉框共用筛选条件，切换失败保留先前选择', async () => {
  await open({ Resume: result, SearchSource: result })
  const filter = app.get<HTMLSelectElement>('select[aria-label="漫画来源"]')
  const active = () => app.get('[aria-label="按来源筛选"] button[aria-pressed="true"]').text()
  await filter.setValue('ehv')
  await flushPromises()
  expect(active()).toBe('EhViewer')
  await click('本地 · ' + source.name)
  expect(filter.element.value).toBe('disk')
  expect(invoke).toHaveBeenCalledWith(service + '.SearchSource', 1, '', '', 'disk', null)
  invoke.mockRejectedValueOnce(new Error('暂时无法读取'))
  await click('全部本地')
  expect(active()).toBe('本地 · ' + source.name)
  expect(filter.element.value).toBe('disk')
  await click('清除筛选')
  expect(active()).toBe('全部来源')
})

it('本地目录名和内置筛选同名时仍能分清两种来源', async () => {
  const names = ['全部来源', 'EhViewer', '全部本地']
  const local = names.map((name, i) => ({ ...source, name, id: 'disk' + i, root: '/' + name }))
  await open({ LocalSources: local, SearchSource: page })
  const filter = app.get('select[aria-label="漫画来源"]')
  expect(filter.findAll('option').map(option => option.text())).toEqual([...names, ...names.map(name => '本地 · ' + name)])
  for (const value of ['ehv', 'disk1']) {
    await filter.setValue(value)
    await flushPromises()
    expect(invoke).toHaveBeenCalledWith(service + '.SearchSource', 1, '', '', value, null)
  }
})

it('两个磁盘的同名来源可以按目录区分，筛选仍提交来源 ID', async () => {
  await open({ LocalSources: [{ ...source, root: '/A/漫画' }, { ...source, root: '/B/漫画', id: 'disk2' }], SearchSource: page })
  const filter = app.get('select[aria-label="漫画来源"]')
  expect(filter.text()).toContain('移动硬盘 · /A/漫画')
  expect(filter.text()).toContain('移动硬盘 · /B/漫画')
  await filter.setValue('disk2')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(service + '.SearchSource', 1, '', '', 'disk2', null)
})

async function pushTask(snapshot: object) {
  events.mock.calls[0][1]({ data: snapshot })
  await flushPromises()
}

it('本地复扫确认缺包后立即刷新当前来源的列表、统计和详情，无需确认导入', async () => {
  const packed = { ...zip, status: 'packed', packed_path: '温室/四季.cbz' }
  const stale = { ...packed, status: 'organized' }
  const before = { ...result, items: [packed], stats: { ...page.stats, total: 1, packed: 1 } }
  const after = { ...result, items: [stale], stats: { ...page.stats, total: 1, organized: 1 } }
  await open({ Resume: before, SearchSource: after, Detail: stale })
  invoke.mockResolvedValueOnce(before)
  await app.get('[aria-label="漫画来源"]').setValue(source.id)
  await flushPromises()
  invoke.mockResolvedValueOnce(packed)
  await click(zip.title)
  expect(app.get('[aria-label="漫画详情"]').text()).toContain('已入库')
  await click('漫画来源')
  invoke.mockResolvedValueOnce('scan').mockResolvedValueOnce({
    task_id: 'scan', phase: 'local_preview', status: 'completed',
    result: { source_id: source.id, source_name: source.name, total: 1, new: 0, stale_packed: 1, missing: 1 },
  })
  await click('快速扫描并预览')
  const bar = app.get('[aria-label="后台任务"]').text()
  expect(bar).toContain('缺包 1 本 · 退回「已整理」1 本')
  expect(bar).not.toContain('未核验')
  expect(app.get('[aria-label="漫画列表"]').text()).toContain('已整理')
  expect(app.get('[aria-label="仪表盘"]').text()).toMatch(/已整理\s*1/)
  expect(app.get('[aria-label="漫画详情"]').text()).toContain('待重打')
})

it('本地重新快速扫描可直接恢复入库状态，提示区分 CBZ 核验与尚未导入的预览', async () => {
  await open({ PendingLocalPreview: { task: 'old', source: source.id } })
  await click('漫画来源')
  expect(button('查看预览')).toBeDefined()
  invoke.mockResolvedValueOnce('scan').mockResolvedValueOnce({
    task_id: 'scan', phase: 'local_preview', status: 'completed',
    result: { source_id: source.id, source_name: source.name, total: 5, new: 2, preview_warnings: 3,
      verified: 1, stale_packed: 0, restored_packed: 1, warnings: ['登记包核验提示'] },
  })
  await click('重新快速扫描')
  const bar = app.get('[aria-label="后台任务"]')
  expect(bar.text()).toContain('快速扫描完成 · 候选 5 本 · 新书 2 本 · 尚未导入')
  expect(bar.text()).toContain('预览中有 3 条提示')
  expect(bar.text()).toContain('完整校验通过 1 本 · 恢复「已入库」1 本')
  expect(bar.text()).not.toContain('缺包')
  expect(bar.get('details summary').text()).toContain('查看 1 条核验提示')
  expect(bar.get('details li').text()).toBe('登记包核验提示')
  expect(invoke).toHaveBeenCalledWith(service + '.StartLocalPreview', source.id)
  expect(invoke).toHaveBeenCalledWith(service + '.Search', 1, '', '')
  expect(invoke.mock.calls.some(([name]) => name.endsWith('.StartLocalApply'))).toBe(false)
})

it('本地复扫只更新作品的错误记录时也刷新当前筛选', async () => {
  await open()
  await app.findAll('[aria-label="仪表盘"] button').find(b => b.text().includes('有错误'))!.trigger('click')
  await flushPromises()
  await click('漫画来源')
  invoke.mockClear()
  invoke.mockResolvedValueOnce('scan').mockResolvedValueOnce({
    task_id: 'scan', phase: 'local_preview', status: 'completed',
    result: { source_id: source.id, source_name: source.name, total: 1, library_changed: true },
  })
  await click('快速扫描并预览')
  expect(invoke).toHaveBeenCalledWith(service + '.Search', 1, '', 'error')
})

it('本地复扫仅有未核验的登记包时显示数量，不刷新列表', async () => {
  await open()
  await click('漫画来源')
  invoke.mockResolvedValueOnce('scan').mockResolvedValueOnce({
    task_id: 'scan', phase: 'local_preview', status: 'completed',
    result: { source_id: source.id, source_name: source.name, total: 3, new: 1, stale_packed: 0, unverified: 2 },
  })
  await click('快速扫描并预览')
  const bar = app.get('[aria-label="后台任务"]').text()
  expect(bar).toContain('新书 1 本')
  expect(bar).toContain('尚未导入')
  expect(bar).toContain('未核验 2 本')
  expect(bar).not.toContain('状态不变')
  expect(bar).not.toContain('缺包')
  expect(invoke).not.toHaveBeenCalledWith(service + '.Search', 1, '', '')
})

it('大目录扫描在后台更新实测进度，可搜索，关闭完成提示后仍能从对应来源取回预览', async () => {
  const ex = { ...source, name: 'EX' }
  const preview = { source: ex, token: 'ex', items: [candidate('新书')] }
  await open({ LocalSources: [ex], LocalPreviewResult: preview, TaskProgress: { task_id: '' } })
  const running = { task_id: 'scan', status: 'running', phase: 'local_preview', message: 'EX · 正在读取目录', current: 0, total: 0 }
  invoke.mockImplementationOnce(async () => [ex])
  await click('漫画来源')
  invoke.mockResolvedValueOnce('scan').mockResolvedValueOnce(running)
  await click('快速扫描并预览')
  expect(app.find('dialog[open]').exists()).toBe(false)
  const bar = app.get('[aria-label="后台任务"]')
  expect(bar.text()).toContain('EX')
  expect(bar.get('progress').attributes('value')).toBeUndefined()
  expect(button('设置').element.matches(':disabled')).toBe(false)
  expect(button('漫画来源').element.matches(':disabled')).toBe(true)
  expect(button('添加漫画来源').element.matches(':disabled')).toBe(true)
  await pushTask({ ...running, current: 4, total: 62, message: 'EX · 根目录项 · 已读 398 页' })
  expect(bar.get('progress').attributes('value')).toBe('4')
  expect(bar.get('progress').attributes('max')).toBe('62')
  expect(bar.text()).toContain('398 页')
  await app.get('[aria-label="搜索标题"]').setValue('山')
  await click('搜索')
  expect(invoke).toHaveBeenCalledWith(service + '.Search', 1, '山', '')
  await pushTask({ ...running, status: 'completed', result: { source_id: 'disk', source_name: 'EX', total: 1, new: 1, preview_warnings: 3 } })
  expect(bar.text()).not.toContain('EhViewer')
  expect(bar.text()).toContain('3 条提示')
  expect(bar.text()).toContain('尚未导入')
  expect(button('查看预览')).toBeDefined()
  expect(invoke).not.toHaveBeenCalledWith(service + '.LocalPreviewResult', 'scan')
  await click('关闭提示')
  await click('漫画来源')
  await click('查看预览')
  expect(invoke).toHaveBeenCalledWith(service + '.LocalPreviewResult', 'scan')
  expect(app.get('dialog[open]').text()).toContain('扫描预览 · EX')
  await click('取消')
  expect(invoke.mock.calls.some(([method]) => method === service + '.StartLocalApply')).toBe(false)
})

it('后台复核失败可返回原预览，保留勾选范围和手改资料', async () => {
  await scan(candidate('春'), candidate('夏'))
  await app.get('[aria-label="选择 夏"]').setValue(false)
  await click('修正资料')
  await app.get('[aria-label="原标题"]').setValue('春日')
  const applying = { task_id: 'apply', status: 'running', phase: 'local_apply', current: 0, total: 3, message: '复核原件' }
  invoke.mockResolvedValueOnce('apply').mockResolvedValueOnce(applying)
  await click('导入 1 本')
  expect(app.find('dialog[open]').exists()).toBe(false)
  expect(app.get('[aria-label="后台任务"]').text()).toContain('复核原件')
  await pushTask({ ...applying, status: 'failed', message: '预览已失效' })
  expect(app.get('[aria-label="后台任务"]').text()).toContain('预览已失效')
  await click('返回预览')
  expect(app.get('dialog[open] [role=alert]').text()).toContain('预览已失效')
  expect(app.get<HTMLInputElement>('[aria-label="选择 夏"]').element.checked).toBe(false)
  expect(app.get<HTMLInputElement>('[aria-label="原标题"]').element.value).toBe('春日')
  expect(invoke.mock.calls.filter(([name]) => name.endsWith('.LocalPreviewResult'))).toHaveLength(1)
})

it('任务启动返回前已收到完成事件，预览可重试读取，停用后不再显示旧预览', async () => {
  const preview = { source, token: 'fast', items: [candidate('春.zip')] }
  await open({ LocalPreviewResult: preview, SaveLocalSource: { ...source, disabled: true } })
  await click('漫画来源')
  invoke.mockImplementationOnce(async () => {
    await pushTask({ task_id: 'scan', phase: 'local_preview', seq: 2, status: 'completed',
      result: { source_id: 'disk', source_name: source.name, total: 1, new: 1 } })
    return 'scan'
  }).mockResolvedValueOnce({ task_id: 'scan', phase: 'local_preview', seq: 1, status: 'running' })
  await click('快速扫描并预览')
  expect(button('查看预览')).toBeDefined()
  invoke.mockRejectedValueOnce(new Error('暂时无法读取'))
  await click('查看预览')
  expect(app.get('dialog[open] [role=alert]').text()).toContain('暂时无法读取')
  await click('重新读取')
  expect(app.get('dialog[open]').text()).toContain('春.zip')
  await click('取消')
  await click('漫画来源')
  await click('停用')
  expect(app.findAll('button').some(b => b.text() === '查看预览')).toBe(false)
  expect(app.find('[aria-label="后台任务"]').exists()).toBe(false)
})

it('刷新窗口后定位到已读预览所在页，允许手动换页，不重复启动扫描', async () => {
  const others = Array.from({ length: 25 }, (_, i) => ({ ...source, id: 'other' + i, root: '/其他' + i }))
  await open({
    LocalSources: [...others, source],
    TaskProgress: { task_id: 'old', status: 'completed', phase: 'local_preview', seen: true },
    PendingLocalPreview: { task: 'old', source: source.id },
    LocalPreviewResult: { source, token: 'token', items: [candidate('春')] },
  })
  await click('漫画来源')
  expect(app.get('[aria-label="本地目录翻页"]').text()).toContain('2 / 2')
  await app.get('[aria-label="本地目录上一页"]').trigger('click')
  expect(app.get('[aria-label="本地目录翻页"]').text()).toContain('1 / 2')
  await app.get('[aria-label="本地目录下一页"]').trigger('click')
  expect(invoke).not.toHaveBeenCalledWith(service + '.LocalPreviewResult', 'old')
  await click('查看预览')
  expect(invoke).toHaveBeenCalledWith(service + '.LocalPreviewResult', 'old')
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartLocalPreview', source.id)
  expect(app.get('dialog[open]').text()).toContain('春')
})

it('打开工作库时接回运行中的本地扫描，失败不会显示导入结果或可用预览', async () => {
  const scan = { task_id: 'Ex', phase: 'local_preview', status: 'running', total: 55, current: 23, message: 'EX · 根目录项' }
  await open({ TaskProgress: scan })
  expect(app.get('[aria-label="后台任务"]').text()).toContain('23 / 55')
  await pushTask({ ...scan, status: 'failed', message: '来源已离线' })
  expect(app.get('[role=alert]').text()).toContain('本地目录快速扫描失败')
  expect(app.get('[role=alert]').text()).toContain('来源已离线')
  expect(app.text()).not.toContain('查看预览')
  expect(button('漫画来源').element.matches(':disabled')).toBe(false)
})

it('已忽略单本按路径排序和跳页后，只取消当前记录，保留其余记录顺序', async () => {
  const ignored = Array.from({ length: 51 }, (_, i) => ({ path: '书' + (51 - i), hash: 'h' + i }))
  await open({ LocalSources: [{ ...source, ignored }] })
  await click('漫画来源')
  await click('编辑')
  await app.get('[aria-label="已忽略单本排序字段"]').setValue('path')
  const input = app.get('[aria-label="已忽略单本页码"]')
  await input.setValue('3')
  await input.trigger('keydown.enter')
  expect(app.get('#source-form').text()).toContain('书51')
  await click('取消忽略')
  expect(app.get('[aria-label="已忽略单本翻页"]').text()).toContain('2 / 2')
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', { ...source, ignored: ignored.slice(1) })
})

it('按目录规则排序时编辑不跳行，跨页校验缺失路径，并按原顺序保存', async () => {
  const rules = Array.from({ length: 26 }, (_, i) => ({
    path: '目录' + (26 - i), mode: '', children: '', merge: false,
    artist: '', group: '', folder: '', language: '', series: '',
  }))
  await open({ LocalSources: [{ ...source, rules }] })
  await click('漫画来源')
  await click('编辑')
  await app.get('[aria-label="目录规则排序字段"]').setValue('path')
  const firstPath = () => app.get<HTMLInputElement>('[aria-label="相对目录"]')
  expect(firstPath().element.value).toBe('目录1')
  await firstPath().setValue('目录27')
  expect(firstPath().element.value).toBe('目录27')
  await click('添加规则')
  expect(app.get('[aria-label="目录规则翻页"]').text()).toContain('2 / 2')
  await app.get('[aria-label="目录规则上一页"]').trigger('click')
  await click('保存来源')
  expect(invoke).not.toHaveBeenCalledWith(service + '.SaveLocalSource', expect.anything())
  expect(app.get('[aria-label="目录规则翻页"]').text()).toContain('2 / 2')
  expect(document.activeElement).toBe(app.findAll('[aria-label="相对目录"]').at(-1)?.element)
  // A non-empty path consisting of a full-width space is a valid directory name.
  const path = '\u3000'
  await app.findAll('[aria-label="相对目录"]').at(-1)!.setValue(path)
  await click('删除规则')
  await app.get('[aria-label="目录规则上一页"]').trigger('click')
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.SaveLocalSource', { ...source, rules: [
    ...rules.slice(0, 25), { ...rules[25], path },
  ] })
})

it('扫描预览按识别时的章号和卷号名次独立排序，缺失值始终置后', async () => {
  const books = [
    ['A', '16', 3, 'EX-2', 3],
    ['B', '15.UH', 2, '', undefined],
    ['C', '15', 0, 'ex-10', 2],
    ['D', '15.HU', 1, '1.2', 1],
    ['E', '', undefined, '2-1.11', 0],
  ] as const
  await scan(...books.map(([path, number, number_rank, volume, volume_rank]) => {
    const book = candidate(path)
    book.item.metadata = { ...metadata, number, volume }
    return { ...book, number_rank, volume_rank }
  }))
  const sort = app.get('dialog[open] [aria-label="排序字段"]')
  const rows = () => app.findAll('article p.select-text').map(row => row.text())
  const reverse = () => app.get('dialog[open] [aria-label="切换排序方向"]').trigger('click')
  await click('修正资料')
  await app.get('[aria-label="章节号"]').setValue('1')
  await sort.setValue('number')
  expect(rows()).toEqual(['C', 'D', 'B', 'A', 'E'])
  await reverse()
  expect(rows()).toEqual(['A', 'B', 'D', 'C', 'E'])
  await sort.setValue('volume')
  expect(rows()).toEqual(['E', 'D', 'C', 'A', 'B'])
  await reverse()
  expect(rows()).toEqual(['A', 'C', 'D', 'E', 'B'])
})

it.each([true, false])('回退草稿遇到新回执后须重新选定，路径改变 %s', async changed => {
  const paths = { database: '/work.db', ehviewer_download: '/downloads', ehviewer_database: '/B.db' }
  const current = changed ? '/C.db' : '/B.db'
  const prior = changed ? '/B.db' : '/A.db'
  const history = vi.fn().mockResolvedValueOnce({ key: '旧', pending: false, previous: '/A.db' })
    .mockResolvedValue({ key: '新', pending: false, previous: prior })
  await open({ Settings: paths, EHHistory: history, Configure: page })
  await click('漫画来源')
  await click('编辑 EhViewer')
  await app.get('#downloads').setValue('/draft-download')
  await click('改用上一份')
  invoke.mockResolvedValueOnce({ ...paths, ehviewer_database: current })
  await (app.vm as unknown as { refreshExport(): Promise<void> }).refreshExport()
  await flushPromises()
  if (changed) await click('保留我的输入')
  expect(app.get<HTMLInputElement>('#export').element.value).toBe('/A.db')
  expect(button('保存来源').attributes('disabled')).toBeDefined()
  await app.get('#eh-form').trigger('submit')
  expect(invoke.mock.calls.some(([name]) => name.endsWith('.Configure'))).toBe(false)
  expect(app.get('dialog').text()).toContain('重新选择')
  await click('改用上一份')
  expect(app.get<HTMLInputElement>('#export').element.value).toBe(prior)
  await click('保存来源')
  expect(invoke).toHaveBeenCalledWith(service + '.Configure', expect.objectContaining({
    expected_ehviewer_database: current, ehviewer_rollback_key: '新',
    paths: { ...paths, ehviewer_download: '/draft-download', ehviewer_database: prior },
  }))
})

it.each(['输入', '选择文件'])('保存时文件失效后刷新回退状态，手动%s按普通路径保存', async action => {
  const paths = { database: '/work.db', ehviewer_download: '/downloads', ehviewer_database: '/B.db' }
  const history = vi.fn().mockResolvedValueOnce({ key: '回执', pending: false, previous: '/A.db' })
    .mockResolvedValue({ key: '回执', pending: false, previous: '' })
  const save = vi.fn().mockRejectedValueOnce(new Error('上一份导出库已变化或不可用，请重新选择。')).mockResolvedValue(page)
  await open({ Settings: paths, EHHistory: history, Configure: save, Select: '/A.db' })
  await click('漫画来源')
  await click('编辑 EhViewer')
  await click('改用上一份')
  await app.get('#downloads').setValue('/other')
  await click('保存来源')
  expect(save.mock.calls[0][0].ehviewer_rollback_key).toBe('回执')
  expect(history).toHaveBeenCalledTimes(2)
  expect(app.get('dialog').text()).not.toContain('改用上一份')
  expect(app.get('dialog').text()).toContain('重新选择')
  expect(button('保存来源').attributes('disabled')).toBeDefined()
  await app.get('#eh-form').trigger('submit')
  expect(save).toHaveBeenCalledTimes(1)
  expect(app.get<HTMLInputElement>('#downloads').element.value).toBe('/other')
  if (action === '输入') await app.get('#export').setValue('/manual.db')
  else await click('选择文件')
  expect(app.get('dialog').text()).not.toContain('请重新选择')
  await click('保存来源')
  expect(save).toHaveBeenCalledTimes(2)
  expect(save.mock.calls[1][0]).not.toHaveProperty('ehviewer_rollback_key')
  expect(save.mock.calls[1][0].paths.ehviewer_database).toBe(action === '输入' ? '/manual.db' : '/A.db')
})
