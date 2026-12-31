import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { effectScope, nextTick } from 'vue'
import { shelfStorage } from '../test/shelfStorage'
import { useShelfPreferences } from './preferences'
import ShelfView from './ShelfView.vue'
import { recordPage } from './history'
import { catalog, detail, suggest, readBook, type Card, type Catalog, type Member } from './api'

vi.mock('@wailsio/runtime', () => ({ Call: {}, Events: { On: () => () => {} } }))
vi.mock('./api', () => ({
  catalog: vi.fn(),
  detail: vi.fn(),
  suggest: vi.fn(),
  readBook: vi.fn(),
  coverUrl: (_key: string, _epoch: string, id: string) => '/test/' + id,
}))

const artist = { namespace: 'artist', name: 'moon', displayName: '月' }
const tag = { namespace: 'tag', name: 'sea', displayName: '海' }
const first: Member = {
  bookId: 'one', pathId: 'p1', title: '合成甲', chapter: '2-3', special: false, status: 'packed',
  readable: true, reason: '', tagDetails: [artist, tag], pageCount: 20, notes: '第一册备注',
}
const second: Member = {
  ...first, bookId: 'two', pathId: 'p2', title: '合成乙', chapter: '', special: true, notes: '第二册备注',
}
const missing: Member = {
  ...first, bookId: 'three', pathId: '', title: '合成丙', chapter: '4', status: 'organized',
  readable: false, reason: '未入库，请先入库。', pageCount: undefined,
}
const series: Card = {
  cardId: 'series:one', seriesId: 'one', title: '合成系列', cover: first.bookId,
  groupIds: ['folder:1', 'pending'], members: [first, second, missing],
}
const single: Card = {
  cardId: 'book:three', seriesId: '', title: '合成单本', cover: missing.bookId,
  groupIds: ['folder:2'], members: [missing],
}
const data: Catalog = {
  scope: 'local-scope', epoch: 'epoch',
  groups: [
    { groupId: 'pending', kind: 'pending', name: '待整理' },
    { groupId: 'folder:1', kind: 'folder', name: '第一组', tag: artist },
    { groupId: 'folder:2', kind: 'folder', name: '待整理' },
  ],
  cards: [series, single],
}

let view: VueWrapper<InstanceType<typeof ShelfView>>
let owner: ReturnType<typeof effectScope>
async function open(key = 'local:source') {
  owner?.stop()
  owner = effectScope()
  const prefs = owner.run(useShelfPreferences)!
  view = mount(ShelfView, { attachTo: document.body, props: { sourceKey: key, active: true, prefs } })
  await flushPromises()
}

async function click(selector: string) {
  await view.get(selector).trigger('click')
  await flushPromises()
}

beforeEach(() => {
  shelfStorage()
  vi.mocked(catalog).mockResolvedValue(data)
  vi.mocked(detail).mockImplementation(async (_key, _epoch, id) => data.cards.find(c => c.cardId === id)!)
  vi.mocked(suggest).mockResolvedValue([artist, tag])
})

afterEach(() => {
  view?.unmount()
  owner?.stop()
  vi.unstubAllGlobals()
  vi.resetAllMocks()
  vi.useRealTimers()
})

it('分组隐藏系统入口，按标签原名筛选，搜索始终查全库并逐层返回原位置', async () => {
  await open()
  expect(view.findAll('.folders button')).toHaveLength(2)
  expect(view.findAll('.tile')).toHaveLength(2)
  expect(detail).not.toHaveBeenCalled()
  await click('[title="搜索分组"]')
  await view.get('.rail-title input').setValue('MOON')
  expect(view.findAll('.folders button')).toHaveLength(1)
  await click('.folders button')
  expect(view.findAll('.tile')).toHaveLength(1)
  const area = view.get('.scroll-area').element
  area.scrollTop = 570
  await click('.open-card')
  expect(view.findAll('.read-chapter strong').map(b => b.text())).toEqual([
    '第 2-3 章', '特典', '第 4 章',
  ])
  await click('.section-header button:nth-child(2)')
  expect(view.get('.info').text()).toContain('第一册备注\n\n第二册备注')
  expect(view.findAll('.tags button')).toHaveLength(1)
  await click('.tags button')
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '', [tag])
  expect(view.findAll('.tile')).toHaveLength(2)
  await click('[title="返回上一层"]')
  expect(view.get('.section-header button:nth-child(2)').attributes('aria-pressed')).toBe('true')
  await view.setProps({ active: false })
  await view.setProps({ active: true })
  await click('.trail button')
  expect(view.get('.heading-row h1').text()).toBe('第一组')
  expect(area.scrollTop).toBe(570)
  expect(readBook).not.toHaveBeenCalled()
})

it('详情内清除搜索不叠加原标签，逐层返回时恢复原筛选', async () => {
  await open()
  await click('.open-card')
  await click('.section-header button:nth-child(2)')
  await click('.tags button')
  await click('.open-card')
  await click('[title="清除"]')
  expect(view.find('.chapters').exists()).toBe(true)
  expect(view.find('.chosen button').exists()).toBe(false)
  const field = view.get('.searchbox input')
  await field.setValue('合成')
  await field.trigger('keydown', { key: 'Enter' })
  await flushPromises()
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '合成', [])
  await click('[title="返回上一层"]')
  await click('.trail button')
  expect(view.get('.chosen button').text()).toBe('海')
})

it('最近阅读按设备记录续读，指定章节与从头阅读都从首页，未入库册仍可查阅', async () => {
  const scrollTo = vi.fn()
  Object.defineProperty(HTMLElement.prototype, 'scrollTo', { configurable: true, value: scrollTo })
  try {
    recordPage({ scope: data.scope, bookId: first.bookId, pathId: first.pathId, scan: 1 }, 20, 20, .6, false)
    recordPage({scope:data.scope, bookId:second.bookId, pathId:second.pathId, scan:1}, 7, 20, .25, false, false, 'image')
    await open()
    await click('.nav-main button:nth-child(2)')
    expect(view.findAll('.tile')).toHaveLength(1)
    expect(view.get('.subline').text()).toContain('第 7 页')
    await click('.hover-read')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, second, 7, .25, 'image')
    await click('.open-card')
    expect(scrollTo).toHaveBeenCalledOnce()
    expect(view.get('.chapters .active').text()).toContain(second.title)
    expect(view.findAll('.read-chapter small').map(label => label.text())).toEqual(['20 / 20 页', '7 / 20 页', '未入库'])
    expect(view.find('.chapters article.done').exists()).toBe(false)
    await click('.start')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, second, 7, .25, 'image')
    await click('.restart')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, first, 1, 0, '')
    await click('.chapters article:nth-child(2) .read-chapter')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, second, 1, 0, '')
    await click('.chapters article:nth-child(2) .thumb')
    await click('.start')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, second, 7, .25, 'image')
    await click('.restart')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, second, 1, 0, '')
    await click('.trail button')
    await click('.chapters article:last-child .thumb')
    expect(view.get('.notice').text()).toContain(missing.reason)
    expect(view.find('.start').exists()).toBe(false)
    await click('.trail button')
    expect(view.get('.section-header button').text()).toBe('章节')
  } finally {
    Reflect.deleteProperty(HTMLElement.prototype, 'scrollTo')
  }
})

it('搜索候选可组合、键盘选中，收藏确认后可固定，改换书库隔离收藏', async () => {
  await open()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const field = view.get<HTMLInputElement>('.searchbox input')
  field.element.focus()
  await field.setValue('月')
  await vi.advanceTimersByTimeAsync(160)
  await click('.candidate button:last-child')
  await field.setValue('山')
  await field.trigger('keydown', { key: 'Enter' })
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '山', [artist])
  expect(view.find('.tag-action').exists()).toBe(false)
  await click('[title="清除"]')
  field.element.focus()
  await field.setValue('月')
  await vi.advanceTimersByTimeAsync(160)
  await field.trigger('keydown', { key: 'ArrowDown' })
  await field.trigger('keydown', { key: 'Enter' })
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '', [artist])
  await click('.tag-action')
  expect(view.get('.tag-action').text()).toBe('确认收藏')
  await click('.tag-action')
  await click('.nav-main button:last-child')
  await click('[title="固定到左侧"]')
  expect(view.get('.pins button').text()).toBe('月')
  view.unmount()
  await open()
  await click('.pins button')
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '', [artist])
  view.unmount()
  vi.mocked(catalog).mockResolvedValue({ ...data, scope: 'other' })
  await open('remote:other')
  expect(view.find('.pins').exists()).toBe(false)
})

it('组合条件与固定标签在同类型译名冲突时附上原名', async () => {
  const tags = [tag, { ...tag, name: 'ocean' }]
  localStorage.setItem('ucm-shelf-favorites-' + data.scope, JSON.stringify(tags.map(tag => ({ tag, pinned: true }))))
  vi.mocked(suggest).mockResolvedValue(tags)
  await open()
  const labels = ['海（sea）', '海（ocean）']
  expect(view.findAll('.pins button').map(item => item.text())).toEqual(labels)
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const field = view.get<HTMLInputElement>('.searchbox input')
  field.element.focus()
  for (const tag of tags) {
    await field.setValue(tag.displayName)
    await vi.advanceTimersByTimeAsync(160)
    await click('.candidate button:last-child')
  }
  expect(view.findAll('.chosen button').map(item => item.text())).toEqual(labels)
  await field.trigger('keydown', { key: 'Enter' })
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '', tags)
})

it('离开书架后迟到的快捷阅读核验不再开册，即使已经切回书架', async () => {
  await open()
  let finish!: (card: Card) => void
  vi.mocked(detail).mockImplementationOnce(() => new Promise(done => { finish = done }))
  await click('.hover-read')
  await view.setProps({ active: false })
  await view.setProps({ active: true })
  finish(series)
  await flushPromises()
  expect(readBook).not.toHaveBeenCalled()
  await click('.hover-read')
  expect(readBook).toHaveBeenCalledOnce()
})

it('资料索引仅核验可见行，未知页数只显示下限；切换布局、配色、分类栏独立记忆', async () => {
  const seen: Element[] = []
  let visible!: (entries: { target: Element; isIntersecting: boolean }[]) => void
  vi.stubGlobal('IntersectionObserver', class {
    constructor(callback: typeof visible) { visible = callback }
    observe(item: Element) { seen.push(item) }
    unobserve() {}
    disconnect() {}
  })
  await open()
  await click('[title="资料索引"]')
  expect(detail).not.toHaveBeenCalled()
  visible([{ target: seen[0], isIntersecting: true }])
  await flushPromises()
  expect(detail).toHaveBeenCalledTimes(1)
  expect(detail).toHaveBeenLastCalledWith('local:source', 'epoch', series.cardId, 'index')
  expect(view.get('.item').text()).toContain('≥ 40 页')
  expect(view.get('.chips').text()).toBe('海')
  vi.mocked(detail).mockRejectedValueOnce('书库已切换，请返回书架。')
  visible([{ target: seen[1], isIntersecting: true }])
  await flushPromises()
  expect(view.emitted('changed')).toHaveLength(1)
  await click('[title="切换夜间模式"]')
  await click('[title="收起分类栏"]')
  view.unmount()
  await open()
  expect(view.find('[title="切换日间模式"]').exists()).toBe(true)
  expect(view.find('.index-list').exists()).toBe(true)
  expect(view.get('.rail').isVisible()).toBe(false)
})

it('旧详情和旧搜索的迟到应答不会覆盖当前页面，隐藏时不处理快捷键', async () => {
  await open()
  let resolve!: (value: Card) => void
  vi.mocked(detail).mockImplementationOnce(() => new Promise(done => { resolve = done }))
  await click('.open-card')
  await click('.detail-message button')
  await click('.tile:last-child .open-card')
  resolve(series)
  await flushPromises()
  expect(view.get('.detail h1').text()).toBe(single.title)
  await click('.trail button')
  const field = view.get<HTMLInputElement>('.searchbox input')
  let finish!: (value: Catalog) => void
  vi.mocked(catalog).mockImplementationOnce(() => new Promise(done => { finish = done }))
  field.element.focus()
  await field.setValue('旧结果')
  await field.trigger('keydown', { key: 'Enter' })
  field.element.focus()
  await field.setValue('新结果')
  await field.trigger('keydown', { key: 'Enter' })
  finish({ ...data, cards: [] })
  await flushPromises()
  expect(view.findAll('.tile')).toHaveLength(2)
  await view.setProps({ active: false })
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  await nextTick()
  expect(view.get('.heading-row h1').text()).toBe('搜索结果')
})

it('随便看看只抽取全库可读卡片，刷新和返回保留原分组、滚动位置与作品资料页', async () => {
  await open()
  await click('.folders button:last-child')
  const area = view.get('.scroll-area')
  area.element.scrollTop = 301
  await area.trigger('scroll')
  await view.setProps({ active: false })
  area.element.scrollTop = 0
  await view.setProps({ active: true })
  expect(area.element.scrollTop).toBe(301)
  await click('.nav-main button:nth-child(3)')
  expect(view.get('.detail h1').text()).toBe(series.title)
  await click('.section-header button:nth-child(2)')
  vi.mocked(catalog).mockResolvedValueOnce({ ...data })
  vi.mocked(detail).mockResolvedValueOnce({ ...series, title: '新系列名' })
  await view.vm.refresh()
  await flushPromises()
  expect(view.get('.detail h1').text()).toBe('新系列名')
  expect(view.get('.info').isVisible()).toBe(true)
  await click('.trail button')
  expect(view.get('.heading-row h1').text()).toBe('待整理')
  expect(area.element.scrollTop).toBe(301)
  expect(readBook).not.toHaveBeenCalled()
})

it('连接失败可以重连，库身份失效由主窗口切换来源', async () => {
  vi.mocked(catalog).mockRejectedValueOnce(new Error('电脑离线'))
  await open('remote:host:session')
  expect(view.get('[role=alert]').text()).toContain('电脑离线')
  await click('.blank .cta')
  expect(view.emitted('retry')).toHaveLength(1)
  vi.mocked(catalog).mockRejectedValueOnce(new Error('书库已切换，请返回书架。'))
  await click('[title="刷新书架"]')
  expect(view.emitted('changed')).toHaveLength(1)
})
