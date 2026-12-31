import { shelfStorage } from '../test/shelfStorage'
import { afterEach, vi, beforeEach, expect, it } from 'vitest'
import { effectScope } from 'vue'
import type { Card, Member } from './api'
import { recordPage, scanned, useHistory } from './history'

const members = Array.from({ length: 10 }, (_, i) => ({
  bookId: 'gid' + i, pathId: 'p' + i, title: '作品' + i, chapter: String(i + 1),
  readable: true, special: false, status: 'packed', reason: '',
}))
const card: Card = { cardId: 'series', seriesId: '1', members, title: '合成系列', groupIds: [], cover: 'gid0' }
const scope = '本机测试'
function plan(books: Member[] = members, library = scope) {
  const owner = effectScope()
  const state = owner.run(() => useHistory(() => library)({ ...card, members: books }))!
  owner.stop()
  return state
}
const read = (i: number, page = 10, total = 10) =>
  recordPage({scope, bookId: members[i].bookId, pathId: members[i].pathId, scan: 5}, page, total)
beforeEach(shelfStorage)
afterEach(() => { vi.unstubAllGlobals() })

it('系列按章平均，已读末章不会补齐跳过的章，新增章恢复进度', () => {
  expect(plan().action).toBe('开始阅读')
  read(0, 20, 20); read(1); read(2); read(3, 3, 6)
  expect(plan().progress).toBe(.35)
  expect(plan().resume).toMatchObject({ member: members[3], page: 3 })
  read(9)
  expect(plan().progress).toBe(.45)
  expect(plan().resume).toMatchObject({ member: members[0], page: 1 })
  for (let i = 3; i <= 9; i++) read(i)
  expect(plan().complete).toBe(true)
  expect(plan([...members, { ...members[0], bookId: 'new' }]).complete).toBe(false)
})
it('首个可读章节、等待更新、跨系列共用和登记隔离', () => {
  read(1)
  const hidden = { ...members[2], readable: false }
  expect(plan([members[1], hidden]).action).toBe('等待更新')
  expect(plan([members[1], hidden, members[4]]).resume?.member).toEqual(members[4])
  expect(plan([members[1]]).complete).toBe(true)
  expect(plan([{ ...members[1], pathId: '重打到其他位置' }]).updated).toBe(0)
  expect(plan([{ ...members[1], bookId: '另一册' }]).updated).toBe(0)
  expect(plan([members[1]], '另一台主机').updated).toBe(0)
})
it('只读或目标待确认的登记包暂不可读，只有全未入库时才标为未入库', () => {
  const packed = { ...members[0], readable: false, pathId: '' }
  const pending = { ...members[1], readable: false, status: 'organized' }
  expect(plan([packed, pending])).toMatchObject({ position: '暂不可读', resume: null, unpacked: false })
  expect(plan([pending])).toMatchObject({ position: '未入库', resume: null, unpacked: true })
})
it('条漫末图未到底可恢复图内位置，同屏下方的章不覆盖已有更远位置', () => {
  read(1, 5)
  recordPage({scope, bookId:'gid1', pathId:'p1', scan:5}, 1, 10, 0, false, true)
  recordPage({scope, bookId:'gid0', pathId:'p0', scan:5}, 10, 10, .63, false, false, 'imageA')
  expect(plan([members[1]]).progress).toBe(.5)
  expect(plan([members[0]]).complete).toBe(false)
  expect(plan().resume).toMatchObject({ page: 10, offset: .63, member: members[0], imageId: 'imageA' })
})
it('完整书目仅清理早于消失证据的登记，回翻覆盖位置', () => {
  read(0); read(0, 4)
  expect(plan([members[0]]).progress).toBe(.4)
  scanned(scope, 5, [{ pathId: 'p0', scan: 5 }])
  expect(plan().updated).toBeGreaterThan(0)
  const owner = effectScope()
  const history = owner.run(() => useHistory(() => scope))!
  expect(history(card).updated).toBeGreaterThan(0)
  scanned(scope, 6, [{ pathId: 'p0', scan: 6 }])
  expect(history(card).updated).toBe(0)
  owner.stop()
  expect(plan().updated).toBe(0)
})

it('跳回读完首章时，整套已读完的从头阅读仍从第一章开始', () => {
  read(1)
  read(0)
  const state = plan(members.slice(0, 2))
  expect(state.action).toBe('从头阅读')
  expect(state.resume?.member).toEqual(members[0])
})
