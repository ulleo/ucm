import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import Settings from './Settings.vue'
import App from './App.vue'
import './test/dialog'

const invoke = vi.hoisted(() => vi.fn())
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: invoke }, Events: { On: () => () => {} } }))

const remote = 'github.com/ulleo/ucm/internal/remote.Service.'
const off = {
  background: false, loginStart: false, colorTrayIcon: false,
  enabled: false, fixedPort: 0, hasPassword: false, running: false, status: '已关闭', computerName: '书房电脑',
  code: '', networks: [], devices: [], apk: null, bindings: [],
  canCheckUpdate: false, checkingUpdate: false, updateStatus: '', useViewerProxy: false,
  viewerTrials: false, trialStatus: '',
}
let panel: VueWrapper

function button(label: string) {
  const found = panel.findAll('button').find(b => b.text() === label)
  expect(found, label).toBeDefined()
  return found!
}

function toggle(label: string) {
  const found = panel.findAll('label').find(item => item.text() === label)
  expect(found, label).toBeDefined()
  return found!.get<HTMLInputElement>('input[role=switch]')
}

async function click(label: string) {
  await button(label).trigger('click')
  await flushPromises()
}

const viewer = 'Viewer 安装与更新'

async function open(state: object, writable = false, tab = '远程阅读') {
  invoke.mockImplementation(async (method: string) => {
    if (method === remote + 'State') return state
    if (method.endsWith('.AppVersion')) return 'dev'
    if (method.endsWith('.Settings')) return { database: '/work.db', kavita_library: '/books' }
    throw new Error(method)
  })
  panel = mount(Settings, { props: { writable } })
  await flushPromises()
  await click(tab)
}

async function openViewer(state: object) {
  await open(state, false, viewer)
}

afterEach(() => {
  panel.unmount()
  invoke.mockReset()
  vi.useRealTimers()
})

it('未选工作库也能先设置固定密码、开启服务并核对电脑身份，返回后保留工作库草稿', async () => {
  await open(off)
  expect(panel.text()).toContain('书房电脑')
  expect(panel.text()).toContain('已关闭')
  expect(toggle('开启服务').element.disabled).toBe(true)
  const password = panel.get<HTMLInputElement>('input[type=password]')
  await password.setValue('  ')
  expect(button('设置密码').element.matches(':disabled')).toBe(true)
  await password.setValue(' 访问密码 ')
  invoke.mockResolvedValueOnce({ ...off, hasPassword: true })
  await click('设置密码')
  expect(invoke).toHaveBeenCalledWith(remote + 'SetPassword', ' 访问密码 ')
  expect(password.element.value).toBe('')
  expect(toggle('开启服务').element.disabled).toBe(false)
  invoke.mockResolvedValueOnce({ ...off, hasPassword: true, enabled: true, status: '等待允许网络', code: 'ABCD-1234-ABCD-1234-ABCD' })
  await toggle('开启服务').setValue(true)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetEnabled', true)
  expect(panel.text()).toContain('等待允许网络')
  expect(panel.text()).toContain('ABCD-1234-ABCD-1234-ABCD')
  await click('工作库')
  await panel.get('input[aria-label="工作库"]').setValue('/draft.db')
  await click('远程阅读')
  await click('工作库')
  expect(panel.get<HTMLInputElement>('input[aria-label="工作库"]').element.value).toBe('/draft.db')
  expect(panel.emitted('opened')).toBeUndefined()
})

const wifi = { id: 'w', name: 'Wi-Fi', ip: '192.168.1.10', rememberable: true, mode: 'deny', address: '', issue: '' }
const vpn = { id: 'v', name: 'VPN', ip: '10.0.0.5', rememberable: false, mode: 'deny', address: '', issue: '' }
const waiting = { ...off, enabled: true, hasPassword: true, status: '等待允许网络', networks: [wifi, vpn], code: 'ABCD-1234-ABCD-1234-ABCD' }
const allowed = { ...wifi, mode: 'remember', address: '192.168.1.10:8912' }
const active = { ...waiting, running: true, status: '运行中', networks: [allowed, vpn] }

it('未开启远程阅读也能常驻后台，登录启动依赖后台运行，关闭后台同时取消登录启动', async () => {
  await open(off)
  const background = toggle('关闭主窗口后在后台运行')
  expect(panel.text()).toContain('点击菜单栏或系统托盘图标重新打开')
  const login = toggle('登录电脑后在后台启动')
  expect(background.element.checked).toBe(false)
  expect(background.element.disabled).toBe(false)
  expect(login.element.checked).toBe(false)
  expect(login.element.disabled).toBe(true)
  invoke.mockResolvedValueOnce({ ...off, background: true })
  await background.setValue(true)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetBackground', true, false)
  expect(login.element.disabled).toBe(false)
  invoke.mockResolvedValueOnce({ ...off, background: true, loginStart: true })
  await login.setValue(true)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetBackground', true, true)
  expect(login.element.checked).toBe(true)
  invoke.mockResolvedValueOnce(off)
  await background.setValue(false)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetBackground', false, false)
  expect(login.element.checked).toBe(false)
  expect(login.element.disabled).toBe(true)
  expect(toggle('开启服务').element.checked).toBe(false)
})

it('切换托盘图标即时生效，保存失败时保留原图标，后台开关不变', async () => {
  const initial = { ...active, background: true, loginStart: true }
  await open(initial)
  expect(button('纯色').attributes('aria-pressed')).toBe('true')
  expect(panel.text()).toContain('跟随系统明暗变化')
  const color = { ...initial, colorTrayIcon: true }
  invoke.mockResolvedValueOnce(color)
  await click('彩色')
  expect(invoke).toHaveBeenLastCalledWith(remote + 'SetColorTrayIcon', true)
  expect(button('彩色').attributes('aria-pressed')).toBe('true')
  invoke.mockRejectedValueOnce(new Error('无法保存图标')).mockResolvedValueOnce(color)
  await click('纯色')
  expect(panel.get('[role=alert]').text()).toContain('无法保存图标')
  expect(button('彩色').attributes('aria-pressed')).toBe('true')
  invoke.mockResolvedValueOnce(initial)
  await click('纯色')
  expect(invoke).toHaveBeenLastCalledWith(remote + 'SetColorTrayIcon', false)
  expect(button('纯色').attributes('aria-pressed')).toBe('true')
  expect(toggle('登录电脑后在后台启动').element.checked).toBe(true)
  expect(toggle('开启服务').element.checked).toBe(true)
})

it('停服保留两项后台设置，保存失败时按电脑实际状态恢复开关', async () => {
  await open({ ...active, background: true, loginStart: true })
  const stopped = { ...off, hasPassword: true, background: true, loginStart: true }
  invoke.mockResolvedValueOnce(stopped)
  await toggle('开启服务').setValue(false)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetEnabled', false)
  expect(toggle('关闭主窗口后在后台运行').element.checked).toBe(true)
  expect(toggle('登录电脑后在后台启动').element.checked).toBe(true)
  invoke.mockRejectedValueOnce(new Error('无法保存后台设置'))
    .mockResolvedValueOnce({ ...stopped, loginStart: false })
  await toggle('关闭主窗口后在后台运行').setValue(false)
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toContain('无法保存后台设置')
  expect(toggle('关闭主窗口后在后台运行').element.checked).toBe(true)
  expect(toggle('登录电脑后在后台启动').element.checked).toBe(false)
  expect(toggle('开启服务').element.checked).toBe(false)
})

it('逐个允许网络，只记住可识别的网络，显示实际监听端口和发现故障，撤销后地址消失', async () => {
  await open(waiting)
  const ports = panel.get('dl')
  expect(ports.get('dt').text()).toBe('服务端口')
  expect(ports.get('dd').text()).toContain('请在下方为可信网络选择「仅本次允许」或「允许并记住」')
  expect(ports.find('code').exists()).toBe(false)
  const home = panel.get('select[aria-label="Wi-Fi 192.168.1.10"]')
  const tunnel = panel.get('select[aria-label="VPN 10.0.0.5"]')
  expect(home.text()).toContain('允许并记住')
  expect(tunnel.text()).not.toContain('允许并记住')
  expect(tunnel.text()).toContain('仅本次允许')
  invoke.mockResolvedValueOnce(active)
  await home.setValue('remember')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'AllowNetwork', 'w', 'remember')
  expect(ports.get('code.select-text').text()).toBe('8912')
  expect(panel.text()).toContain('192.168.1.10:8912')
  const temporary = { ...vpn, mode: 'once', address: '10.0.0.5:9123' }
  invoke.mockResolvedValueOnce({ ...active, networks: [allowed, { ...temporary, issue: '无法发布自动发现，请手填地址或重试' }] })
  await tunnel.setValue('once')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'AllowNetwork', 'v', 'once')
  expect(ports.findAll('dd > span').map(item => item.text())).toEqual(['Wi-Fi（192.168.1.10）8912', 'VPN（10.0.0.5）9123'])
  expect(panel.text()).toContain('192.168.1.10:8912')
  expect(panel.text()).toContain('10.0.0.5:9123')
  expect(panel.text()).toContain('无法发布自动发现')
  invoke.mockResolvedValueOnce({ ...active, networks: [allowed, temporary] })
  await click('重试')
  expect(invoke).toHaveBeenCalledWith(remote + 'Retry')
  expect(panel.text()).not.toContain('无法发布自动发现')
  invoke.mockResolvedValueOnce(active)
  await tunnel.setValue('deny')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'AllowNetwork', 'v', 'deny')
  expect(ports.get('dd').text()).toBe('8912')
  expect(panel.text()).not.toContain('9123')
})

it('同一端口只显示一次，轮询时更新实际端口，监听失败不显示旧端口或零端口', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  await open({ ...active, networks: [allowed, { ...vpn, mode: 'once', address: '10.0.0.5:8912' }] })
  const ports = panel.get('dl dd')
  expect(ports.text()).toBe('8912')
  expect(panel.text()).toContain('10.0.0.5:8912')
  invoke.mockResolvedValueOnce({ ...active, networks: [{ ...allowed, address: '192.168.1.10:45678' }] })
  await vi.advanceTimersByTimeAsync(4000)
  expect(ports.text()).toBe('45678')
  expect(panel.text()).not.toContain('8912')
  invoke.mockResolvedValueOnce({ ...waiting, status: '无法监听，请重试', networks: [{ ...allowed, address: '' }] })
  await vi.advanceTimersByTimeAsync(4000)
  expect(panel.get('dl dd').text()).toBe('尚未监听')
  expect(panel.text()).not.toContain('45678')
  invoke.mockResolvedValueOnce({ ...active, networks: [{ ...allowed, address: '192.168.1.10:0' }] })
  await vi.advanceTimersByTimeAsync(4000)
  expect(panel.get('dl dd').text()).toBe('尚未监听')
  expect(panel.text()).not.toContain('192.168.1.10:0')
})

it('默认自动分配，停服时可校验并保存手动端口，再切回自动分配', async () => {
  await open(off)
  const mode = panel.get<HTMLSelectElement>('#port-mode')
  expect(mode.element.value).toBe('auto')
  expect(button('应用端口').element.matches(':disabled')).toBe(true)
  await mode.setValue('manual')
  const input = panel.get<HTMLInputElement>('[aria-label="端口号"]')
  expect(input.element.value).toBe('')
  for (const invalid of ['', '0', '-1', '65536', '1.5', '1e3', '0x50']) {
    await input.setValue(invalid)
    expect(panel.text()).toContain('请输入 1 到 65535 之间的整数')
    expect(button('应用端口').element.matches(':disabled')).toBe(true)
    await input.trigger('keydown', { key: 'Enter' })
  }
  await input.setValue('1')
  expect(panel.text()).toContain('开启服务并允许网络后才会检查占用')
  expect(button('应用端口').element.matches(':disabled')).toBe(false)
  await input.setValue('65535')
  expect(invoke).not.toHaveBeenCalledWith(remote + 'SetPort', expect.anything())
  invoke.mockResolvedValueOnce({ ...off, fixedPort: 65535 })
  await click('应用端口')
  expect(invoke).toHaveBeenLastCalledWith(remote + 'SetPort', 65535)
  expect(button('应用端口').element.matches(':disabled')).toBe(true)
  await input.trigger('keydown', { key: 'Enter' })
  expect(invoke.mock.calls.filter(([name]) => name === remote + 'SetPort')).toHaveLength(1)
  expect(panel.get('dl dd').text()).toBe('服务已关闭')
  await mode.setValue('auto')
  expect(panel.text()).toContain('当前固定为 65535')
  invoke.mockResolvedValueOnce(off)
  await click('应用端口')
  expect(invoke).toHaveBeenLastCalledWith(remote + 'SetPort', 0)
  expect(panel.find('[aria-label="端口号"]').exists()).toBe(false)
  expect(button('应用端口').element.matches(':disabled')).toBe(true)
})

it('手动指定时可直接固定共用的监听端口，应用期间锁定输入并隐藏旧地址', async () => {
  const shared = { ...active, networks: [allowed, { ...vpn, mode: 'once', address: '10.0.0.5:8912' }] }
  await open(shared)
  const mode = panel.get<HTMLSelectElement>('#port-mode')
  await mode.setValue('manual')
  const input = panel.get<HTMLInputElement>('[aria-label="端口号"]')
  expect(input.element.value).toBe('8912')
  let finish!: (state: object) => void
  invoke.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await input.trigger('keydown', { key: 'Enter' })
  expect(invoke).toHaveBeenLastCalledWith(remote + 'SetPort', 8912)
  expect(mode.element.disabled).toBe(true)
  expect(input.element.disabled).toBe(true)
  expect(panel.find('dl code').exists()).toBe(false)
  expect(panel.text()).not.toContain(allowed.address)
  finish({ ...shared, fixedPort: 8912 })
  await flushPromises()
  expect(panel.get('dl dd').text()).toBe('8912')
  expect(button('应用端口').element.matches(':disabled')).toBe(true)
})

it('各网卡端口不同时不替用户选择，轮询和占用报错都保留草稿，实际地址仍取自服务', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  await open({ ...active, networks: [allowed, { ...vpn, mode: 'once', address: '10.0.0.5:9123' }] })
  await panel.get('#port-mode').setValue('manual')
  const input = panel.get<HTMLInputElement>('[aria-label="端口号"]')
  expect(input.element.value).toBe('')
  await input.setValue('9180')
  invoke.mockResolvedValueOnce(active)
  await vi.advanceTimersByTimeAsync(4000)
  expect(input.element.value).toBe('9180')
  expect(panel.get('dl dd').text()).toBe('8912')
  invoke.mockRejectedValueOnce(new Error('端口 9180 已被占用')).mockResolvedValueOnce(active)
  await click('应用端口')
  expect(panel.get('[role=alert]').text()).toContain('端口 9180 已被占用')
  expect(panel.text()).toContain('当前为自动分配')
  expect(input.element.value).toBe('9180')
  expect(panel.get('dl dd').text()).toBe('8912')
  invoke.mockResolvedValueOnce({ ...active, fixedPort: 9180, networks: [{ ...allowed, address: '192.168.1.10:9180' }] })
  await click('应用端口')
  expect(panel.find('[role=alert]').exists()).toBe(false)
  expect(panel.get('dl dd').text()).toBe('9180')
  expect(panel.text()).toContain('192.168.1.10:9180')
})

it('状态轮询失败后重新读取，不覆盖编辑中的端口号', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  await open({ ...active, fixedPort: 8912 })
  await panel.get('[aria-label="端口号"]').setValue('9180')
  invoke.mockRejectedValueOnce(new Error('暂时无法读取状态'))
  await vi.advanceTimersByTimeAsync(4000)
  expect(panel.get('[role=alert]').text()).toContain('暂时无法读取状态')
  await click('重试')
  expect(panel.get<HTMLInputElement>('[aria-label="端口号"]').element.value).toBe('9180')
  expect(panel.get('dl dd').text()).toBe('8912')
})

it('已保存的手动端口启动时被占用，仍可修改设置，不显示为实际监听端口', async () => {
  const issue = '端口 9191 已被占用'
  await open({ ...waiting, fixedPort: 9191, status: issue, networks: [{ ...allowed, address: '', issue }] })
  expect(panel.get<HTMLSelectElement>('#port-mode').element.value).toBe('manual')
  expect(panel.get<HTMLInputElement>('[aria-label="端口号"]').element.value).toBe('9191')
  expect(panel.get('dl dd').text()).toBe('尚未监听')
  expect(panel.text()).toContain(issue)
  expect(button('重试').element.matches(':disabled')).toBe(false)
})

it('启动和关闭期间不显示端口，操作完成后按实际监听状态显示', async () => {
  const stopped = { ...off, hasPassword: true }
  await open(stopped)
  expect(panel.get('dl dd').text()).toBe('服务已关闭')
  let finish!: (state: object) => void
  invoke.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await toggle('开启服务').setValue(true)
  expect(panel.text()).toContain('正在启动')
  expect(panel.find('dl code').exists()).toBe(false)
  finish(active)
  await flushPromises()
  expect(panel.get('dl code').text()).toBe('8912')
  invoke.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await toggle('开启服务').setValue(false)
  expect(panel.text()).toContain('正在关闭')
  expect(panel.text()).not.toContain('8912')
  finish(stopped)
  await flushPromises()
  expect(panel.get('dl dd').text()).toBe('服务已关闭')
})

const phone = { id: 'a', name: '安卓手机', createdAt: '2026-12-28T10:00:00Z' }
const tv = { id: 'b', name: '客厅电视', createdAt: '2026-12-28T10:10:00Z' }
const old = { id: 'c', database: '/old/work.db', target: '/old/library' }

it('全库打包时点设置只进入远程阅读，仍可移除单台、改密退出全部、停服', async () => {
  const page = { name: '示例库', writable: true, total: 0, page: 1, page_size: 20, items: [],
    stats: { total: 0, pending: 0, organized: 0, packed: 0, error: 0 } }
  invoke.mockImplementation(async (method: string) => {
    if (method.endsWith('.Resume')) return page
    if (method.endsWith('.Settings')) return { database: '/work.db', kavita_library: '/books' }
    if (method.endsWith('.TaskProgress')) return { task_id: 'P', phase: 'packing', status: 'running', total: 400, current: 1 }
    if (method.endsWith('.AppVersion')) return 'dev'
    if (method === remote + 'State') return { ...active, devices: [phone, tv], bindings: [old] }
    throw new Error(method)
  })
  panel = mount(App)
  await flushPromises()
  expect(panel.get('[aria-label="后台任务"]').text()).toContain('1 / 400')
  await click('设置')
  const dialog = panel.get('dialog[open]')
  expect(dialog.text()).toContain('远程阅读')
  expect(dialog.text()).not.toMatch(/保存设置|切换工作库|同步标签翻译/)
  expect(dialog.text()).toContain('安卓手机')
  expect(dialog.text()).toContain('客厅电视')
  invoke.mockResolvedValueOnce({ ...active, devices: [tv] })
  await dialog.get('[aria-label="移除 安卓手机"]').trigger('click')
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'RemoveDevice', 'a')
  expect(dialog.text()).not.toContain('安卓手机')
  expect(dialog.text()).toContain('客厅电视')
  expect(dialog.text()).toContain('更改密码会让所有设备退出登录')
  expect(dialog.text()).toContain('用新密码重新登录')
  await dialog.get('input[type=password]').setValue('新密码')
  invoke.mockResolvedValueOnce(active)
  await click('更改密码')
  expect(invoke).toHaveBeenCalledWith(remote + 'SetPassword', '新密码')
  expect(dialog.text()).not.toContain('客厅电视')
  invoke.mockResolvedValueOnce({ ...off, hasPassword: true })
  await toggle('开启服务').setValue(false)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetEnabled', false)
  expect(dialog.text()).toContain('已关闭')
  await dialog.trigger('cancel')
  expect(panel.find('dialog[open]').exists()).toBe(false)
  expect(button('批量打包').element.matches(':disabled')).toBe(true)
})

it('打开时跟随网络变化和新设备，旧查询迟到不会恢复停服前的地址', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  await open(waiting)
  invoke.mockResolvedValueOnce({ ...active, devices: [phone] })
  await vi.advanceTimersByTimeAsync(5000)
  expect(panel.text()).toContain('192.168.1.10:8912')
  expect(panel.text()).toContain('安卓手机')
  let finish!: (state: object) => void
  invoke.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await vi.advanceTimersByTimeAsync(5000)
  invoke.mockResolvedValueOnce({ ...off, hasPassword: true, devices: [phone] })
  await toggle('开启服务').setValue(false)
  await flushPromises()
  finish(active)
  await flushPromises()
  expect(panel.text()).toContain('已关闭')
  expect(panel.text()).not.toContain('8912')
  expect(panel.text()).toContain('安卓手机')
})

it('停服保存失败立即重读真实状态，无网络时可重试，未打开工作库时有返回入口', async () => {
  await open(active)
  const failure = '无法保存设置'
  let finish!: (state: object) => void
  invoke.mockRejectedValueOnce(new Error(failure))
    .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await toggle('开启服务').setValue(false)
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toContain(failure)
  expect(panel.text()).not.toContain('8912')
  finish({ ...waiting, networks: [], status: '没有可用网络，请连接网络后重试' })
  await flushPromises()
  expect(panel.get('dl dd').text()).toBe('暂无可用网络')
  expect(toggle('开启服务').element.checked).toBe(true)
  expect(panel.text()).not.toContain('192.168.1.10:8912')
  expect(panel.text()).toContain('没有可用网络')
  invoke.mockResolvedValueOnce({ ...active, status: '等待打开工作库' })
  await click('重试')
  expect(panel.find('[role=alert]').exists()).toBe(false)
  expect(panel.text()).toContain('等待打开工作库')
  expect(panel.get('dl dd').text()).toBe('8912')
  await click('工作库')
  expect(panel.text()).toContain('打开工作库')
})

const apk = { versionName: '0.2.0-preview.1+20261228.1', preview: true, notes: '手机和电视均已更新' }
const proxyLabel = '检查和下载更新时使用代理'
const trialLabel = '提供本机试用版'

it('服务关闭时也能启停 Viewer 更新代理，只提交开关，保存期间不能发起检查', async () => {
  const initial = { ...off, canCheckUpdate: true, apk }
  await openViewer(initial)
  const proxy = toggle(proxyLabel)
  expect(proxy.element.checked).toBe(false)
  expect(panel.text()).toContain('「网络与代理」中已保存的地址')
  expect(panel.text()).toContain('不发送 Cookie')
  expect(panel.text()).not.toContain('访问密码')
  let finish!: (state: object) => void
  invoke.mockClear().mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  await proxy.setValue(true)
  expect(invoke.mock.calls).toEqual([[remote + 'SetViewerProxy', true]])
  expect(proxy.element.checked).toBe(false)
  expect(proxy.element.disabled).toBe(true)
  expect(button('远程阅读').element.matches(':disabled')).toBe(true)
  expect(button('检查更新').element.matches(':disabled')).toBe(true)
  finish({ ...initial, useViewerProxy: true })
  await flushPromises()
  expect(proxy.element.checked).toBe(true)
  expect(button('远程阅读').element.matches(':disabled')).toBe(false)
  expect(button('检查更新').element.matches(':disabled')).toBe(false)
  invoke.mockResolvedValueOnce(initial)
  await proxy.setValue(false)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetViewerProxy', false)
  expect(proxy.element.checked).toBe(false)
})

it('Viewer 代理保存失败时显示错误并恢复原值，仍可检查更新和导出', async () => {
  await openViewer({ ...active, canCheckUpdate: true, apk })
  const message = '无法保存远程阅读设置'
  invoke.mockRejectedValueOnce(new Error(message))
  await toggle(proxyLabel).setValue(true)
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toContain(message)
  expect(toggle(proxyLabel).element.checked).toBe(false)
  expect(button('检查更新').element.matches(':disabled')).toBe(false)
  expect(button('导出 APK').element.matches(':disabled')).toBe(false)
})

it('检查中仍可更改代理，按电脑返回的状态显示检查已取消', async () => {
  const initial = { ...active, canCheckUpdate: true, apk, useViewerProxy: true }
  await openViewer({ ...initial, checkingUpdate: true, updateStatus: '正在检查 Viewer 更新…' })
  expect(panel.text()).toContain('切换会停止本次检查或下载')
  invoke.mockResolvedValueOnce({ ...initial, useViewerProxy: false, updateStatus: '已停止检查 Viewer 更新' })
  await toggle(proxyLabel).setValue(false)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetViewerProxy', false)
  expect(panel.text()).toContain('已停止检查 Viewer 更新')
  expect(panel.text()).not.toContain('切换会停止本次检查或下载')
  expect(button('检查更新').element.matches(':disabled')).toBe(false)
})

it('本机试用版开关独立于代理和 GitHub 检查结果，切换时显示电脑实际提供的版本', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const initial = { ...active, canCheckUpdate: true, apk, useViewerProxy: true, updateStatus: '没有可用的兼容新版' }
  const trial = { versionName: '0.2.0-dev+20261230.1', preview: false, notes: '试用说明' }
  await openViewer(initial)
  const trials = toggle(trialLabel)
  expect(trials.element.checked).toBe(false)
  invoke.mockResolvedValueOnce({ ...initial, viewerTrials: true, trialStatus: '等待本机试用包，当前提供公开版。' })
  await trials.setValue(true)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetViewerTrials', true)
  expect(trials.element.checked).toBe(true)
  expect(toggle(proxyLabel).element.checked).toBe(true)
  expect(panel.text()).toContain('等待本机试用包')
  expect(panel.text()).toContain(apk.versionName)
  expect(panel.text()).not.toContain('（试用版）')
  invoke.mockResolvedValueOnce({ ...initial, viewerTrials: true, apk: trial, trialStatus: '正在提供本机试用版。' })
  await vi.advanceTimersByTimeAsync(4000)
  expect(panel.text()).toContain(initial.updateStatus)
  expect(panel.text()).toContain('正在提供本机试用版')
  expect(panel.text()).toContain(trial.versionName)
  expect(panel.text()).toContain('（试用版）')
  expect(panel.text()).toContain(trial.notes)
  invoke.mockResolvedValueOnce(initial)
  await trials.setValue(false)
  await flushPromises()
  expect(invoke).toHaveBeenCalledWith(remote + 'SetViewerTrials', false)
  expect(trials.element.checked).toBe(false)
  expect(panel.text()).toContain(apk.versionName)
  expect(panel.text()).not.toContain('正在提供本机试用版')
  expect(panel.text()).not.toContain('（试用版）')
})

it('服务关闭时可核对 Viewer 版本和预览说明，取消导出不误报成功，可选新路径导出', async () => {
  await openViewer({ ...off, canCheckUpdate: true, apk })
  expect(panel.text()).toContain(apk.versionName)
  expect(panel.text()).toContain('预览版')
  expect(panel.text()).toContain(apk.notes)
  invoke.mockResolvedValueOnce('').mockResolvedValueOnce('/exports/viewer.apk')
  await click('导出 APK')
  expect(panel.text()).not.toContain('已导出')
  await click('导出 APK')
  expect(invoke).toHaveBeenCalledWith(remote + 'ExportAPK')
  expect(panel.text()).toContain('/exports/viewer.apk')
  await click('远程阅读')
  expect(panel.text()).not.toContain('/exports/viewer.apk')
  expect(panel.text()).toContain('已关闭')
})

it('未开启服务也能手动检查，后台下载时仍能导出并操作开关，轮询显示新包', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const initial = { ...off, hasPassword: true, canCheckUpdate: true, apk }
  await openViewer(initial)
  expect(panel.text()).toContain('GitHub')
  invoke.mockClear().mockResolvedValueOnce(undefined)
  await click('检查更新')
  expect(invoke).toHaveBeenCalledTimes(1)
  expect(invoke).toHaveBeenCalledWith(remote + 'CheckViewerUpdate')
  expect(panel.text()).toContain('正在检查 Viewer 更新')
  expect(button('检查更新').element.matches(':disabled')).toBe(true)
  expect(button('导出 APK').element.matches(':disabled')).toBe(false)
  await click('远程阅读')
  expect(toggle('开启服务').element.disabled).toBe(false)
  await click(viewer)
  expect(button('检查更新').element.matches(':disabled')).toBe(true)
  expect(invoke).toHaveBeenCalledTimes(1)
  invoke.mockResolvedValueOnce({ ...initial, checkingUpdate: true, updateStatus: '正在下载 Viewer…' })
  await vi.advanceTimersByTimeAsync(4000)
  expect(panel.text()).toContain('正在下载 Viewer')
  expect(button('检查更新').element.matches(':disabled')).toBe(true)
  const latest = { versionName: '0.2.0+20261229.1', preview: false, notes: '优化手机阅读' }
  invoke.mockResolvedValueOnce({ ...initial, apk: latest, updateStatus: '已下载新版 Viewer' })
  await vi.advanceTimersByTimeAsync(4000)
  expect(panel.text()).toContain(latest.versionName)
  expect(panel.text()).toContain(latest.notes)
  expect(panel.text()).toContain('已下载新版 Viewer')
  expect(panel.text()).not.toContain(apk.versionName)
  expect(button('检查更新').element.matches(':disabled')).toBe(false)
})

it('发起检查失败只提示错误，保留现有安装包和服务状态，不额外查询工作库', async () => {
  await openViewer({ ...active, apk, canCheckUpdate: true })
  invoke.mockClear().mockRejectedValueOnce(new Error('无法检查 Viewer 更新'))
  await click('检查更新')
  expect(invoke).toHaveBeenCalledTimes(1)
  expect(panel.text()).toContain('无法检查 Viewer 更新')
  expect(panel.text()).toContain(apk.versionName)
  expect(button('检查更新').element.matches(':disabled')).toBe(false)
  expect(button('导出 APK').element.matches(':disabled')).toBe(false)
  await click('远程阅读')
  expect(toggle('开启服务').element.checked).toBe(true)
  expect(invoke).toHaveBeenCalledTimes(1)
})

it('自动检查失败时仍能导出已有包和手动重试', async () => {
  await openViewer({ ...active, apk, canCheckUpdate: true, updateStatus: '无法连接 GitHub，继续使用已有安装包。' })
  expect(panel.text()).toContain('无法连接 GitHub')
  expect(panel.text()).toContain(apk.versionName)
  expect(button('检查更新').element.matches(':disabled')).toBe(false)
  expect(button('导出 APK').element.matches(':disabled')).toBe(false)
  expect(invoke).not.toHaveBeenCalledWith(remote + 'CheckViewerUpdate')
})

it('开发版可导出调试 APK，不显示联网检查入口', async () => {
  await openViewer({ ...off, apk: { versionName: 'dev+20261229.1', preview: false, notes: '本地调试' } })
  expect(panel.text()).not.toContain('检查更新')
  expect(panel.text()).not.toContain(proxyLabel)
  expect(panel.text()).not.toContain(trialLabel)
  expect(button('导出 APK').element.matches(':disabled')).toBe(false)
})

it('整库搬迁必须核对已保存路径、选择原书库并确认；核验未通过保留错误和重试入口', async () => {
  const source = { ...active, bindings: [old] }
  await open(source, true)
  await click('工作库与打包')
  await panel.get('[aria-label="书库"]').setValue('/draft')
  await click('远程阅读')
  await panel.get('summary').trigger('click')
  for (const path of ['/books', '/work.db', '/old/work.db', '/old/library']) expect(panel.text()).toContain(path)
  expect(panel.text()).not.toContain('/draft')
  expect(button('确认沿用').element.matches(':disabled')).toBe(true)
  await panel.get('input[type=radio]').setValue()
  expect(invoke).not.toHaveBeenCalledWith(remote + 'Reuse', old.id)
  const message = '未找到已核验且相对路径未变的登记包，请先扫描当前目标书库。'
  invoke.mockRejectedValueOnce(new Error(message))
  await click('确认沿用')
  expect(invoke).toHaveBeenCalledWith(remote + 'Reuse', old.id)
  expect(panel.get('[role=alert]').text()).toContain(message)
  invoke.mockResolvedValueOnce(active)
  await click('确认沿用')
  expect(panel.text()).toContain('已沿用原书库的阅读记录')
  expect(panel.text()).not.toContain('/old/library')
  expect(panel.find('[role=alert]').exists()).toBe(false)
})

it('工作库任务进行中不能提交沿用阅读记录', async () => {
  invoke.mockResolvedValue({ ...active, bindings: [old] })
  panel = mount(Settings, { props: { writable: true, running: true } })
  await flushPromises()
  expect(panel.text()).not.toContain('确认沿用')
  expect(panel.text()).toContain('工作库设置暂不可用')
})

it('核验失败重读后原书库已消失，必须重新选择，不能误把另一库当作原库', async () => {
  const another = { id: 'd', database: '/other/work.db', target: '/other/library' }
  await open({ ...active, bindings: [old, another] }, true)
  await panel.get('summary').trigger('click')
  await panel.get('input[type=radio]').setValue()
  invoke.mockRejectedValueOnce(new Error('工作库正忙')).mockResolvedValueOnce({ ...active, bindings: [another] })
  await click('确认沿用')
  expect(panel.text()).not.toContain(old.target)
  expect(panel.text()).toContain(another.target)
  expect(button('确认沿用').element.matches(':disabled')).toBe(true)
})

it('切换远程阅读和 Viewer 共用一次状态请求，不新增窗口，Esc 直接关闭设置', async () => {
  let finish!: (state: object) => void
  invoke.mockResolvedValueOnce('dev').mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  panel = mount(Settings, { props: { writable: false }, attachTo: document.body })
  const dialog = panel.get('dialog[open]')
  await click('远程阅读')
  expect(panel.get('h2').text()).toContain('远程阅读')
  expect(panel.get('[role=status]').text()).toContain('正在读取远程阅读')
  await click(viewer)
  expect(panel.get('h2').text()).toContain(viewer)
  expect(panel.get('[role=status]').text()).toContain('正在读取 Viewer')
  finish({ ...off, apk })
  await flushPromises()
  expect(panel.text()).toContain(apk.versionName)
  expect(panel.find('input[type=password]').exists()).toBe(false)
  await click('远程阅读')
  expect(panel.findAll('dialog[open]')).toHaveLength(1)
  expect(panel.get('dialog[open]').element).toBe(dialog.element)
  expect(panel.text()).not.toContain(apk.versionName)
  expect(invoke.mock.calls.filter(([method]) => method === remote + 'State')).toHaveLength(1)
  await dialog.trigger('cancel')
  expect(panel.emitted('cancel')).toHaveLength(1)
})
