import { mount } from '@vue/test-utils'
import { expect, test } from 'vitest'
import ListPager from './ListPager.vue'
import { orderedItems } from './listView'

test('自然排序对相同值稳定，空值始终置后，保留提交原序', () => {
  const rows = ['图10', '', '图2', '图2', null].map((name, id) => ({ name, id }))
  const sort = (descending: boolean) => orderedItems(rows, { key: 'name', descending }, item => item.name).map(item => item.id)
  expect(sort(false)).toEqual([2, 3, 0, 1, 4])
  expect(sort(true)).toEqual([0, 2, 3, 1, 4])
  expect(rows.map(row => row.id)).toEqual([0, 1, 2, 3, 4])
})

test('跳页只接收整数，越界时跳到首尾，禁用时回车无效', async () => {
  const pager = mount(ListPager, { props: { page: 3, pages: 10 } })
  const input = pager.get('input')
  for (const text of ['1.5', '1e1', '', '0', '200']) {
    await input.setValue(text)
    await input.trigger('keydown.enter')
  }
  await pager.setProps({ disabled: true })
  await input.setValue('8')
  await input.trigger('keydown.enter')
  expect(pager.emitted('change')).toEqual([[1], [10]])
})
