import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import App from './App.vue'
import { resume } from './settings'

vi.mock('./settings', () => ({
  currentPaths: async () => ({ kavita_library: '/sample/library' }),
  resume: vi.fn(async () => ({ writable: true, name: '工作库.db', total: 0, page: 1, page_size: 20, items: [] })),
}))

vi.mock('./library', () => ({
  openLibrary: async () => ({ writable: false, name: '旧版.db', total: 0, page: 1, page_size: 20, items: [] }),
}))

it('登录后台启动的隐藏窗口不恢复工作库', async () => {
  const url = location.href
  const root = document.createElement('div')
  root.id = 'app'
  document.body.append(root)
  try {
    vi.mocked(resume).mockClear()
    history.replaceState(null, '', '/?background')
    await import('./main')
    await flushPromises()
    expect(resume).not.toHaveBeenCalled()
    expect(root.childElementCount).toBe(0)
  } finally {
    history.replaceState(null, '', url)
    root.remove()
  }
})

it('初始化打开上次的工作库，仍可切换到只读浏览', async () => {
  const app = mount(App, { attachTo: document.body, global: { stubs: { LibraryBrowser: true, MangaList: true } } })
  await flushPromises()
  expect(app.get('header').text()).toContain('工作库.db')
  expect(app.get('header').text()).toContain('可写')
  const toolbar = app.get('header').findAll('button').filter(b => b.isVisible())
  expect(toolbar.map(b => b.text())).toEqual(['漫画来源', '更多工具', '全库打包', '设置'])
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
