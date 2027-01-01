import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { expect, it, onTestFinished, vi } from 'vitest'
import type { Card } from './api'
import { readingPlan } from './history'
import ShelfDetail from './ShelfDetail.vue'

vi.mock('@wailsio/runtime', () => ({ Call: {}, Events: { On: () => () => {} } }))

const members = Array.from({ length: 4 }, (_, i) => ({
  bookId: 'book' + i, pathId: 'p' + i, title: '合成章节' + i, chapter: String(i + 1),
  readable: i < 3, special: false, status: i < 3 ? 'packed' : 'organized', reason: '',
}))
const card: Card = { cardId: 'series', seriesId: '1', members, title: '合成系列', groupIds: [], cover: 'book0' }
const visits = new Map([['p1/book1', { page: 7, total: 20, offset: .5, imageId: 'image', order: 2, completed: false, scan: 1 }]])

function open(showInfo = false, scrollTop = 0) {
  const view = mount(ShelfDetail, { attachTo: document.body, props: {
    sourceKey: 'local:test', epoch: 'epoch', card, chapter: '', showInfo, scrollTop,
    history: book => readingPlan(book, visits),
  } })
  onTestFinished(() => view.unmount())
  view.get<HTMLElement>('.chapters').element.style.gridTemplateColumns = '220px 220px'
  return view
}

it('详情背景只绘制已加载的主封面，换章清空，加载失败或章节移除时不残留旧图', async () => {
  const drawImage = vi.fn()
  const context = vi.spyOn(HTMLCanvasElement.prototype, 'getContext')
    .mockReturnValue({ drawImage } as unknown as CanvasRenderingContext2D)
  onTestFinished(() => context.mockRestore())
  const view = open()
  const jacket = view.get('.jacket img')
  const backdrop = view.get<HTMLCanvasElement>('canvas').element
  Object.defineProperties(jacket.element, { naturalWidth: { value: 240 }, naturalHeight: { value: 360 } })
  await view.get('.thumb img').trigger('load')
  expect(drawImage).not.toHaveBeenCalled()
  await jacket.trigger('load')
  expect(drawImage).toHaveBeenCalledWith(jacket.element, 0, 0)
  expect([backdrop.width, backdrop.height]).toEqual([240, 360])

  await view.setProps({ chapter: 'book2' })
  expect(view.get('canvas').element).not.toBe(backdrop)
  await jacket.trigger('load')
  expect(drawImage).toHaveBeenCalledTimes(1)
  const chapter = view.get('.jacket img')
  expect(chapter.attributes('src')).toContain('cover=book2')
  await chapter.trigger('load')
  expect(drawImage).toHaveBeenLastCalledWith(chapter.element, 0, 0)

  await view.setProps({ chapter: 'book3' })
  await view.get('.jacket img').trigger('error')
  expect(drawImage).toHaveBeenCalledTimes(2)
  expect(view.find('.jacket img').exists()).toBe(false)
  await view.setProps({ chapter: 'removed' })
  expect(view.find('canvas').exists()).toBe(false)

  await view.setProps({ chapter: '', card: { ...card, seriesId: '', cover: 'book1', members: [members[1]] } })
  const single = view.get('.jacket img')
  expect(view.findAll('img')).toHaveLength(1)
  await single.trigger('load')
  expect(drawImage).toHaveBeenLastCalledWith(single.element, 0, 0)
})

it('方向键从续读章开始按网格选章，空格从首页阅读，回车查看详情后返回原章', async () => {
  const view = open()
  const key = view.vm.handleKey
  const thumbs = view.findAll('.thumb')
  expect(key('Enter')).toBe(true)
  expect(view.emitted('read')).toEqual([[card, members[1], 7, .5, 'image']])
  key('ArrowDown')
  expect(document.activeElement).toBe(thumbs[1].element)
  key('ArrowLeft')
  key('ArrowDown')
  expect(document.activeElement).toBe(thumbs[2].element)
  key(' ')
  expect(view.emitted('read')?.at(-1)).toEqual([card, members[2], 1])
  key('Enter')
  expect(view.emitted('chapter')).toEqual([['book2']])
  await view.setProps({ chapter: 'book2' })
  key(' ')
  expect(view.emitted('read')).toHaveLength(3)
  await view.setProps({ chapter: '' })
  await nextTick()
  expect(document.activeElement).toBe(thumbs[2].element)
})

it('不可读章节可查详情且不会误开其他章，普通按钮保留原生快捷键', async () => {
  const view = open()
  const key = view.vm.handleKey
  view.get<HTMLButtonElement>('.trail button').element.focus()
  expect(key('Enter')).toBe(false)
  expect(key(' ')).toBe(false)
  key('End')
  key(' ')
  key('Enter')
  expect(view.emitted('chapter')).toEqual([['book3']])
  await view.setProps({ chapter: 'book3' })
  key('Enter')
  key(' ')
  expect(view.emitted('read')).toBeUndefined()
})

it('用鼠标查看章节后返回时不主动聚焦缩略图', async () => {
  const view = open()
  await view.get('.thumb').trigger('click')
  await view.setProps({ chapter: 'book0' })
  await view.setProps({ chapter: '' })
  await nextTick()
  expect(document.activeElement).toBe(document.body)
})

it('搜索返回作品资料时方向键滚动资料，切回章节后才恢复列表位置', async () => {
  const view = open(true, 360)
  const panel = view.get('.info').element
  Object.defineProperty(panel, 'scrollHeight', { value: 500 })
  view.vm.handleKey('ArrowDown')
  expect(panel.scrollTop).toBeGreaterThan(0)
  view.vm.handleKey('ArrowUp')
  expect(panel.scrollTop).toBe(0)
  const grid = view.get('.chapters')
  expect(grid.element.scrollTop).toBe(0)
  await view.setProps({ showInfo: false })
  await nextTick()
  expect(grid.element.scrollTop).toBe(360)
  grid.element.scrollTop = 0
  await grid.trigger('scroll')
  expect(view.emitted('update:scrollTop')).toEqual([[0]])
})
