import { reactive, ref, watch } from 'vue'
import type { Tag } from './api'
import { tagKey } from './display'

function stored(key: string) {
  try {
    return JSON.parse(localStorage.getItem('ucm-shelf-' + key) || 'null')
  } catch {
    return null
  }
}

function save(key: string, value: unknown) {
  try {
    localStorage.setItem('ucm-shelf-' + key, JSON.stringify(value))
  } catch { /* Keep the session value if storage is unavailable. */ }
}

export function useShelfPreferences() {
  const value = stored('display')
  const prefs = reactive({
    list: value?.list === true,
    dark: value?.dark === true,
    collapsed: value?.collapsed === true,
    width: Number.isInteger(value?.width) && value.width >= 110 && value.width <= 230 ? Number(value.width) : 160,
  })
  watch(prefs, () => save('display', prefs))
  return prefs
}

interface Favorite { tag: Tag; pinned: boolean }

export function useFavorites(scope: () => string) {
  const favorites = ref<Favorite[]>([])
  const confirming = ref('')
  const key = () => 'favorites-' + scope()
  watch(scope, () => {
    confirming.value = ''
    const items = scope() && stored(key())
    favorites.value = Array.isArray(items) ? items.filter(item => {
      const tag = item?.tag
      return typeof tag?.namespace === 'string' && typeof tag.name === 'string' && typeof tag.displayName === 'string'
    }) : []
  }, { immediate: true, flush: 'sync' })

  function index(tag: Tag) {
    return favorites.value.findIndex(item => tagKey(item.tag) === tagKey(tag))
  }

  function toggle(tag: Tag) {
    if (confirming.value !== tagKey(tag)) {
      confirming.value = tagKey(tag)
      return
    }
    confirming.value = ''
    const i = index(tag)
    if (i >= 0) favorites.value.splice(i, 1)
    else favorites.value.push({ tag, pinned: false })
    save(key(), favorites.value)
  }

  function move(index: number, delta: number) {
    const [item] = favorites.value.splice(index, 1)
    favorites.value.splice(index + delta, 0, item)
    save(key(), favorites.value)
  }

  function pin(item: Favorite) {
    item.pinned = !item.pinned
    save(key(), favorites.value)
  }

  return { favorites, confirming, index, toggle, move, pin }
}
