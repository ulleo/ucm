import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import Desktop from './Desktop.vue'
import { saveStartupMode } from './desktopMode'
import { shelfStorage } from './test/shelfStorage'
import { catalog } from './shelf/api'
import { recordPage } from './shelf/history'

const call = vi.hoisted(() => vi.fn())
const openURL = vi.hoisted(() => vi.fn())
const on = vi.hoisted(() => vi.fn((_name: string, _callback: (event: { data: string }) => void) => () => {}))
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: call }, Events: { On: on }, Browser: { OpenURL: openURL } }))
const host = { id: 'server', name: '模拟电脑', address: '192.0.2.2:7788', code: '校验码' }
let existing = false
let paired = false
let resumes = 0
const batch = { library: { workspaceId: 'w', targetId: 't', epoch: 'test' }, cards: [], groups: [], snapshotId: 's' }
const mountShell = () => mount(Desktop, { attachTo: document.body, global: { stubs: {
  App: defineComponent({
    setup() { return { draft: ref('') } },
    mounted() { resumes++; this.$emit('workspace'); this.$emit('restored', true) },
    template: '<div><slot name="navigation"/><input v-model="draft" aria-label="编辑草稿"><button>设置</button></div>',
  }),
} } })
let shell: ReturnType<typeof mountShell>
const calls = () => call.mock.calls
const button = (text: string) => shell.findAll('button').find(b => b.isVisible() && b.text().trim() === text)!
async function click(text: string) {
  await button(text).trigger('click')
  await flushPromises()
}
beforeEach(() => {
  shelfStorage()
  existing = paired = false
  resumes = 0
  openURL.mockReset()
  HTMLDialogElement.prototype.showModal = function() { this.open = true }
  HTMLDialogElement.prototype.close = function() { this.open = false }
  call.mockReset().mockImplementation(async (name: string, ...args: unknown[]) => {
    switch (name) {
      case 'github.com/ulleo/ucm/internal/library.Dialogs.AppVersion': return 'dev-abcdef1-dirty'
      case 'main.DesktopShelf.Startup': return { existing, host: paired ? host : {} }
      case 'main.DesktopShelf.Local': return 'local:session'
      case 'main.DesktopShelf.Discover': return [host.address]
      case 'main.DesktopShelf.Probe': return host
      case 'main.DesktopShelf.Pair':
      case 'main.DesktopShelf.Reconnect': return { key: 'remote:server:session', host }
      case 'main.DesktopShelf.Query': return args[1] === 'tags' ? { tags: [] } : batch
      default: throw new Error(name)
    }
  })
})
afterEach(() => { shell?.unmount(); vi.unstubAllGlobals() })

it('欢迎页可直接查看本机版本，只打开选中的项目链接，启动浏览器失败时显示网址', async () => {
  shell = mountShell()
  await flushPromises()
  await click('关于 UCM')
  const dialog = shell.get('dialog[open]')
  expect(dialog.text()).toContain('dev-abcdef1-dirty')
  expect(dialog.text()).toContain('GNU GPL v3')
  expect(openURL).not.toHaveBeenCalled()
  const project = 'https://github.com/ulleo/ucm'
  for (const [label, suffix] of [['项目主页', ''], ['操作手册', '/blob/main/docs/operations.md'],
    ['反馈问题', '/issues'], ['开源许可', '/blob/main/LICENSE']]) {
    openURL.mockRejectedValueOnce(new Error('没有浏览器'))
    await dialog.findAll('button').find(b => b.text().startsWith(label))!.trigger('click')
    await flushPromises()
    expect(openURL).toHaveBeenLastCalledWith(project + suffix)
    expect(dialog.get('[role=alert]').text()).toContain(project + suffix)
  }
  await dialog.trigger('cancel')
  expect(shell.find('dialog').exists()).toBe(false)
  expect(resumes).toBe(0)
})
it('关于页的方向键在关闭按钮和各条链接之间移动，不打开链接', async () => {
  shell = mountShell()
  await flushPromises()
  await click('关于 UCM')
  const dialog = shell.get('dialog[open]')
  const close = dialog.get<HTMLButtonElement>('[aria-label="关闭关于"]')
  const links = dialog.findAll('nav button')
  const press = (key: string) => document.activeElement!.dispatchEvent(
    new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }),
  )
  // jsdom's showModal stub does not move focus to the autofocus target.
  dialog.get<HTMLElement>('#about-title[autofocus]').element.focus()
  press('ArrowDown')
  expect(document.activeElement).toBe(links[0].element)
  press('ArrowDown')
  expect(document.activeElement).toBe(links[1].element)
  press('ArrowUp')
  expect(document.activeElement).toBe(links[0].element)
  press('ArrowUp')
  expect(document.activeElement).toBe(close.element)
  press('ArrowDown')
  expect(document.activeElement).toBe(links[0].element)
  expect(openURL).not.toHaveBeenCalled()
})
it('从夜间书架打开关于时暂停书架快捷键，退格只关闭关于', async () => {
  paired = true
  shell = mountShell()
  await flushPromises()
  await shell.get('button[title="切换夜间模式"]').trigger('click')
  await shell.get('.nav-main button:nth-child(2)').trigger('click')
  const opener = shell.get('.desktop-shelf [aria-label="关于 UCM"]')
  await opener.get('img').trigger('click')
  const dialog = shell.get('.night dialog[open]')
  dialog.get<HTMLButtonElement>('[aria-label="关闭关于"]').element.focus()
  await dialog.trigger('keydown', { key: 'h' })
  expect(shell.findAll('dialog')).toHaveLength(1)
  await dialog.trigger('keydown', { key: 'Backspace' })
  expect(shell.find('dialog').exists()).toBe(false)
  expect(document.activeElement).toBe(opener.element)
  expect(shell.get('.heading-row h1').text()).toBe('最近阅读')
  expect(resumes).toBe(0)
})
it('首次远程配对先核对身份，不初始化工作库，启动后自动重连', async () => {
  shell = mountShell()
  await flushPromises()
  expect(resumes).toBe(0)
  await click('连接远程书库浏览局域网内另一台 UCM 的书架')
  expect(shell.find('[type=password]').exists()).toBe(false)
  await click(host.address)
  await shell.get('[type=password]').setValue('合成密码')
  await click('校验码一致，连接')
  expect(calls()).toContainEqual(['main.DesktopShelf.Pair', host.address, host.code, '合成密码'])
  expect(shell.text()).toContain('最近更新')
  expect(JSON.stringify(localStorage)).not.toContain('合成密码')
  shell.unmount()
  paired = true
  shell = mountShell()
  await flushPromises()
  expect(calls()).toContainEqual(['main.DesktopShelf.Reconnect'])
  expect(resumes).toBe(0)
  await click('整理')
  expect(resumes).toBe(1)
  await click('书架')
  expect(button(host.name)).toBeDefined()
})
it('已有用户进入整理，切换保留工作库、草稿、书架分类和设置入口', async () => {
  existing = true
  shell = mountShell()
  await flushPromises()
  expect(button('设置')).toBeDefined()
  await shell.get('input[aria-label="编辑草稿"]').setValue('尚未保存')
  await click('书架')
  expect(button('本地书库')).toBeDefined()
  await shell.get('.nav-main button:nth-child(2)').trigger('click')
  await click('整理')
  expect(shell.get<HTMLInputElement>('input[aria-label="编辑草稿"]').element.value).toBe('尚未保存')
  await click('书架')
  expect(shell.get('.nav-main .selected').text()).toContain('最近阅读')
  expect(resumes).toBe(1)
  shell.unmount()
  shell = mountShell()
  await flushPromises()
  expect(button('本地书库')).toBeDefined()
  expect(resumes).toBe(2)
})
it('固定启动书架时记住上次来源，固定整理时不重连，恢复默认后跟随最后一次切换', async () => {
  existing = paired = true
  saveStartupMode('shelf')
  localStorage.setItem('ucm-desktop-mode', 'organize')
  localStorage.setItem('ucm-desktop-source', 'remote')
  shell = mountShell()
  await flushPromises()
  expect(button(host.name)).toBeDefined()
  expect(resumes).toBe(0)
  shell.unmount()

  saveStartupMode('organize')
  call.mockClear()
  shell = mountShell()
  await flushPromises()
  expect(button('设置')).toBeDefined()
  expect(calls()).not.toContainEqual(['main.DesktopShelf.Reconnect'])
  await click('书架')
  expect(button(host.name)).toBeDefined()
  await click(host.name)
  await click('本地书库')
  await click('整理')
  shell.unmount()

  saveStartupMode('shelf')
  shell = mountShell()
  await flushPromises()
  expect(button('本地书库')).toBeDefined()
  await click('整理')
  shell.unmount()
  saveStartupMode('last')
  shell = mountShell()
  await flushPromises()
  expect(button('设置')).toBeDefined()
})
it('没有本地工作库和配对记录时保留首次引导', async () => {
  saveStartupMode('shelf')
  shell = mountShell()
  await flushPromises()
  expect(shell.text()).toContain('欢迎使用 UCM')
  expect(resumes).toBe(0)
})
it('书架直接切配色，从来源管理连接，夜间配色不影响整理', async () => {
  paired = true
  shell = mountShell()
  await flushPromises()
  expect(shell.get('header').text()).not.toContain('设置')
  expect(shell.find('button[title="书架设置"]').exists()).toBe(false)
  await shell.get('button[title="切换夜间模式"]').trigger('click')
  await click(host.name)
  await click('管理远程连接')
  expect(shell.get('.night dialog').text()).toContain('管理远程连接')
  await shell.get('button[aria-label="关闭"]').trigger('click')
  await click('整理')
  expect(button('设置').element.closest('.night')).toBeNull()
  await click('书架')
  expect(shell.get('button[title="切换日间模式"]').isVisible()).toBe(true)
})
it('书架问号和 H 都能查看操作说明，退格先关说明，搜索和整理不抢键', async () => {
  existing = true
  shell = mountShell()
  await flushPromises()
  await click('书架')
  await shell.get('.nav-main button:nth-child(2)').trigger('click')
  await shell.get('[aria-label="书架操作说明"]').trigger('click')
  const dialog = shell.get('dialog[open]')
  for (const label of ['浏览书架', '作品详情', '从头阅读', '退格', '鼠标侧键']) expect(dialog.text()).toContain(label)
  await dialog.trigger('keydown', { key: 'Backspace' })
  expect(shell.find('dialog').exists()).toBe(false)
  expect(shell.get('.heading-row h1').text()).toBe('最近阅读')
  await shell.get('.searchbox input').trigger('keydown', { key: 'h' })
  expect(shell.find('dialog').exists()).toBe(false)
  await shell.get('.desktop-shelf').trigger('keydown', { key: 'h' })
  await shell.get('dialog').trigger('keydown', { key: 'h' })
  expect(shell.find('dialog').exists()).toBe(false)
  await click('整理')
  await shell.trigger('keydown', { key: 'h' })
  expect(shell.find('dialog').exists()).toBe(false)
})
it('按 Esc 先关闭书架来源菜单，再返回上层分类', async () => {
  existing = true
  shell = mountShell()
  await flushPromises()
  await click('书架')
  await shell.get('.nav-main button:nth-child(2)').trigger('click')
  for (const target of [shell.get('.host-button').element, document.body]) {
    await click('本地书库')
    target.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await flushPromises()
    expect(shell.find('.source-menu').exists()).toBe(false)
    expect(shell.get('.nav-main .selected').text()).toContain('最近阅读')
  }
  await shell.get('.host-button').trigger('keydown', { key: 'Escape' })
  expect(shell.get('.nav-main .selected').text()).toContain('最近更新')
})
it('鼠标侧键先收起来源菜单，下一次才返回上个分类', async () => {
  existing = true
  shell = mountShell()
  await flushPromises()
  await click('书架')
  await shell.get('.nav-main button:nth-child(2)').trigger('click')
  await click('本地书库')
  async function sideButton() {
    for (const type of ['pointerdown', 'mousedown', 'mouseup', 'auxclick']) {
      document.body.dispatchEvent(new MouseEvent(type, { button: 3, bubbles: true, cancelable: true }))
      await flushPromises()
    }
  }
  await sideButton()
  expect(shell.find('.source-menu').exists()).toBe(false)
  expect(shell.get('.nav-main .selected').text()).toContain('最近阅读')
  await sideButton()
  expect(shell.get('.nav-main .selected').text()).toContain('最近更新')
})
it('阅读窗口确认撤权后移除对应书架内容，保留重新配对入口和本机记录', async () => {
  paired = true
  const scope = JSON.stringify(['remote:server', 'w', 't'])
  recordPage({ scope, bookId: 'one', pathId: 'p1', scan: 1 }, 3, 20)
  const saved = JSON.stringify([{ tag: { namespace: 'artist', name: 'moon', displayName: '月' }, pinned: true }])
  localStorage.setItem('ucm-shelf-favorites-' + scope, saved)
  shell = mountShell()
  await flushPromises()
  expect(shell.get('.pins button').text()).toBe('月')
  expect(on).toHaveBeenLastCalledWith('ucm:shelf-revoked', expect.any(Function))
  const [, revoke] = on.mock.lastCall!
  revoke({ data: 'remote:server:previous' })
  await flushPromises()
  expect(shell.find('.desktop-shelf').exists()).toBe(true)
  revoke({ data: 'remote:server:session' })
  await flushPromises()
  expect(shell.find('.desktop-shelf').exists()).toBe(false)
  expect(shell.text()).toContain('请重新配对')
  expect(button('管理远程连接')).toBeDefined()
  expect(localStorage.getItem('ucm-shelf-favorites-' + scope)).toBe(saved)
  expect(JSON.parse(localStorage.getItem('ucm-shelf:page:' + scope + ':p1/one')!).page).toBe(3)
  expect(resumes).toBe(0)
})
it.each(['last', 'shelf'] as const)('远程重连失败时保留恢复操作，不请求本地书库（%s）', async preference => {
  paired = true
  call.mockResolvedValueOnce({ existing: true, host }).mockRejectedValueOnce(new Error('电脑离线'))
  saveStartupMode(preference)
  localStorage.setItem('ucm-desktop-mode', preference === 'last' ? 'remote' : 'organize')
  localStorage.setItem('ucm-desktop-source', 'remote')
  localStorage.setItem('ucm-shelf-display', JSON.stringify({ dark: true }))
  shell = mountShell()
  await flushPromises()
  expect(shell.text()).toContain('电脑离线')
  expect(shell.get('.night .desktop-toolbar').text()).toContain(host.name)
  expect(resumes).toBe(0)
  await click('重试')
  expect(button(host.name)).toBeDefined()
  expect(resumes).toBe(0)
})
it('复用同一快照分页，按真实标签标识查询并拒绝混入旧页', async () => {
  const invoke = call
  invoke.mockResolvedValueOnce({ ...batch, cursor: 's.256', cards: [{ cardId: '1' }] })
    .mockResolvedValueOnce({ ...batch, cards: [{ cardId: '2' }] })
  const result = await catalog('remote:A:1', 'test', '山', [{ namespace: 'tag', name: 'foo', displayName: '译名', nameHash: 'hash' }])
  expect(result.cards.map(c => c.cardId)).toEqual(['1', '2'])
  expect(calls()[0].at(-1)).toEqual({ epoch: 'test', query: '山', tags: [{ namespace: 'tag', name: 'foo', nameHash: 'hash' }] })
  expect(calls()[1].at(-1)).toEqual({ epoch: 'test', cursor: 's.256' })
  expect((await catalog('remote:A:2')).scope).toBe(result.scope)
  expect((await catalog('remote:B:1')).scope).not.toBe(result.scope)
  invoke.mockResolvedValueOnce({ ...batch, cursor: 's.256' }).mockResolvedValueOnce({ ...batch, snapshotId: 'other' })
  await expect(catalog('local:new')).rejects.toThrow('书库已切换')
})
