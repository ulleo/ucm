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
