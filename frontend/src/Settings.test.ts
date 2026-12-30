import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import Settings from './Settings.vue'
import './test/dialog'

const { saved, syncTags, reveal, revealLogs, appVersion, currentPaths, currentNetwork } = vi.hoisted(() => ({
  saved: vi.fn(), syncTags: vi.fn(), reveal: vi.fn(), revealLogs: vi.fn(), appVersion: vi.fn(), currentPaths: vi.fn(), currentNetwork: vi.fn(),
}))
vi.mock('./settings', () => ({
  currentPaths, currentNetwork, syncTags, reveal, revealLogs, appVersion,
  selectPath: async (kind: string) => kind === 'new' ? '/sample/work.db' : '/sample/legacy.yaml',
  preview: async () => ({
    mode: 'import', legacy_config: '/sample/legacy.yaml', legacy_database: '/sample/old.db',
    paths: {
      database: '', ehviewer_download: '/old/downloads', ehviewer_database: '/old/export.db',
      kavita_library: '/sample/library', translations: '/old/tags.json',
    },
  }),
  configure: async (setup: {paths: { database: string }}) => {
    saved(setup)
    const { paths } = setup
    if (paths.database !== '/sample/work.db') throw new Error('请选择未占用的工作库文件名。')
    return { writable: true, name: 'work.db', total: 8 }
  },
}))

beforeEach(() => {
  vi.resetAllMocks()
  appVersion.mockResolvedValue('dev-abcdef1-dirty')
  currentPaths.mockResolvedValue({
    database: '/sample/work.db', translations: '/sample/tags.json',
    ehviewer_download: '/sample/downloads', ehviewer_database: '/sample/export.db', kavita_library: '/sample/library',
  })
})

async function expand(panel: VueWrapper, title: string) {
  const details = panel.findAll('details').find(d => d.get('summary').text().includes(title))!
  await details.get('summary').trigger('click')
  await details.trigger('toggle')
  await flushPromises()
  return details
}

it('预览旧配置后另选副本，失败时保留填写的路径以便重试', async () => {
  const panel = mount(Settings, { props: { writable: false } })
  expect(panel.text()).not.toContain('同步标签翻译')
  const button = (label: string) => panel.findAll('button').find(b => b.text() === label)!
  await button('从旧库导入').trigger('click')
  await button('选择 YAML').trigger('click')
  await flushPromises()
  const input = (label: string) => panel.get<HTMLInputElement>('input[aria-label="'+label+'"]')
  expect(input('旧版整理库').element.value).toBe('/sample/old.db')
  await expand(panel, '核对 EhViewer')
  expect(input('下载源').element.value).toBe('/old/downloads')
  expect(input('工作库').element.value).toBe('')
  await input('工作库').setValue('/sample/old.db')
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toContain('未占用')
  expect(input('书库').element.value).toBe('/sample/library')
  await input('工作库').setValue('/sample/work.db')
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(saved.mock.lastCall?.[0].paths).toMatchObject({
    ehviewer_download: '/old/downloads', ehviewer_database: '/old/export.db', translations: '/old/tags.json',
  })
  expect(panel.emitted('opened')?.[0]).toEqual([{ writable: true, name: 'work.db', total: 8 }])
  expect(syncTags).not.toHaveBeenCalled()
})

it('当前工作库仅在点击同步后读取已保存的翻译文件，报告结果且保留设置草稿', async () => {
  syncTags.mockResolvedValue({ total: 7, imported: 3, updated: 1, errors: [] })
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  const library = panel.get<HTMLInputElement>('[aria-label="书库"]')
  await library.setValue('/sample/other')
  await expand(panel, '标签翻译')
  expect(syncTags).not.toHaveBeenCalled()
  await panel.findAll('button').find(b => b.text() === '同步标签翻译')!.trigger('click')
  await flushPromises()
  expect(syncTags.mock.calls).toEqual([[]])
  expect(panel.get('[role=status]').text()).toContain('共 7 条，新增 3 条，更新 1 条')
  expect(panel.emitted('synced')).toHaveLength(1)
  expect(library.element.value).toBe('/sample/other')
  expect(saved).not.toHaveBeenCalled()
})

it('未设置翻译文件或路径已修改时禁止同步，保存设置也不触发同步', async () => {
  for (const translations of ['', '/sample/old.json']) {
    currentPaths.mockResolvedValueOnce({ database: '/sample/work.db', translations })
    const panel = mount(Settings, { props: { writable: true } })
    await flushPromises()
    await expand(panel, '标签翻译')
    const button = panel.findAll('button').find(b => b.text() === '同步标签翻译')!
    if (!translations) expect(button.attributes('disabled')).toBeDefined()
    await panel.get('[aria-label="标签翻译"]').setValue('/sample/new.json')
    expect(button.attributes('disabled')).toBeDefined()
    expect(panel.text()).toContain('选择翻译文件并保存设置')
    await button.trigger('click')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(panel.emitted('saved')).toHaveLength(1)
    expect(syncTags).not.toHaveBeenCalled()
  }
})

it.each(['返回设置', 'Esc'])('切换时默认打开已有库，通过 %s 返回保留路径、打包和网络草稿', async action => {
  currentNetwork.mockResolvedValue({ cookie: 'sample', proxy: '', delay: 1 })
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  const button = (label: string) => panel.findAll('button').find(b => b.text() === label)!
  const input = (label: string) => panel.get<HTMLInputElement>('input[aria-label="'+label+'"]')
  expect(panel.find('[aria-pressed]').exists()).toBe(false)
  expect(input('工作库').element.readOnly).toBe(true)
  expect(panel.text()).toContain('「漫画来源」')
  expect(panel.find('[aria-label="下载源"]').exists()).toBe(false)
  expect(panel.find('[aria-label="导出库"]').exists()).toBe(false)
  await input('书库').setValue('/sample/draft')
  expect(input('转换图片为 WebP').element.checked).toBe(true)
  await input('转换图片为 WebP').setValue(false)
  await expand(panel, 'ExHentai 网络设置')
  await panel.get('button[aria-label="清除 Cookie"]').trigger('click')
  await button('切换工作库').trigger('click')
  expect(panel.text()).not.toContain('转换图片为 WebP')
  expect(button('打开工作库').attributes('aria-pressed')).toBe('true')
  expect(panel.get('footer').text()).toContain('返回设置')
  expect(panel.get('footer').text()).not.toContain('取消')
  expect(panel.text()).toContain('只保存一套路径和网络设置')
  expect(input('工作库').element.value).toBe('')
  const paths = panel.get('details')
  expect(paths.get('summary').text()).toContain('覆盖书库、EhViewer 和标签翻译路径')
  expect(paths.attributes('open')).toBeUndefined()
  await paths.get('summary').trigger('click')
  expect(input('下载源').element.value).toBe('')
  await input('下载源').setValue('/sample/other')
  if (action === 'Esc') await panel.get('dialog').trigger('cancel')
  else await button('返回设置').trigger('click')
  expect(panel.emitted('cancel')).toBeUndefined()
  expect(saved).not.toHaveBeenCalled()
  expect(currentPaths).toHaveBeenCalledTimes(1)
  expect(input('书库').element.value).toBe('/sample/draft')
  expect(input('工作库').element.value).toBe('/sample/work.db')
  expect(input('转换图片为 WebP').element.checked).toBe(false)
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(saved.mock.lastCall?.[0]).toMatchObject({ mode: 'save', cookie: '', paths: {
    kavita_library: '/sample/draft', ehviewer_download: '/sample/downloads', ehviewer_database: '/sample/export.db',
    disable_webp: true,
  } })
  expect(panel.emitted('saved')).toHaveLength(1)
})

it('首次使用或只读打开时直接提供三项工作库操作，默认新建', async () => {
  const panel = mount(Settings, { props: { writable: false } })
  const options = panel.findAll('button[aria-pressed]')
  expect(options.map(b => b.text())).toEqual(['打开工作库', '新建工作库', '从旧库导入'])
  expect(options.find(b => b.attributes('aria-pressed') === 'true')?.text()).toBe('新建工作库')
  expect(panel.text()).not.toContain('返回设置')
  expect(panel.get('footer').text()).toContain('取消')
  expect(currentPaths).not.toHaveBeenCalled()
  expect(panel.text()).toContain('整理记录')
  expect(panel.text()).toContain('目标目录 · 可选')
  expect(panel.text()).toContain('切换到其他工作库会替换这套设置')
  expect(panel.find('[aria-label="下载源"]').exists()).toBe(false)
  expect(panel.find('[aria-label="导出库"]').exists()).toBe(false)
  expect(panel.find('details[open]').exists()).toBe(false)
  const submit = panel.get('button[type="submit"]')
  expect(submit.attributes('disabled')).toBeDefined()
  await panel.findAll('button').find(b => b.text() === '选择目录')!.trigger('click')
  await flushPromises()
  expect(submit.attributes('disabled')).toBeUndefined()
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(saved).toHaveBeenCalledWith(expect.objectContaining({
    mode: 'create', delay: 1.5,
    paths: { database: '/sample/work.db', kavita_library: '', ehviewer_download: '', ehviewer_database: '', translations: '' },
  }))
})

it('重新打开设置时沿用已关闭的 WebP 开关，重新勾选后保存为开启', async () => {
  currentPaths.mockResolvedValueOnce({ database: '/sample/work.db', disable_webp: true })
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  const option = panel.get<HTMLInputElement>('[aria-label="转换图片为 WebP"]')
  expect(option.element.checked).toBe(false)
  await option.setValue(true)
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(saved.mock.lastCall?.[0].paths.disable_webp).toBe(false)
})

it('读取当前路径失败时不能保存空设置，重新读取成功后可保存且不影响未保存的漫画编辑', async () => {
  currentPaths.mockRejectedValueOnce(new Error('读取设置失败'))
  const panel = mount(Settings, { props: { writable: true, draftCount: 2 } })
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toBe('读取设置失败')
  expect(panel.get('footer').text()).toContain('版本 dev-abcdef1-dirty')
  expect(panel.get('button[type=submit]').attributes('disabled')).toBeDefined()
  await panel.get('form').trigger('submit')
  expect(saved).not.toHaveBeenCalled()
  await panel.findAll('button').find(b => b.text() === '重新读取设置')!.trigger('click')
  await flushPromises()
  expect(panel.find('[role=alert]').exists()).toBe(false)
  expect(panel.find('footer input[type=checkbox]').exists()).toBe(false)
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(saved.mock.lastCall?.[0]).toMatchObject({
    mode: 'save', paths: { ehviewer_download: '/sample/downloads', ehviewer_database: '/sample/export.db' },
  })
  expect(panel.emitted('saved')).toHaveLength(1)
})

it.each(['打开工作库', '新建工作库', '从旧库导入'])('%s 前必须确认放弃漫画编辑，改选工作库要重新确认', async label => {
  const panel = mount(Settings, { props: { writable: true, draftCount: 2 } })
  await flushPromises()
  const button = (text: string) => panel.findAll('button').find(b => b.text() === text)!
  await button('切换工作库').trigger('click')
  await button(label).trigger('click')
  if (label === '从旧库导入') await panel.get('[aria-label="旧版整理库"]').setValue('/sample/old.db')
  await panel.get('[aria-label="工作库"]').setValue('/sample/another.db')
  expect(panel.get('footer').text()).toContain('有 2 本漫画的编辑尚未保存，切换工作库后会丢失')
  const confirm = panel.get<HTMLInputElement>('input[type=checkbox]')
  await confirm.setValue(true)
  await panel.get('[aria-label="工作库"]').setValue('/sample/work.db')
  expect(confirm.element.checked).toBe(false)
  expect(panel.get('button[type=submit]').attributes('disabled')).toBeDefined()
  await panel.get('form').trigger('submit')
  expect(saved).not.toHaveBeenCalled()
  await confirm.setValue(true)
  expect(panel.get('button[type=submit]').attributes('disabled')).toBeUndefined()
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(saved).toHaveBeenCalledTimes(1)
  expect(panel.emitted('opened')).toHaveLength(1)
})

it('离开当前设置后隐藏同步操作', async () => {
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  await panel.findAll('button').find(b => b.text() === '切换工作库')!.trigger('click')
  for (const label of ['新建工作库', '从旧库导入', '打开工作库']) {
    await panel.findAll('button').find(b => b.text() === label)!.trigger('click')
    await expand(panel, '标签翻译')
    await panel.get('[aria-label="标签翻译"]').setValue('/sample/tags.json')
    expect(panel.text()).not.toContain('同步标签翻译')
  }
  expect(syncTags).not.toHaveBeenCalled()
})

it('同步显示逐条错误和调用失败，重试时清除旧消息', async () => {
  syncTags.mockResolvedValueOnce({ total: 2, imported: 1, updated: 0, errors: ['无效的标签名'] })
    .mockRejectedValueOnce(new Error('工作库不可写'))
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  await expand(panel, '标签翻译')
  const button = panel.findAll('button').find(b => b.text() === '同步标签翻译')!
  await button.trigger('click')
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toContain('无效的标签名')
  expect(panel.emitted('synced')).toHaveLength(1)
  await button.trigger('click')
  await flushPromises()
  expect(panel.get('[role=alert]').text()).toBe('工作库不可写')
  expect(panel.text()).not.toContain('无效的标签名')
  expect(panel.emitted('synced')).toHaveLength(1)
})

it('当前设置可打开书库目录，打开已有工作库时可在高级设置核对下载源', async () => {
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  await panel.get('button[aria-label="打开书库目录"]').trigger('click')
  await flushPromises()
  await panel.findAll('button').find(b => b.text() === '切换工作库')!.trigger('click')
  await expand(panel, '覆盖')
  expect(panel.text()).toContain('其余留空的路径将被清除')
  await panel.get('[aria-label="工作库"]').setValue('/sample/work.db')
  await panel.get('[aria-label="下载源"]').setValue('/other/downloads')
  await panel.get('[aria-label="导出库"]').setValue('/other/export.db')
  await panel.get('button[aria-label="打开下载源目录"]').trigger('click')
  await flushPromises()
  expect(reveal.mock.calls).toEqual([['/sample/library'], ['/other/downloads']])
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(saved.mock.lastCall?.[0].paths).toMatchObject({
    ehviewer_download: '/other/downloads', ehviewer_database: '/other/export.db',
  })
})

it('各设置页都显示同一版本，可独立打开日志目录，不提交或清空草稿', async () => {
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  const button = (label: string) => panel.findAll('button').find(b => b.text() === label)!
  async function checkDraft() {
    expect(panel.get('footer').text()).toContain('版本 dev-abcdef1-dirty')
    const library = panel.get<HTMLInputElement>('[aria-label="书库"]')
    await library.setValue('/sample/draft')
    await button('打开日志目录').trigger('click')
    await flushPromises()
    expect(library.element.value).toBe('/sample/draft')
  }
  await checkDraft()
  await button('切换工作库').trigger('click')
  await panel.get('summary').trigger('click')
  await checkDraft()
  await button('新建工作库').trigger('click')
  await checkDraft()
  await button('从旧库导入').trigger('click')
  await checkDraft()
  expect(revealLogs.mock.calls).toEqual([[], [], [], []])
  expect(appVersion).toHaveBeenCalledTimes(1)
  expect(saved).not.toHaveBeenCalled()
})

it('尚未打开工作库时也能查看版本和日志，打开日志失败后可重试', async () => {
  appVersion.mockResolvedValueOnce('0.2.0-preview.3')
  revealLogs.mockRejectedValueOnce(new Error('无法打开日志目录'))
  const panel = mount(Settings, { props: { writable: false } })
  const button = panel.findAll('button').find(b => b.text() === '打开日志目录')!
  await button.trigger('click')
  await flushPromises()
  expect(panel.get('footer').text()).toContain('版本 0.2.0-preview.3')
  expect(panel.get('[role=alert]').text()).toBe('无法打开日志目录')
  await button.trigger('click')
  await flushPromises()
  expect(panel.find('[role=alert]').exists()).toBe(false)
  expect(revealLogs).toHaveBeenCalledTimes(2)
})

it('版本读取失败仍可读取并保存工作库设置', async () => {
  appVersion.mockRejectedValueOnce(new Error('版本信息不可用'))
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  expect(panel.get('footer').text()).toContain('版本 未知')
  expect(panel.find('[role=alert]').exists()).toBe(false)
  await panel.get('form').trigger('submit')
  await flushPromises()
  expect(panel.emitted('saved')).toHaveLength(1)
})

it('网络设置读取失败时不显示空凭据输入框，重试后才可修改', async () => {
  currentNetwork.mockRejectedValue(new Error('网络设置读取失败'))
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  const details = await expand(panel, 'ExHentai 网络设置')
  expect(panel.get('[role=alert]').text()).toBe('网络设置读取失败')
  expect(details.find('[aria-label="Cookie"]').exists()).toBe(false)
  currentNetwork.mockResolvedValue({ cookie: 'abc', proxy: '', delay: 1.5 })
  await details.get('button').trigger('click')
  await flushPromises()
  expect(details.get<HTMLInputElement>('[aria-label="Cookie"]').element.value).toBe('abc')
  expect(panel.find('[role=alert]').exists()).toBe(false)
})

it('展开当前网络设置才显示原值，折叠后保留草稿，未改动的字段不回传', async () => {
  currentNetwork.mockResolvedValue({ cookie: 'sample=abc', proxy: 'http://localhost:7890', delay: 2.25 })
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  const input = (label: string) => panel.get<HTMLInputElement>('input[aria-label="'+label+'"]')
  expect(currentNetwork).not.toHaveBeenCalled()
  const details = await expand(panel, 'ExHentai 网络设置')
  expect(input('Cookie').element.type).toBe('text')
  expect(input('代理地址').element.type).toBe('text')
  expect(input('Cookie').element.value).toBe('sample=abc')
  expect(input('代理地址').element.value).toBe('http://localhost:7890')
  expect(input('请求延迟（秒）').element.value).toBe('2.25')
  expect(input('请求延迟（秒）').element.validity.stepMismatch).toBe(false)
  expect(details.text()).toContain('socks5://')
  await input('代理地址').setValue('socks5://localhost:1080')
  await details.get('summary').trigger('click')
  await details.get('summary').trigger('click')
  await details.trigger('toggle')
  await flushPromises()
  expect(currentNetwork).toHaveBeenCalledTimes(1)
  expect(input('代理地址').element.value).toBe('socks5://localhost:1080')
  await panel.get('form').trigger('submit')
  await flushPromises()
  const submitted = saved.mock.lastCall?.[0]
  expect(submitted.proxy).toBe('socks5://localhost:1080')
  expect(submitted.cookie).toBeUndefined()
  expect(submitted.delay).toBeUndefined()
  expect(JSON.stringify(submitted)).not.toContain('sample=abc')
})

it('点击输入框内的 × 只清空草稿，保存后才提交空值，零延迟可见', async () => {
  currentNetwork.mockResolvedValue({ cookie: 'sample=abc', proxy: 'http://localhost:7890', delay: 0 })
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  const input = (label: string) => panel.get<HTMLInputElement>('input[aria-label="'+label+'"]')
  const network = await expand(panel, 'ExHentai 网络设置')
  expect(input('请求延迟（秒）').element.value).toBe('0')
  expect(network.find('input[type=checkbox]').exists()).toBe(false)
  const clear = panel.get('button[aria-label="清除 Cookie"]')
  expect(clear.text()).toBe('×')
  await clear.trigger('click')
  expect(input('Cookie').element.value).toBe('')
  expect(panel.find('button[aria-label="清除 Cookie"]').exists()).toBe(false)
  expect(saved).not.toHaveBeenCalled()
  await input('请求延迟（秒）').setValue('2.5')
  await panel.get('form').trigger('submit')
  await flushPromises()
  const submitted = saved.mock.lastCall?.[0]
  expect(submitted.cookie).toBe('')
  expect(submitted.proxy).toBeUndefined()
  expect(submitted.delay).toBe(2.5)
})

it('取消清空不会保存，可在清空后直接重新填写', async () => {
  currentNetwork.mockResolvedValue({ cookie: 'sample', proxy: 'http://localhost:7890', delay: 1 })
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  await expand(panel, 'ExHentai 网络设置')
  await panel.get('button[aria-label="清除 代理地址"]').trigger('click')
  const proxy = panel.get<HTMLInputElement>('[aria-label="代理地址"]')
  expect(proxy.element.value).toBe('')
  await proxy.setValue('http://localhost:8080')
  expect(panel.find('button[aria-label="清除 代理地址"]').exists()).toBe(true)
  await panel.findAll('button').find(b => b.text() === '取消')!.trigger('click')
  expect(panel.emitted('cancel')).toHaveLength(1)
  expect(saved).not.toHaveBeenCalled()
})

it('切到新建、导入或打开时不带入当前库的凭据，提交时不误清空', async () => {
  currentNetwork.mockResolvedValue({ cookie: 'sample=abc', proxy: 'http://localhost:7890', delay: 0 })
  const panel = mount(Settings, { props: { writable: true } })
  await flushPromises()
  await expand(panel, 'ExHentai 网络设置')
  await panel.findAll('button').find(b => b.text() === '切换工作库')!.trigger('click')
  for (const label of ['新建工作库', '从旧库导入', '打开工作库']) {
    await panel.findAll('button').find(b => b.text() === label)!.trigger('click')
    await expand(panel, 'ExHentai 网络设置')
    expect(panel.get<HTMLInputElement>('[aria-label="Cookie"]').element.value).toBe('')
    expect(panel.get<HTMLInputElement>('[aria-label="代理地址"]').element.value).toBe('')
  }
  expect(currentNetwork).toHaveBeenCalledTimes(1)
  await panel.get('[aria-label="工作库"]').setValue('/sample/work.db')
  await panel.get('form').trigger('submit')
  await flushPromises()
  const submitted = saved.mock.lastCall?.[0]
  expect(submitted.mode).toBe('open')
  expect(submitted.paths).toEqual({
    database: '/sample/work.db', ehviewer_download: '', ehviewer_database: '', kavita_library: '', translations: '',
  })
  expect(submitted.cookie).toBeUndefined()
  expect(submitted.proxy).toBeUndefined()
  expect(submitted.delay).toBeUndefined()
  expect(panel.emitted('opened')).toHaveLength(1)
})
