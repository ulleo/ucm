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
  view.get('.info').element.scrollTop = 120
  await view.get('.info').trigger('scroll')
  await click('.tags button')
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '', [tag])
  expect(view.findAll('.tile')).toHaveLength(2)
  await click('[title="返回上一层"]')
  expect(view.get('.section-header button:nth-child(2)').attributes('aria-pressed')).toBe('true')
  expect(view.get('.info').element.scrollTop).toBe(120)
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

it.each(['组词中', '刚上屏'])('输入法%s回车确认英文时保留搜索框和文字，再按回车才搜索', async phase => {
  await open()
  const field = view.get<HTMLInputElement>('.searchbox input')
  field.element.focus()
  await field.trigger('compositionstart')
  await field.setValue('moon')
  if (phase === '组词中') {
    expect(await press('Enter', { isComposing: true })).toBe(false)
    await field.trigger('compositionend')
  } else {
    await field.trigger('compositionend')
    expect(await press('Enter', { isComposing: false, keyCode: 229 })).toBe(false)
  }
  await press('Enter', { repeat: true })
  expect(document.activeElement).toBe(field.element)
  expect(field.element.value).toBe('moon')
  expect(catalog).toHaveBeenCalledOnce()
  expect(await press('Enter')).toBe(true)
  expect(catalog).toHaveBeenCalledTimes(2)
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', 'moon', [])
})

it('输入法确认按键不会误选书架已高亮的候选标签', async () => {
  await open()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const field = view.get<HTMLInputElement>('.searchbox input')
  field.element.focus()
  await field.setValue('moon')
  await vi.advanceTimersByTimeAsync(160)
  await press('ArrowDown')
  expect(await press('Enter', { keyCode: 229 })).toBe(false)
  expect(catalog).toHaveBeenCalledOnce()
  expect(document.activeElement).toBe(field.element)
  await press('Enter')
  expect(catalog).toHaveBeenLastCalledWith('local:source', 'epoch', '', [artist])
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

it.each(['same', 'epoch', 'scope'])('快捷阅读等候期间同步刷新书架 %s', async change => {
  await open()
  let finish!: (card: Card) => void
  vi.mocked(detail).mockImplementationOnce(() => new Promise(done => { finish = done }))
  await click('.hover-read')
  const next = { ...data, cards: [...data.cards] }
  if (change === 'epoch') next.epoch = 'next epoch'
  if (change === 'scope') next.scope = 'other workspace'
  vi.mocked(catalog).mockResolvedValueOnce(next)
  await view.vm.refresh()
  finish(series)
  await flushPromises()
  expect(readBook).toHaveBeenCalledTimes(change === 'same' ? 1 : 0)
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
  await nextTick()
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

async function press(key: string, init: KeyboardEventInit = {}) {
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init })
  document.activeElement!.dispatchEvent(event)
  await flushPromises()
  return event.defaultPrevented
}

async function mouse(button: number, buttons = 0) {
  for (const type of ['mousedown', 'mouseup', 'auxclick']) {
    const event = new MouseEvent(type, { button, buttons: type === 'mousedown' ? buttons : 0, bubbles: true, cancelable: true })
    document.body.dispatchEvent(event)
    if (button === 3 || button === 4) expect(event.defaultPrevented).toBe(true)
    await flushPromises()
  }
}

it.each(['Escape', 'Backspace'])('按布局移动书架焦点，方向键切换分类栏，回车选章、空格读，按 %s 逐层恢复原项', async key => {
  await open()
  view.get<HTMLElement>('.wall').element.style.gridTemplateColumns = '170px 170px'
  const covers = view.findAll('.open-card')
  expect(await press('ArrowDown')).toBe(true)
  expect(document.activeElement).toBe(covers[0].element)
  await press('ArrowLeft')
  expect(document.activeElement).toBe(view.get('.nav-main button').element)
  await press('ArrowDown')
  expect(document.activeElement).toBe(view.get('.nav-main button:nth-child(2)').element)
  await press('ArrowRight')
  await press('ArrowRight')
  expect(document.activeElement).toBe(covers[1].element)
  await press('ArrowLeft')
  expect(await press(' ')).toBe(true)
  expect(readBook).toHaveBeenCalledWith('local:source', data, series, first, 1, 0, '')
  await press('Enter')
  await press('Enter', { repeat: true })
  expect(readBook).toHaveBeenCalledTimes(1)
  await press('Home')
  await press('ArrowDown')
  const thumb = view.get('.chapters article:nth-child(2) .thumb').element
  expect(document.activeElement).toBe(thumb)
  await press('Enter')
  expect(view.get('.detail h1').text()).toContain(second.title)
  await press(key)
  expect(document.activeElement).toBe(thumb)
  await press(key, { repeat: true })
  expect(document.activeElement).toBe(thumb)
  await press(key)
  expect(document.activeElement).toBe(covers[0].element)
})

it('键盘选章后多次后退和前进，仍可从章节详情回到原章继续移动', async () => {
  await open()
  await press('Home')
  await press('Enter')
  view.get<HTMLElement>('.chapters').element.style.gridTemplateColumns = '230px 230px'
  const thumbs = view.findAll('.thumb')
  await press('Home')
  await press('ArrowRight')
  await press('Enter')
  await press('[', { metaKey: true })
  expect(document.activeElement).toBe(thumbs[1].element)
  await press(']', { metaKey: true })
  expect(document.activeElement).toBe(view.get('.actions .start').element)
  await press('Escape')
  expect(document.activeElement).toBe(thumbs[1].element)
  await press('ArrowLeft')
  expect(document.activeElement).toBe(thumbs[0].element)
  await mouse(4)
  await press('Backspace')
  expect(document.activeElement).toBe(thumbs[1].element)
  await click('.thumb')
  await mouse(3)
  expect(document.activeElement).not.toBe(thumbs[0].element)
})

it('从书目快捷搜索，取消或离开结果后都能从原来的作品继续', async () => {
  await open()
  await press('End')
  const last = () => view.get('.tile:last-child .open-card').element
  expect(document.activeElement).toBe(last())
  await press('/')
  await press('Escape')
  expect(document.activeElement).toBe(last())
  await press('k', { ctrlKey: true })
  await view.get('.searchbox input').setValue('合成甲')
  vi.mocked(catalog).mockResolvedValueOnce({ ...data, cards: [series] })
  await press('Enter')
  expect(view.findAll('.tile')).toHaveLength(1)
  await press('Backspace')
  expect(view.findAll('.tile')).toHaveLength(2)
  expect(document.activeElement).toBe(last())
  await press('ArrowUp')
  expect(document.activeElement).toBe(view.get('.open-card').element)
})

it('退格在搜索框里只编辑，离开输入框后先关弹窗再逐层返回', async () => {
  await open()
  await click('.folders button')
  await click('[title="搜索分组"]')
  expect(await press('Backspace')).toBe(false)
  expect(document.activeElement).toBe(view.get('.rail-title input').element)
  await press('Escape')
  await click('.open-card')
  await click('.byline button')
  await press('/')
  expect(view.get('.chosen button').text()).toBe('月')
  expect(await press('Backspace')).toBe(false)
  expect(view.find('.chosen button').exists()).toBe(false)
  expect(document.activeElement).toBe(view.get('.searchbox input').element)
  await press('Escape')
  await click('.nav-main button:last-child')
  expect(await press('Backspace')).toBe(true)
  expect(view.find('[role=dialog]').exists()).toBe(false)
  expect(await press('Backspace', { isComposing: true })).toBe(false)
  expect(await press('Backspace', { metaKey: true })).toBe(false)
  expect(view.get('.heading-row h1').text()).toBe('搜索结果')
  expect(await press('Backspace')).toBe(true)
  expect(view.get('.detail h1').text()).toBe(series.title)
})

it('键盘进入系列可续读、从头阅读、切换页签，进出章节后能向上回到阅读按钮', async () => {
  const scrollTo = vi.fn()
  Object.defineProperty(HTMLElement.prototype, 'scrollTo', { configurable: true, value: scrollTo })
  try {
    recordPage({ scope: data.scope, bookId: second.bookId, pathId: second.pathId, scan: 1 }, 7, 20, .25, false, false, 'image')
    await open()
    await press('Home')
    await press('Enter')
    expect(document.activeElement).toBe(view.get('.start').element)
    await press('Enter')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, second, 7, .25, 'image')
    await press('ArrowRight')
    expect(document.activeElement).toBe(view.get('.restart').element)
    await press(' ')
    expect(readBook).toHaveBeenLastCalledWith('local:source', data, series, first, 1, 0, '')
    await press('ArrowDown')
    const tabs = view.findAll('.section-header > button')
    expect(document.activeElement).toBe(tabs[0].element)
    await press('ArrowRight')
    expect(document.activeElement).toBe(tabs[1].element)
    expect(view.get('.info').isVisible()).toBe(true)
    await press('ArrowLeft')
    expect(view.get('.chapters').isVisible()).toBe(true)
    await press('ArrowDown')
    const thumb = view.get('.chapters article:nth-child(2) .thumb').element
    expect(document.activeElement).toBe(thumb)
    await press('Enter')
    expect(document.activeElement).toBe(view.get('.start').element)
    await press('ArrowRight')
    expect(document.activeElement).toBe(view.get('.restart').element)
    await press('Escape')
    expect(document.activeElement).toBe(thumb)
    await press('Home')
    await press('ArrowUp')
    expect(document.activeElement).toBe(view.get('.section-header > button').element)
    await press('ArrowUp')
    expect(document.activeElement).toBe(view.get('.start').element)
    expect(readBook).toHaveBeenCalledTimes(2)
  } finally {
    Reflect.deleteProperty(HTMLElement.prototype, 'scrollTo')
  }
})

it('未入库系列直接聚焦章节页签，切换到作品资料不触发阅读', async () => {
  vi.mocked(detail).mockResolvedValue({ ...series, members: [missing] })
  await open()
  await press('Home')
  await press('Enter')
  expect(document.activeElement).toBe(view.get('.section-header > button').element)
  await press('ArrowRight')
  await press('Enter')
  expect(view.get('.info').isVisible()).toBe(true)
  expect(readBook).not.toHaveBeenCalled()
})

it('前进后退按浏览顺序穿过分类、搜索、详情和选章，重选分支丢弃旧前进记录', async () => {
  await open('remote:test')
  await click('.folders button')
  await press('/')
  const field = view.get<HTMLInputElement>('.searchbox input')
  await field.setValue('合成')
  await press('Enter')
  await click('.open-card')
  await click('.chapters article:nth-child(2) .thumb')
  await mouse(3)
  expect(view.get('.chapters').isVisible()).toBe(true)
  await mouse(1, 4)
  expect(view.get('.chapters').isVisible()).toBe(true)
  await mouse(1, 16)
  expect(view.get('.detail h1').text()).toContain(second.title)
  await mouse(1, 8)
  await press('ArrowLeft', { altKey: true })
  expect(view.get('.heading-row h1').text()).toBe('搜索结果')
  await mouse(3)
  expect(view.get('.heading-row h1').text()).toBe('第一组')
  await press('BrowserBack')
  expect(view.get('.heading-row h1').text()).toBe('最近更新')
  await press('BrowserForward')
  await press(']', { metaKey: true })
  expect(field.element.value).toBe('合成')
  await mouse(4)
  expect(view.get('.detail h1').text()).toBe(series.title)
  await mouse(3)
  await click('.tile:last-child .open-card')
  await mouse(4)
  expect(view.get('.detail h1').text()).toBe(single.title)
  expect(readBook).not.toHaveBeenCalled()
})

it('按实际列数跨行，末行不足时停在末项，切到资料索引按排序选书', async () => {
  const extra = Array.from({ length: 3 }, (_, i) => ({ ...series, cardId: 'extra:' + i, title: 'A' + i }))
  const cards = [series, single, ...extra]
  vi.mocked(catalog).mockResolvedValue({ ...data, cards })
  vi.mocked(detail).mockImplementation(async (_key, _epoch, id) => cards.find(card => card.cardId === id)!)
  await open()
  const grid = view.get<HTMLElement>('.wall').element
  grid.style.gridTemplateColumns = '160px 160px 160px'
  const covers = view.findAll('.open-card')
  await press('Home')
  await press('ArrowRight')
  await press('ArrowRight')
  await press('ArrowDown', { repeat: true })
  expect(document.activeElement).toBe(covers[4].element)
  grid.style.gridTemplateColumns = '245px 245px'
  await press('ArrowUp')
  expect(document.activeElement).toBe(covers[2].element)
  await click('[title="资料索引"]')
  await click('.headings button')
  const titles = view.findAll('.index-title')
  await press('Home')
  await press('ArrowDown')
  expect(document.activeElement).toBe(titles[1].element)
  await press('Enter')
  expect(view.get('.detail h1').text()).toBe(titles[1].attributes('title'))
})

it('输入、候选、滑块、弹窗和整理界面不触发书架操作，鼠标侧键优先关闭浮层', async () => {
  await open()
  const slider = view.get<HTMLInputElement>('[type=range]').element
  slider.focus()
  expect(await press('ArrowRight')).toBe(false)
  expect(document.activeElement).toBe(slider)
  slider.blur()
  expect(await press('ArrowDown', { isComposing: true })).toBe(false)
  expect(await press('ArrowDown', { shiftKey: true })).toBe(false)
  await click('.folders button')
  await press('k', { metaKey: true })
  const field = view.get<HTMLInputElement>('.searchbox input').element
  expect(document.activeElement).toBe(field)
  await press('ArrowDown')
  expect(document.activeElement).toBe(field)
  expect(await press('ArrowLeft', { altKey: true })).toBe(false)
  await mouse(3)
  expect(document.activeElement).not.toBe(field)
  await click('.nav-main button:last-child')
  expect(await press('ArrowDown')).toBe(false)
  await mouse(3)
  expect(view.find('[role=dialog]').exists()).toBe(false)
  expect(view.get('.heading-row h1').text()).toBe('第一组')
  await view.setProps({ active: false })
  expect(await press('ArrowRight')).toBe(false)
  const event = new MouseEvent('mousedown', { button: 3, cancelable: true })
  window.dispatchEvent(event)
  await nextTick()
  expect(event.defaultPrevented).toBe(false)
  expect(view.get('.heading-row h1').text()).toBe('第一组')
  expect(readBook).not.toHaveBeenCalled()
})

it('连续后退时不会把搜索的加载占位当作原位置，前进后仍可清空搜索回到原分组', async () => {
  await open()
  await click('.folders button')
  const field = view.get<HTMLInputElement>('.searchbox input')
  async function search(text: string) {
    field.element.focus()
    await field.setValue(text)
    await press('Enter')
  }
  await search('甲')
  const area = view.get('.scroll-area')
  area.element.scrollTop = 672
  await search('乙')
  let finish!: (catalog: Catalog) => void
  vi.mocked(catalog).mockImplementationOnce(() => new Promise(done => { finish = done }))
  await mouse(3)
  area.element.scrollTop = 0
  await area.trigger('scroll')
  await mouse(3)
  finish({ ...data, cards: [] })
  await mouse(4)
  expect(field.element.value).toBe('甲')
  expect(area.element.scrollTop).toBe(672)
  await mouse(4)
  expect(field.element.value).toBe('乙')
  await click('[title="清除"]')
  expect(view.get('.heading-row h1').text()).toBe('第一组')
})
