import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import App from './App.vue'
import { service } from './bridge'
import './test/dialog'

const invoke = vi.hoisted(() => vi.fn())
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: invoke }, Clipboard: {}, Events: { On: () => () => {} },
}))

const artist = { namespace: 'artist', name: '夏日' }
const batch = service + '.BatchSetTags'
const action = '批量设置标签'
let view: VueWrapper

afterEach(() => {
  view.unmount()
  invoke.mockReset()
})

function button(label: string) {
  const found = view.findAll('button').find(b => b.text() === label)
  expect(found, label).toBeDefined()
  return found!
}

async function click(label: string) {
  await button(label).trigger('click')
  await flushPromises()
}

async function open({ writable = true, running = false, extraUngrouped = false } = {}) {
  const page = {
    name: '工作库.db', writable, total: 4, page: 1, page_size: 20, items: [],
    stats: { total: 4, pending: 3, organized: 1, packed: 0, error: 0 },
  }
  const results: Record<string, unknown> = {
    Resume: page, Search: page, Settings: {}, LocalSources: [],
    TagNamespaces: ['artist', 'edition', '作者', '角色', '语言标签', '语言', '分类', '自定义…'],
    SearchTags: [{ ...artist, display_name: '夏日画师', usage: 2 }],
    TaskProgress: running ? { task_id: '扫描', status: 'running', phase: 'scanning' } : { task_id: '' },
    Tree: [
      { name: '待整理', children: [
        { gid: 'local:1', name: '春', status: 'pending' },
        { gid: 'local:2', name: '夏', status: 'pending' },
        { gid: 'ehv:3', name: '秋', status: 'pending' },
      ] },
      { name: '_unknown', children: [
        { gid: 'local:4', name: '冬', status: 'organized' },
        ...(extraUngrouped ? [{ gid: 'local:5', name: '别册', status: 'organized' }] : []),
      ] },
    ],
    BatchSetTags: 1,
  }
  invoke.mockImplementation(async (method: string) => results[method.split('.').pop()!])
  view = mount(App, { attachTo: document.body })
  await flushPromises()
  await click('目录树')
  return results
}

test('待整理目录只为勾选的作品追加作者，刷新目录和列表并保留勾选，提示实际变更数', async () => {
  await open()
  await view.get('button[title="待整理"]').trigger('click')
  expect(button(action).element.disabled).toBe(true)
  await view.get('[aria-label="选择春"]').setValue(true)
  await view.get('[aria-label="选择秋"]').setValue(true)
  await click(action)
  await view.get('dialog[open] [aria-label="标签名称"]').setValue(artist.name)
  invoke.mockClear()
  await click('应用到 2 本')
  expect(invoke).toHaveBeenCalledWith(batch, ['local:1', 'ehv:3'], {
    tags: [artist], replace: false, language: '', category: '',
  })
  expect(invoke).toHaveBeenCalledWith(service + '.Tree')
  expect(invoke).toHaveBeenCalledWith(service + '.Search', 1, '', '')
  expect(view.text()).toContain('已选 2 本')
  expect(view.text()).toContain('已更新 1 本漫画的资料')
  await click(action)
  expect(view.text()).not.toContain('已更新 1 本漫画的资料')
})

test('部分勾选时可直接全选或清除，全选按目录顺序提交且不受树筛选影响', async () => {
  await open()
  await view.get('[aria-label="搜索目录树"]').setValue('秋')
  await view.get('button[title="待整理"]').trigger('click')
  expect(button('清除选择').element.disabled).toBe(true)
  await view.get('[aria-label="选择秋"]').setValue(true)
  expect(button('清除选择').element.disabled).toBe(false)
  await click('全选')
  expect(button('全选').element.disabled).toBe(true)
  expect(view.text()).toContain('已选 3 本')
  await click('跳到批量操作')
  expect(document.activeElement).toBe(view.get('footer[aria-label="批量操作"]').element)
  await click(action)
  await view.get('dialog[open] [aria-label="语言"]').setValue('中文')
  await click('应用到 3 本')
  expect(invoke).toHaveBeenCalledWith(batch, ['local:1', 'local:2', 'ehv:3'], expect.anything())
})

test('待整理全选后取消再勾选按操作顺序提交，刷新后可清除选择', async () => {
  await open()
  await view.get('button[title="待整理"]').trigger('click')
  const summer = () => view.get<HTMLInputElement>('[aria-label="选择夏"]')
  await click('全选')
  expect(summer().element.checked).toBe(true)
  await summer().setValue(false)
  expect(view.text()).toContain('已选 2 本')
  await summer().setValue(true)
  await click(action)
  await view.get('dialog[open] [aria-label="语言"]').setValue('中文')
  await click('应用到 3 本')
  expect(invoke).toHaveBeenCalledWith(batch, ['local:1', 'ehv:3', 'local:2'], expect.anything())
  expect(summer().element.checked).toBe(true)
  await click('清除选择')
  expect(summer().element.checked).toBe(false)
  expect(button(action).element.disabled).toBe(true)
})

test('未分组目录按类型替换作者，失败后保留选择和标签以便重试', async () => {
  await open()
  await view.get('button[title="_unknown"]').trigger('click')
  await click('全选')
  await click(action)
  await view.get('dialog[open] [aria-label="标签名称"]').setValue(artist.name)
  await click('添加')
  await view.get('input[type="radio"][value="replace"]').setValue()
  invoke.mockRejectedValueOnce(new Error('工作库正忙'))
  await click('应用到 1 本')
  expect(view.get('dialog[open]').text()).toContain('工作库正忙')
  await click('应用到 1 本')
  const submission = [batch, ['local:4'], { tags: [artist], replace: true, language: '', category: '' }]
  expect(invoke.mock.calls.filter(([method]) => method === batch)).toEqual([submission, submission])
  expect(view.find('dialog[open]').exists()).toBe(false)
})

test.each([true, false])('标签改变推算目录后提示勾选范围变化，原目录保留 %s', async keepFolder => {
  const results = await open({ extraUngrouped: keepFolder })
  await view.get('button[title="_unknown"]').trigger('click')
  await view.get('[aria-label="选择冬"]').setValue(true)
  await click(action)
  await view.get('dialog[open] [aria-label="标签名称"]').setValue(artist.name)
  results.Tree = [
    { name: artist.name, children: [{ gid: 'local:4', name: '冬', status: 'organized' }] },
    ...(keepFolder ? [{ name: '_unknown', children: [{ gid: 'local:5', name: '别册', status: 'organized' }] }] : []),
  ]
  await click('应用到 1 本')
  expect(view.text()).toContain('已更新 1 本漫画的资料')
  expect(view.text()).toContain('1 本已显示在其他目录')
  if (keepFolder) {
    expect(view.text()).toContain('已选 0 本')
    expect(button(action).element.disabled).toBe(true)
  }
  expect(invoke).not.toHaveBeenCalledWith(service + '.StartOrganize', expect.anything())
})

test('只设置作品语言和分类时，标签列表保持为空', async () => {
  await open()
  await view.get('button[title="待整理"]').trigger('click')
  await click('全选')
  await click(action)
  await view.get('dialog[open] [aria-label="语言"]').setValue('中文')
  await view.get('dialog[open] [aria-label="分类"]').setValue('漫画')
  await click('应用到 3 本')
  expect(invoke).toHaveBeenCalledWith(batch, ['local:1', 'local:2', 'ehv:3'], {
    tags: [], replace: false, language: '中文', category: '漫画',
  })
})

test('批量标签联想使用原名，同类型去重，同名的其他类型独立保留', async ({ onTestFinished }) => {
  await open()
  await view.get('button[title="待整理"]').trigger('click')
  await view.get('[aria-label="选择夏"]').setValue(true)
  await click(action)
  const type = view.get('[aria-label="标签类型"]')
  const name = view.get('[aria-label="标签名称"]')
  expect(type.text()).toContain('edition')
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  onTestFinished(() => { vi.useRealTimers() })
  await type.setValue('')
  invoke.mockResolvedValueOnce([artist, { namespace: '作者', name: artist.name }])
  await name.setValue(artist.name)
  await vi.advanceTimersByTimeAsync(250)
  expect(view.findAll('[role="option"]').map(item => item.text())).toEqual(['作者 · 夏日', '自定义「作者」 · 夏日'])
  await type.setValue('artist')
  await name.setValue('夏日画师')
  await vi.advanceTimersByTimeAsync(250)
  expect(invoke).toHaveBeenCalledWith(service + '.SearchTags', '夏日画师', 'artist', 20)
  await name.trigger('keydown', { key: 'Enter' })
  await name.setValue(artist.name)
  await click('添加')
  expect(view.findAll('[aria-label="移除 artist:夏日"]')).toHaveLength(1)
  await type.setValue('character')
  await name.setValue('角色名')
  await click('添加')
  await view.get('[aria-label="移除 character:角色名"]').trigger('click')
  await type.setValue('edition')
  await name.setValue(artist.name)
  await click('应用到 1 本')
  expect(invoke).toHaveBeenCalledWith(batch, ['local:2'], {
    tags: [artist, { namespace: 'edition', name: artist.name }], replace: false, language: '', category: '',
  })
})

test('替换时区分同名内置类型、自定义类型和单值字段，提交原始命名空间', async () => {
  await open()
  await view.get('button[title="待整理"]').trigger('click')
  await view.get('[aria-label="选择夏"]').setValue(true)
  await click(action)
  await view.get('input[value="replace"]').setValue()
  const type = view.get('[aria-label="标签类型"]')
  const labels = type.findAll('option').map(option => option.text())
  expect(new Set(labels).size).toBe(labels.length)
  expect(labels).toContain('自定义…')
  const types = {
    artist: '作者', character: '角色', language: '语言标签',
    作者: '自定义「作者」', 角色: '自定义「角色」', 语言标签: '自定义「语言标签」',
    语言: '自定义「语言」', 分类: '自定义「分类」', '自定义…': '自定义「自定义…」',
  }
  for (const [namespace, heading] of Object.entries(types)) {
    expect(type.get(`option[value="${namespace}"]`).text()).toBe(heading)
    await type.setValue(namespace)
    await view.get('[aria-label="标签名称"]').setValue('夏日')
    await click('添加')
    expect(view.get(`[aria-label="移除 ${namespace}:夏日"]`).text()).toContain(heading + ' · 夏日')
  }
  await click('应用到 1 本')
  expect(invoke).toHaveBeenCalledWith(batch, ['local:2'], {
    tags: Object.keys(types).map(namespace => ({ namespace, name: '夏日' })),
    replace: true, language: '', category: '',
  })
})

test('任务运行中禁用所选漫画的批量标签操作', async () => {
  await open({ running: true })
  await view.get('button[title="待整理"]').trigger('click')
  await click('全选')
  expect(button(action).element.disabled).toBe(true)
})

test('只读工作库隐藏目录批量标签操作', async () => {
  await open({ writable: false })
  await view.get('button[title="待整理"]').trigger('click')
  expect(view.text()).not.toContain(action)
})
