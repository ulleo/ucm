import { computed, ref, watch, type ComputedRef, type Ref, type WatchSource } from 'vue'

export const listPageSize = 25
export type ListOrder = { key: string, descending: boolean }
type Value = string | number | boolean | null | undefined
const natural = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' })

// Sort only the view. Equal values retain their input order, empty values stay last.
export function orderedItems<T>(items: readonly T[], order: ListOrder, value: (item: T, key: string) => Value): T[] {
  if (!order.key) return items.slice()
  return items.map(item => ({ item, field: value(item, order.key) })).sort(({ field: a }, { field: b }) => {
    const blankA = a == null || a === ''
    const blankB = b == null || b === ''
    if (blankA || blankB) return Number(blankA) - Number(blankB)
    const direction = order.descending ? -1 : 1
    if (typeof a === 'number' && typeof b === 'number') return direction * (a - b)
    if (typeof a === 'number') return -direction
    if (typeof b === 'number') return direction
    return direction * natural.compare(String(a), String(b))
  }).map(row => row.item)
}

export function useListPage<T>(items: ComputedRef<readonly T[]>, order: Ref<ListOrder>, filter?: WatchSource) {
  const page = ref(1)
  const pages = computed(() => Math.max(1, Math.ceil(items.value.length / listPageSize)))
  const list = ref<HTMLElement>()
  const resetOn = filter ? [order, filter] : [order]
  watch(resetOn, () => { page.value = 1 })
  watch([page, ...resetOn], () => { if (list.value) list.value.scrollTop = 0 })
  watch(pages, count => { page.value = Math.min(page.value, count) })
  const visible = computed(() => items.value.slice((page.value - 1) * listPageSize, page.value * listPageSize))
  return { page, pages, visible, list }
}
