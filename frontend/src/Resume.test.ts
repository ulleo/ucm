import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import App from './App.vue'
import { resume } from './settings'
import { openLibrary } from './library'

vi.mock('./settings', () => ({
  currentPaths: async () => ({ kavita_library: '/sample/library' }),
  resume: vi.fn(async () => ({ writable: true, name: '工作库.db', total: 0, page: 1, page_size: 20, items: [] })),
}))

vi.mock('./library', () => ({
  openLibrary: vi.fn(async () => ({ writable: false, name: '旧版.db', total: 0, page: 1, page_size: 20, items: [] })),
}))

it('初始化打开上次的工作库，仍可切换到只读浏览', async () => {
  const app = mount(App, { attachTo: document.body, global: { stubs: { LibraryBrowser: true, MangaList: true } } })
  await flushPromises()
  expect(app.get('header').text()).toContain('工作库.db')
  expect(app.get('header').text()).toContain('可写')
  const toolbar = app.get('header').findAll('button').filter(b => b.isVisible())
  expect(toolbar.map(b => b.text())).toEqual(['漫画来源', '批量打包', '更多工具', '设置'])
  const toggle = app.get('[aria-controls="library-tools"]')
  expect(toggle.attributes('aria-expanded')).toBe('false')
  await toggle.trigger('click')
  expect(app.get('#library-tools').isVisible()).toBe(true)
  await app.findAll('button').find(b => b.text().includes('只读打开'))!.trigger('click')
  await flushPromises()
  expect(app.get('header').text()).toContain('旧版.db')
  expect(app.get('header').text()).toContain('只读模式')
  expect(app.get('header').text()).not.toMatch(/漫画来源|快速扫描|深度扫描|从 CBZ 恢复|更多工具/)
  expect(app.find('#library-tools').exists()).toBe(false)
  app.unmount()
})

it('启动失败时可手动开库或重试，重试未找到配置时保留提示', async () => {
  vi.mocked(resume).mockClear().mockRejectedValueOnce(new Error('工作库暂时离线')).mockResolvedValueOnce(null)
  vi.mocked(openLibrary).mockClear()
  const app = mount(App, { global: { stubs: { LibraryBrowser: true } } })
  await flushPromises()
  expect(app.text()).toContain('打开、新建或导入工作库')
  expect(app.text()).toContain('只读打开…')
  for (let i = 0; i < 2; i++) {
    const alert = app.get('[role="alert"]')
    expect(alert.text()).toContain('工作库暂时离线')
    await alert.get('button').trigger('click')
    await flushPromises()
  }
  expect(resume).toHaveBeenCalledTimes(3)
  expect(openLibrary).not.toHaveBeenCalled()
  expect(app.get('header').text()).toContain('工作库.db')
  expect(app.text()).not.toContain('工作库暂时离线')
  app.unmount()
})

it('只读打开失败不显示上次工作库的重试操作', async () => {
  vi.mocked(resume).mockClear().mockResolvedValueOnce(null)
  vi.mocked(openLibrary).mockRejectedValueOnce(new Error('只读文件不可用'))
  const app = mount(App, { global: { stubs: { LibraryBrowser: true } } })
  await flushPromises()
  await app.findAll('button').find(b => b.text() === '只读打开…')!.trigger('click')
  await flushPromises()
  expect(app.get('[role="alert"]').text()).toBe('只读文件不可用')
  expect(app.find('[role="alert"] button').exists()).toBe(false)
  expect(resume).toHaveBeenCalledTimes(1)
  app.unmount()
})

it('更多工具可以按 Esc 关闭并归还焦点，点击外部或切换焦点也能收起', async () => {
  const app = mount(App, { attachTo: document.body, global: { stubs: { LibraryBrowser: true } } })
  await flushPromises()
  const toggle = app.get('[aria-controls="library-tools"]')
  const menu = app.get('#library-tools')
  await toggle.trigger('click')
  const item = menu.get('button')
  item.element.focus()
  expect(document.activeElement).toBe(item.element)
  await item.trigger('keydown', { key: 'Escape' })
  expect(menu.isVisible()).toBe(false)
  expect(document.activeElement).toBe(toggle.element)
  for (const event of ['pointerdown', 'focusin']) {
    await toggle.trigger('click')
    expect(menu.isVisible()).toBe(true)
    await app.get('main').trigger(event)
    expect(menu.isVisible()).toBe(false)
  }
  app.unmount()
})

it.each(['workspace.db', 'workspace-20261230-165800.db', 'workspace-20261230-165800-2.db'])('自动创建和恢复后用「我的漫画」代替文件名 %s', async name => {
  const page = await resume()
  vi.mocked(resume).mockResolvedValueOnce({ ...page!, name })
  const app = mount(App, { global: { stubs: { LibraryBrowser: true } } })
  await flushPromises()
  expect(app.get('header').text()).toContain('我的漫画')
  expect(app.get('header').html()).not.toContain(name)
  expect(app.find('dialog').exists()).toBe(false)
  app.unmount()
})
