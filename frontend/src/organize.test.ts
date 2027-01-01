import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import type { Detail } from './library'
import App from './App.vue'

const api = vi.hoisted(() => ({
  resume: vi.fn(), getDetail: vi.fn(), getCover: vi.fn(async () => ''), searchManga: vi.fn(), loadTree: vi.fn(),
  organize: vi.fn(), moveToTag: vi.fn(), moveToFolder: vi.fn(), saveManga: vi.fn(),
  startOrganize: vi.fn(), startFetchTags: vi.fn(), startBatchPack: vi.fn(), taskProgress: vi.fn(), taskSeen: vi.fn(),
}))
vi.mock('./settings', () => ({ ...api, currentPaths: async () => ({ kavita_library: '/sample/library' }) }))
vi.mock('./library', () => api)
vi.mock('./taskApi', () => api)

const book: Detail = {
  gid: 'ehv:1', title: '[圈] 夏', final_title: '', status: 'pending', has_token: true,
  category: '', language: '', updated_at: '2026-01-01', title_japanese: '', sub_title: '',
  notes: '', is_special: false, target_folder: '', source_path: '源', source_exists: true,
  packed_path: '', tags: [], series: [],
}

async function click(view: VueWrapper, label: string) {
  const button = view.findAll('button').find(el => el.text().includes(label))
  expect(button, label).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}

async function open(getBook: () => Detail) {
  function page() {
    const item = { ...getBook() }
    return {
      name: '隔离.db', writable: true, total: 1, page: 1, page_size: 20, items: [item],
      stats: { total: 1, pending: 0, organized: 0, packed: 0, error: 0, [item.status]: 1 },
    }
  }
  api.resume.mockImplementation(page)
  api.searchManga.mockImplementation(page)
  api.getDetail.mockImplementation(getBook)
  api.taskProgress.mockResolvedValue({ task_id: '' })
  const view = mount(App, { attachTo: document.body })
  await flushPromises()
  return view
}

afterEach(() => vi.resetAllMocks())

test('已入库漫画自动改组后读取失败，不用旧详情判断能否免重打，重试后显示新分组', async () => {
  let item: Detail = {
    ...book, status: 'packed', target_folder: '旧分组', packed_path: '旧分组/夏.cbz',
    tags: [{ id: 1, namespace: 'artist', name: '夏日', display_name: '', origin: 'manual' }],
  }
  const view = await open(() => item)
  await click(view, '夏')
  api.organize.mockImplementation(async () => {
    item = { ...item, target_folder: '夏日', status: 'organized' }
  })
  api.getDetail.mockRejectedValueOnce(new Error('详情读取失败'))
  await click(view, '自动整理')
  expect(view.get('aside').text()).toContain('详情读取失败')
  expect(view.get('aside').text()).not.toContain('无需重打')
  await click(view, '重试')
  expect(view.get('aside fieldset').text()).toContain('目标分组 · 夏日')
  expect(view.get('aside').text()).toContain('待重打')
  expect(api.organize).toHaveBeenCalledTimes(1)
  view.unmount()
})

test.each([
  { tags: [{ id: 1, namespace: 'artist', name: '夏日', display_name: '', origin: 'manual' }] },
  { suggested_folder: '夏日' },
])('首本已有分组依据且没有其他分组，提示直接自动整理 %j', async fields => {
  const view = await open(() => ({ ...book, ...fields }))
  api.loadTree.mockResolvedValue([{ name: '待整理' }, { name: '_unknown' }])
  await click(view, '夏')
  await click(view, '选择已有分组')
  const group = view.get('aside fieldset').text()
  expect(group).toContain('暂无其他分组')
  expect(group).toContain('「自动整理」')
  expect(group).not.toContain('添加作者')
  view.unmount()
})

test('本地规则指定未分组时，即使已有作者也提示手动分组', async () => {
  const view = await open(() => ({
    ...book, gid: 'local:sample', suggested_folder: '_unknown',
    tags: [{ id: 1, namespace: 'artist', name: '夏日', display_name: '', origin: 'manual' }],
  }))
  await click(view, '夏')
  const group = view.get('aside fieldset')
  expect(group.text()).not.toContain('_unknown')
  expect(group.text()).not.toContain('可直接点「自动整理」')
  expect(group.text()).toContain('「按标签分组」')
  view.unmount()
})

test('没有其他分组，删除唯一作者并保存后不再提示可直接自动分组', async () => {
  let item: Detail = {
    ...book, tags: [{ id: 1, namespace: 'artist', name: '夏日', display_name: '', origin: 'manual' }],
  }
  const view = await open(() => item)
  api.loadTree.mockResolvedValue([{ name: '待整理' }])
  api.saveManga.mockImplementation(async () => (item = { ...item, tags: [] }))
  await click(view, '夏')
  await click(view, '选择已有分组')
  const group = view.get('aside fieldset')
  expect(group.text()).toContain('可直接点「自动整理」')
  await click(view, '编辑')
  await view.get('[aria-label="移除 artist:夏日"]').trigger('click')
  await click(view, '保存修改')
  expect(group.text()).toContain('添加作者或社团标签')
  expect(group.text()).not.toContain('可直接点「自动整理」')
  view.unmount()
})

test('自动整理同步标题、详情和统计，未分组仍不能入库，保留备注草稿', async () => {
  let item = book
  const view = await open(() => item)
  api.organize.mockImplementation(async (gid: string) => {
    if (gid === item.gid) item = { ...item, final_title: '夏', target_folder: '_unknown', status: 'organized' }
  })
  await click(view, '夏')
  await click(view, '编辑')
  await view.get('[aria-label="备注"]').setValue('编辑中')
  await click(view, '自动整理')
  expect(view.get('[aria-label="仪表盘"]').text()).toMatch(/已整理\s*1/)
  expect(view.get('aside h2').text()).toBe('夏')
  expect(view.get('aside').text()).toContain('未分组，无法入库')
  expect(view.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('编辑中')
  expect(view.get('[aria-label="漫画列表"]').text()).toContain('已整理')
  expect(view.findAll('button').find(b => b.text() === '打包入库')?.element.disabled).toBe(true)
  view.unmount()
})

test('多个候选可取消选择，标签失效后原分组不变，重试成功后显示新分组和待重打', async () => {
  let item: Detail = {
    ...book, target_folder: '旧目录', status: 'packed', packed_path: '旧目录/夏.cbz',
    tags: [
      { id: 1, namespace: 'artist', name: 'artist1', display_name: '作者', origin: 'manual' },
      { id: 2, namespace: 'group', name: 'circle', display_name: '圈', origin: 'manual' },
      { id: 3, namespace: 'character', name: 'other', display_name: '', origin: 'manual' },
    ],
  }
  const view = await open(() => item)
  api.moveToTag.mockRejectedValueOnce(new Error('标签失效')).mockImplementation(async (gid, key) => {
    if (gid === item.gid && key.namespace === 'group' && key.name === 'circle') {
      item = { ...item, status: 'organized', target_folder: '圈 (circle)' }
    }
  })
  await click(view, '夏')
  expect(view.get('aside fieldset').text()).toContain('多个候选分组')
  await click(view, '按标签分组')
  expect(view.get('aside fieldset').text()).not.toContain('other')
  await click(view, '取消')
  expect(view.get('aside fieldset').text()).toContain('旧目录')
  await click(view, '按标签分组')
  await click(view, '社团 · 圈 (circle)')
  expect(view.get('aside fieldset').text()).toContain('标签失效')
  expect(view.get('aside fieldset').text()).toContain('旧目录')
  await click(view, '社团 · 圈 (circle)')
  expect(view.get('aside fieldset').text()).toContain('目标分组 · 圈 (circle)')
  expect(view.get('aside').text()).toContain('待重打')
  expect(view.get('[aria-label="仪表盘"]').text()).toMatch(/已入库\s*0/)
  view.unmount()
})

test('选择已有分组后保留当前详情，目录树更新归属，待整理不作为目标', async () => {
  let item: Detail = { ...book, status: 'organized', target_folder: '原目录' }
  const view = await open(() => item)
  api.loadTree.mockImplementation(async () => [
    { name: '待整理', status: '' },
    ...['原目录', '新目录'].map(name => ({
      name, status: 'organized',
      children: item.target_folder === name ? [{ name: item.title, gid: item.gid, status: item.status }] : [],
    })),
  ])
  api.moveToFolder.mockImplementation(async (gid: string, name: string) => {
    if (gid === item.gid) item = { ...item, target_folder: name }
  })
  await click(view, '目录树')
  await click(view, '原目录')
  await click(view, '夏')
  await click(view, '选择已有分组')
  const select = view.get('select[aria-label="目标分组"]')
  expect(select.text()).not.toContain('待整理')
  await select.setValue('新目录')
  await click(view, '确认分组')
  expect(view.get('aside fieldset').text()).toContain('目标分组 · 新目录')
  expect(view.get('[aria-label="漫画目录树"]').text()).not.toContain('夏')
  await click(view, '新目录')
  expect(view.get('[aria-label="漫画目录树"]').text()).toContain('夏')
  view.unmount()
})

test('待整理作品按标签分组后提示全库打包范围，改为未分组时移除提示', async () => {
  let item: Detail = {
    ...book, tags: [{ id: 1, namespace: 'artist', name: 'summer', display_name: '夏日', origin: 'manual' }],
  }
  const view = await open(() => item)
  api.moveToTag.mockImplementation(async () => { item = { ...item, target_folder: '夏日 (summer)' } })
  api.loadTree.mockResolvedValue([{ name: '_unknown' }])
  api.moveToFolder.mockImplementation(async (_, folder) => { item = { ...item, target_folder: folder } })
  await click(view, '夏')
  await click(view, '按标签分组')
  await click(view, '作者 · 夏日')
  const group = view.get('[aria-label="目标分组"]')
  expect(group.text()).toContain('目标分组 · 夏日 (summer)')
  expect(group.text()).toContain('仍在「待整理」，会参与全库打包')
  await click(view, '选择已有分组')
  await view.get('select[aria-label="目标分组"]').setValue('_unknown')
  await click(view, '确认分组')
  expect(group.text()).toContain('未分组，无法入库')
  expect(group.text()).toContain('不参与全库打包')
  expect(group.text()).not.toContain('会参与全库打包')
  view.unmount()
})

test('未打开详情时拖动待整理作品，提示分组及打包范围，作品仍在待整理', async () => {
  const view = await open(() => book)
  api.loadTree.mockResolvedValue([
    { name: '待整理', children: [{ gid: book.gid, name: book.title, status: 'pending' }] },
    { name: '作者' }, { name: '_unknown' },
  ])
  await click(view, '目录树')
  const tree = view.get('[aria-label="漫画目录树"]')
  await tree.get('button[title="待整理"]').trigger('click')
  async function drop(folder: string) {
    await tree.get('button[data-gid]').trigger('dragstart')
    await tree.get('button[data-folder="' + folder + '"]').trigger('drop')
    await flushPromises()
    expect(api.moveToFolder).toHaveBeenLastCalledWith(book.gid, folder)
    return tree.get('[role="status"]').text()
  }
  expect(await drop('作者')).toContain('「作者」。作品仍在「待整理」，会参与全库打包')
  expect(await drop('_unknown')).toContain('未分组。作品仍在「待整理」，不参与全库打包')
  expect(tree.get('button[data-gid]').text()).toContain('待整理')
  expect(api.organize).not.toHaveBeenCalled()
  view.unmount()
})

test('目录勾选按显示名称区分同名作品，仅整理选定的编号', async () => {
  const view = await open(() => book)
  const local = 'local:ad52882f-0d23-4566-8bab-111111111111'
  api.loadTree.mockResolvedValue([{ name: '作者', children: [
    { gid: book.gid, name: '夏', status: 'organized' },
    { gid: local, name: '夏', status: 'organized' },
    { gid: 'ehv:2', name: '冬', status: 'organized' },
  ] }])
  await click(view, '目录树')
  await click(view, '作者')
  const labels = view.findAll('label').map(label => label.text())
  expect(labels).toEqual(['夏 · ehv:1', '夏 · ' + local, '冬'])
  await view.get('[aria-label="选择夏 · ' + local + '"]').setValue(true)
  api.startOrganize.mockResolvedValue('整理')
  api.taskProgress.mockResolvedValue({ task_id: '整理', status: 'running' })
  await click(view, '整理所选')
  expect(api.startOrganize).toHaveBeenCalledWith([local])
  view.unmount()
})

test('目录按全部漫画排序，跳页保留勾选，全选按目录原序提交所有页', async () => {
  const view = await open(() => book)
  const children = Array.from({ length: 51 }, (_, i) => ({
    gid: 'ehv:' + (i + 1), name: '作品' + (51 - i), status: 'organized',
  }))
  api.loadTree.mockResolvedValue([{ name: '作者', children }])
  await click(view, '目录树')
  await click(view, '作者')
  const rows = () => view.get('[aria-label="目录内漫画"]').findAll('label')
  expect(rows()).toHaveLength(25)
  expect(rows()[0].text()).toBe('作品51')
  await view.get('[aria-label="选择作品51"]').setValue(true)
  await view.get('[aria-label="目录内漫画排序字段"]').setValue('title')
  expect(rows()[0].text()).toBe('作品1')
  await view.get('[aria-label="选择作品1"]').setValue(true)
  const target = view.get('[aria-label="目录内漫画页码"]')
  await target.setValue('3')
  await target.trigger('keydown.enter')
  expect(rows().map(row => row.text())).toEqual(['作品51'])
  expect(view.get<HTMLInputElement>('[aria-label="选择作品51"]').element.checked).toBe(true)
  expect(view.text()).toContain('已选 2 本')
  expect(view.get('#directory-selection-scope').text()).toContain('全部 3 页')
  await click(view, '全选')
  expect(view.text()).toContain('已选 51 本')
  api.startOrganize.mockResolvedValue('整理')
  api.taskProgress.mockResolvedValue({ task_id: '整理', status: 'running' })
  await click(view, '整理所选')
  expect(api.startOrganize).toHaveBeenCalledWith(children.map(item => item.gid))
  view.unmount()
})

test('没有整目录任务时仍在全选按钮旁说明筛选范围，清单保留被树筛选隐藏的作品', async () => {
  const view = await open(() => book)
  api.loadTree.mockResolvedValue([{ name: '待整理', children: [
    { gid: 'local:1', name: '夏', status: 'pending' },
    { gid: 'local:2', name: '冬', status: 'pending' },
  ] }])
  await click(view, '目录树')
  await view.get('[aria-label="搜索目录树"]').setValue('夏')
  await view.get('button[title="待整理"]').trigger('click')
  expect(view.find('#directory-actions').exists()).toBe(false)
  expect(view.get('button[aria-describedby="directory-selection-scope"]').text()).toBe('全选')
  expect(view.get('#directory-selection-scope').text()).toContain('树中隐藏项')
  await click(view, '全选')
  expect(view.get<HTMLInputElement>('[aria-label="选择冬"]').element.checked).toBe(true)
  expect(view.text()).toContain('已选 2 本')
  view.unmount()
})

test.each([false, true])('筛选不缩小目录整理范围，完成后刷新目录、统计和失败明细，仅整理勾选项 %s', async selected => {
  const view = await open(() => book)
  const summer = { gid: 'ehv:1', status: 'pending', name: '夏' }
  const winter = { gid: 'ehv:2', status: 'pending', name: '冬' }
  let done = false
  api.loadTree.mockImplementation(() => [
    { name: '待整理', status: 'pending', children: done ? [winter] : [summer, winter] },
    ...(done ? [{ name: '作者', status: 'organized', children: [{ ...summer, status: 'organized' }] }] : []),
  ])
  await click(view, '目录树')
  await view.get('[aria-label="搜索目录树"]').setValue('夏')
  const tree = view.get('[aria-label="漫画目录树"]')
  await tree.get('button[title="待整理"]').trigger('click')
  expect(tree.text()).not.toContain('冬')
  if (selected) await view.get('[aria-label="选择夏"]').setValue(true)
  api.startOrganize.mockImplementation(async (gids: string[]) => {
    done = gids.includes(summer.gid)
    const failed = gids.includes(winter.gid)
    api.taskProgress.mockResolvedValue({
      task_id: '整理', phase: 'organizing', status: 'completed',
      result: { total: gids.length, success: Number(done), failed: Number(failed), warnings: failed ? ['ehv:2 整理失败'] : [] },
    })
    return '整理'
  })
  api.taskSeen.mockResolvedValue(true)
  api.searchManga.mockResolvedValue({
    name: '隔离.db', writable: true, total: 2, page: 1, page_size: 20, items: [book],
    stats: { total: 2, pending: 1, organized: 1, packed: 0, error: 0 },
  })
  await click(view, selected ? '整理所选' : '整理目录')
  expect(api.startOrganize).toHaveBeenCalledWith(selected ? [summer.gid] : [summer.gid, winter.gid])
  const result = view.get('[aria-label="后台任务"]').text()
  expect(result).toContain(selected ? '整理 1 本 · 成功 1 · 失败 0' : '整理 2 本 · 成功 1 · 失败 1')
  expect(result.includes('ehv:2 整理失败')).toBe(!selected)
  expect(tree.get('button[title="作者"]').isVisible()).toBe(true)
  await click(view, '漫画列表')
  expect(view.get('[aria-label="仪表盘"]').text()).toMatch(/已整理\s*1/)
  view.unmount()
})

test.each([
  ['刷新目录标签', api.startFetchTags],
  ['打包整个目录', api.startBatchPack],
] as const)('%s 提示并处理整个目录，不受筛选和勾选影响', async (label, start) => {
  const view = await open(() => book)
  api.loadTree.mockResolvedValue([{ name: '作者', children: [
    { gid: 'ehv:1', name: '夏', status: 'organized' },
    { gid: 'ehv:2', name: '冬', status: 'organized' },
  ] }])
  await click(view, '目录树')
  await view.get('[aria-label="搜索目录树"]').setValue('夏')
  await click(view, '作者')
  await view.get('[aria-label="选择夏"]').setValue(true)
  const footer = view.get('footer[aria-label="批量操作"]')
  const actions = footer.get('[aria-describedby="directory-scope"]')
  expect(actions.get('#directory-scope').text()).toContain('不受目录树筛选和勾选影响')
  expect(actions.text()).toContain(label)
  expect(actions.text()).not.toContain('整理所选')
  expect(footer.text()).toContain('整理所选')
  start.mockResolvedValue('任务')
  api.taskProgress.mockResolvedValue({ task_id: '任务', status: 'running' })
  await click(view, label)
  expect(start).toHaveBeenCalledWith(['ehv:1', 'ehv:2'])
  view.unmount()
})

test('筛选保留详情草稿，拖动临时显示目标目录，取消、外部拖放或写入失败保留原归属', async () => {
  let item: Detail = { ...book, status: 'organized', target_folder: '甲' }
  const view = await open(() => item)
  api.loadTree.mockImplementation(async () => ['甲', '乙'].map(name => ({
    name, status: 'organized',
    children: item.target_folder === name ? [{ name: item.title, gid: item.gid, status: item.status }] : [],
  })))
  api.moveToFolder.mockRejectedValueOnce(new Error('写入失败')).mockImplementation(async (gid: string, folder: string) => {
    if (gid === item.gid) item = { ...item, target_folder: folder }
  })
  await click(view, '目录树')
  await click(view, '甲')
  await click(view, '夏')
  await click(view, '编辑')
  await view.get('[aria-label="备注"]').setValue('编辑中')
  const search = view.get('[aria-label="搜索目录树"]')
  await search.setValue('乙')
  expect(view.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('编辑中')
  await search.setValue('夏')
  const tree = view.get('[aria-label="漫画目录树"]')
  const source = tree.get('button[title="[圈] 夏"]')
  const target = tree.get('button[title="乙"]')
  expect(source.attributes('draggable')).toBe('true')
  async function startDrag() {
    expect(target.isVisible()).toBe(false)
    await source.trigger('dragstart')
    await vi.waitFor(() => expect(target.isVisible()).toBe(true))
  }
  await startDrag()
  await source.trigger('dragend')
  expect(target.isVisible()).toBe(false)
  await target.trigger('drop')
  await flushPromises()
  expect(api.moveToFolder).not.toHaveBeenCalled()
  expect(tree.text()).not.toContain('写入失败')
  await startDrag()
  await target.trigger('drop')
  await flushPromises()
  expect(tree.text()).toContain('写入失败')
  expect(tree.find('[role="status"]').exists()).toBe(false)
  expect(view.get('aside fieldset').text()).toContain('目标分组 · 甲')
  await startDrag()
  await target.trigger('drop')
  await flushPromises()
  expect(view.get('aside fieldset').text()).toContain('目标分组 · 乙')
  expect(tree.get('[role="status"]').text()).toContain('「乙」')
  expect(tree.get('[role="status"]').text()).not.toContain('待整理')
  expect(view.get<HTMLTextAreaElement>('[aria-label="备注"]').element.value).toBe('编辑中')
  expect(tree.text()).not.toContain('写入失败')
  view.unmount()
})

test('树中选中已整理作品，自动整理后拖回未分组，详情清空旧打包提示', async () => {
  let item: Detail = { ...book, target_folder: '画室', status: 'organized' }
  const view = await open(() => item)
  api.loadTree.mockImplementation(async () => ['画室', '_unknown'].map(name => ({
    name, status: 'organized',
    children: item.target_folder === name ? [{ name: item.title, gid: item.gid, status: item.status }] : [],
  })))
  api.organize.mockResolvedValue(undefined)
  api.moveToFolder.mockImplementation(async (_, target_folder) => { item = { ...item, target_folder } })
  await click(view, '目录树')
  await click(view, '画室')
  await click(view, '夏')
  await click(view, '自动整理')
  expect(view.get('aside fieldset').text()).toContain('打包后写入目标目录')
  const tree = view.get('[aria-label="漫画目录树"]')
  await tree.get('button[data-gid]').trigger('dragstart')
  await tree.get('button[data-folder="_unknown"]').trigger('drop')
  await flushPromises()
  expect(view.get('aside fieldset').text()).toContain('未分组，无法入库')
  expect(view.get('aside fieldset').text()).not.toContain('打包后写入目标目录')
  view.unmount()
})
