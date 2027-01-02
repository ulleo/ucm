<script setup lang="ts">
import { computed, markRaw, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { catalog, detail, readBook, type Catalog, type Card, type Member, type Tag } from './api'
import { useHistory } from './history'
import { useShelfNavigation } from './shelfNavigation'
import { focusItem } from './focus'
import { labeledTags, tagKey, tagLabel, tagMatches, tagType } from './display'
import { useFavorites, type useShelfPreferences } from './preferences'
import DesktopToolbar from '../DesktopToolbar.vue'
import Icon from './ShelfIcon.vue'
import ShelfSearch from './ShelfSearch.vue'
import ShelfCards from './ShelfCards.vue'
import ShelfDetail from './ShelfDetail.vue'
import ShelfHelp from './ShelfHelp.vue'

const props = defineProps<{ sourceKey: string; active: boolean; prefs: ReturnType<typeof useShelfPreferences> }>()
const emit = defineEmits<{ connect: []; organize: []; retry: []; changed: [] }>()
const remote = props.sourceKey.startsWith('remote:')
const data = shallowRef<Catalog>()
const scope = () => data.value?.scope || ''
const history = useHistory(scope)
const { favorites, confirming, index, move, pin, toggle } = useFavorites(scope)
const prefs = props.prefs
const showFavorites = ref(false)
const showHelp = ref(false)
const busy = ref(false)
const problem = ref('')
const notice = ref('')
const shelf = ref<HTMLElement>()
const search = ref<InstanceType<typeof ShelfSearch>>()
const area = ref<HTMLElement>()
const groupSearch = ref<HTMLInputElement>()
const narrow = ref(window.innerWidth < 840)
const drawer = ref(false)
const sideOpen = computed(() => narrow.value ? drawer.value : !prefs.collapsed)
const filtering = ref(false)
const filter = ref('')
const rail = ref<HTMLElement>()
const cardView = ref<InstanceType<typeof ShelfCards>>()
const detailView = ref<InstanceType<typeof ShelfDetail>>()
let focusOnOpen = false
let openRequest = 0
let disposed = false
let refreshId = 0
let timer: ReturnType<typeof setTimeout>

const { location: route, current, selected, category, searching, categoryView, apply, show, showChapter, travel, back } =
  useShelfNavigation(location => {
    dismiss()
    focusOnOpen = false
    openRequest++
    if (location.selected || !area.value || !cardView.value) return
    location.page.at = area.value.scrollTop
    const active = document.activeElement
    location.page.focus = ''
    if (active instanceof HTMLElement && area.value.contains(active)) {
      location.page.focus = active.closest('article')?.dataset.id || ''
      active.blur()
    }
  })
const failure = computed(() => problem.value || current.value.error)
const recent = computed(() => !searching.value && category.value === 'recent')
const cards = computed(() => data.value?.cards || [])
const groups = computed(() => (data.value?.groups || []).filter(g => g.groupId !== 'pending'))
const group = computed(() => groups.value.find(g => g.groupId === category.value))
const title = computed(() => searching.value ? '搜索结果' : recent.value ? '最近阅读' : group.value?.name || '最近更新')
const activeTag = computed(() => searching.value
  ? (!current.value.query && current.value.tags.length === 1 ? current.value.tags[0] : undefined)
  : group.value?.tag)
const groupText = computed(() => filter.value.trim().toLowerCase())
const visibleGroups = computed(() => groups.value.filter(g =>
  g.name.toLowerCase().includes(groupText.value) || g.tag && tagMatches(g.tag, groupText.value)))
const pinned = computed(() => labeledTags(favorites.value.filter(f => f.pinned).map(f => f.tag))
  .filter(({ tag }) => tagMatches(tag, groupText.value)))
const counts = computed(() => {
  const byGroup = new Map<string, number>()
  for (const card of cards.value) {
    for (const id of card.groupIds) byGroup.set(id, (byGroup.get(id) || 0) + 1)
  }
  return byGroup
})
const visits = computed(() => cards.value.map(card => ({ card, when: history(card).updated }))
  .filter(row => row.when).sort((a, b) => b.when - a.when).map(row => row.card))
const choices = computed(() => cards.value.filter(card => card.members.some(m => m.readable)))
const shown = computed(() => {
  if (searching.value) return current.value.result || []
  if (recent.value) return visits.value
  if (group.value) return cards.value.filter(card => card.groupIds.includes(category.value))
  return cards.value
})

function message(error: unknown) {
  const text = error instanceof Error ? error.message : String(error)
  if (text.includes('书库已切换') && !disposed) {
    openRequest++
    emit('changed')
  }
  return text
}
function notify(error: unknown) {
  if (disposed) return
  notice.value = message(error)
  clearTimeout(timer)
  timer = setTimeout(() => { notice.value = '' }, 4000)
}

async function refresh() {
  const id = ++refreshId
  busy.value = true
  problem.value = ''
  try {
    const next = await catalog(props.sourceKey, data.value?.epoch)
    if (disposed || id !== refreshId) return
    if (data.value && next.scope !== data.value.scope) {
      openRequest++
      emit('changed')
      return
    }
    data.value = next
  } catch (error) {
    if (!disposed && id === refreshId) problem.value = message(error)
  } finally {
    if (!disposed && id === refreshId) busy.value = false
  }
}

// Search results belong to their own page. A narrower search must never
// replace the complete catalog used by groups, random picks or history.
watch([data, current], async ([library, target], _, onCleanup) => {
  if (!library) return
  if (!group.value && target.category !== 'recent') target.category = 'latest'
  if (!searching.value) return
  let cancelled = false
  onCleanup(() => { cancelled = true })
  target.error = ''
  try {
    const result = await catalog(props.sourceKey, library.epoch, target.query, target.tags)
    if (!cancelled) target.result = markRaw(result.cards)
  } catch (error) {
    if (!cancelled) target.error = message(error)
  }
})

watch([data, selected], async ([library, item], _, onCleanup) => {
  if (!library || !item) return
  let cancelled = false
  onCleanup(() => { cancelled = true })
  item.error = ''
  try {
    const result = await detail(props.sourceKey, library.epoch, item.id)
    if (!cancelled) item.book = markRaw(result)
  } catch (error) {
    if (!cancelled) item.error = message(error)
  }
})

async function read(card: Card, member?: Member, page = 1, offset = 0, imageId = '') {
  const library = data.value
  if (!library || !props.active) return
  const request = ++openRequest
  try {
    if (!member) {
      // A catalog only advertises registration. Recheck before choosing the
      // first readable chapter or jumping over an unavailable one.
      card = await detail(props.sourceKey, library.epoch, card.cardId, 'counts')
      if (disposed || request !== openRequest || library.scope !== data.value?.scope || library.epoch !== data.value.epoch) return
      const next = history(card).resume
      if (!next) {
        notify(card.members.find(m => m.reason)?.reason || '等待更新')
        return
      }
      member = next.member
      page = next.page
      offset = next.offset
      imageId = next.imageId
    }
    await readBook(props.sourceKey, library, card, member, page, offset, imageId)
  } catch (error) {
    if (request === openRequest) notify(error)
  }
}

function dismiss() {
  showHelp.value = false
  showFavorites.value = false
  drawer.value = false
  confirming.value = ''
  search.value?.dismiss()
}

function findTag(tag: Tag) {
  apply('', [tag])
}

function toggleFilter() {
  filtering.value = !filtering.value
  filter.value = ''
  nextTick(() => groupSearch.value?.focus())
}

function more() {
  const el = area.value
  if (!props.active || !el?.clientHeight || selected.value) return
  if (el.scrollHeight - el.scrollTop < el.clientHeight + 600 && current.value.limit < shown.value.length) {
    current.value.limit += 72
  }
}

function scrolled() {
  if (area.value && cardView.value && props.active && !selected.value) current.value.at = area.value.scrollTop
  more()
}

function resize() {
  narrow.value = window.innerWidth < 840
  if (!narrow.value) drawer.value = false
  nextTick(more)
}

async function focusSidebar() {
  if (narrow.value) drawer.value = true
  if (!sideOpen.value) return
  current.value.focus = document.activeElement?.closest('article')?.dataset.id || ''
  await nextTick()
  const button = rail.value?.querySelector<HTMLElement>('button.selected') || rail.value?.querySelector<HTMLElement>('button')
  if (button) focusItem(button)
}

function sidebarKey(key: string) {
  const buttons = Array.from(rail.value!.querySelectorAll<HTMLButtonElement>('button:enabled'))
  const index = buttons.findIndex(button => button === document.activeElement)
  if (key === 'ArrowRight') {
    drawer.value = false
    nextTick(() => {
      if (current.value.focus) cardView.value?.focusCard(current.value.focus)
      else cardView.value?.handleKey('ArrowDown')
    })
  } else if (key === 'ArrowDown') focusItem(buttons[Math.min(buttons.length - 1, index + 1)])
  else if (key === 'ArrowUp') focusItem(buttons[Math.max(0, index - 1)])
  else if (key === 'Home') focusItem(buttons[0])
  else if (key === 'End') focusItem(buttons[buttons.length - 1])
  else return false
  return true
}

function closeOverlay() {
  const menu = shelf.value?.querySelector<HTMLElement>('.host-button[aria-expanded="true"]')
  if (showHelp.value) showHelp.value = false
  else if (menu) menu.click()
  else if (showFavorites.value || drawer.value || confirming.value) dismiss()
  else if (search.value?.dismiss()) return true
  else if (document.activeElement === groupSearch.value) toggleFilter()
  else return false
  return true
}

function historyKey({ key, ctrlKey, metaKey, altKey }: KeyboardEvent, editing: boolean) {
  if (key === 'BrowserBack' || key === 'BrowserForward') return key === 'BrowserForward'
  if (editing || ctrlKey || altKey === metaKey) return
  if (altKey && (key === 'ArrowLeft' || key === 'ArrowRight')) return key === 'ArrowRight'
  if (metaKey && (key === '[' || key === ']')) return key === ']'
}

function hotkey(event: KeyboardEvent) {
  if (!props.active || event.isComposing || event.keyCode === 229 || event.defaultPrevented) return
  const { key, altKey, metaKey, ctrlKey, shiftKey, repeat } = event
  const target = event.target instanceof Element ? event.target : document.activeElement
  const editing = !!target?.closest('input, textarea, select, [contenteditable]')
  const plain = !editing && !altKey && !metaKey && !ctrlKey && !shiftKey
  if (key === 'Escape' || (plain && key === 'Backspace')) {
    if (key === 'Backspace' || showHelp.value) event.preventDefault()
    if (!repeat && !closeOverlay()) back()
    return
  }
  if (shiftKey) return
  const forward = historyKey(event, editing)
  if (forward !== undefined) {
    event.preventDefault()
    if (!repeat && !closeOverlay()) travel(forward)
    return
  }
  if (altKey || showFavorites.value || shelf.value?.querySelector('.source-menu')) return
  if (plain && key.toLowerCase() === 'h') {
    event.preventDefault()
    if (!repeat) showHelp.value = !showHelp.value
    return
  }
  if (showHelp.value) return
  if (metaKey || ctrlKey ? key.toLowerCase() === 'k' : !editing && key === '/') {
    event.preventDefault()
    const origin = document.activeElement
    search.value?.focusFrom(origin instanceof HTMLButtonElement && area.value?.contains(origin) ? origin : undefined)
    return
  }
  if (editing || metaKey || ctrlKey) return
  const activate = key === 'Enter' || key === ' '
  if (!activate && !key.startsWith('Arrow') && key !== 'Home' && key !== 'End') return
  if (activate && repeat) {
    event.preventDefault()
    return
  }
  if (!selected.value && (drawer.value || rail.value?.contains(document.activeElement))) {
    if (sidebarKey(key)) event.preventDefault()
    return
  }
  const view = selected.value ? detailView.value : cardView.value
  if (view?.handleKey(key)) {
    event.preventDefault()
    if (view === cardView.value && selected.value) focusOnOpen = true
  }
}

function sideButton(event: MouseEvent) {
  if (!props.active || event.defaultPrevented) return
  // Older macOS WebViews can report a side button as middle on press.
  const button = event.button === 1 && event.buttons === 8 ? 3
    : event.button === 1 && event.buttons === 16 ? 4 : event.button
  if (button !== 3 && button !== 4) return
  event.preventDefault()
  if (event.type === 'mousedown' && !closeOverlay()) travel(button === 4)
}

watch(detailView, view => {
  if (focusOnOpen && props.active && document.activeElement === document.body) view?.focusReading()
  focusOnOpen = false
}, { flush: 'post' })
watch([current, selected, () => current.value.result, () => props.active], async () => {
  // The v-show directive must have made the shelf visible before we can
  // scroll or focus. Its updated hook can run after a post-flush watcher.
  await nextTick()
  if (!area.value || !cardView.value || selected.value || !props.active) return
  area.value.scrollTop = current.value.at
  if (current.value.focus && document.activeElement === document.body) cardView.value.focusCard(current.value.focus)
})
// At small cover sizes a wide window can fit more than one initial batch.
watch([shown, selected, sideOpen, prefs, () => props.active, () => current.value.limit], more, { flush: 'post' })
watch(() => props.active, active => {
  if (active) return
  // A slow counts lookup must not replace a book since opened in the editor.
  openRequest++
  focusOnOpen = false
  dismiss()
})
watch(showFavorites, () => { confirming.value = '' })
onMounted(() => {
  window.addEventListener('keydown', hotkey)
  for (const type of ['mousedown', 'mouseup', 'auxclick'] as const) window.addEventListener(type, sideButton, true)
  window.addEventListener('resize', resize)
  refresh()
})
onBeforeUnmount(() => {
  disposed = true
  clearTimeout(timer)
  window.removeEventListener('keydown', hotkey)
  for (const type of ['mousedown', 'mouseup', 'auxclick'] as const) window.removeEventListener(type, sideButton, true)
  window.removeEventListener('resize', resize)
})
defineExpose({ refresh })
</script>

<template>
  <div ref="shelf" class="desktop-shelf">
    <DesktopToolbar class="shelf-toolbar" :inert="showFavorites">
      <slot name="navigation" />
      <ShelfSearch ref="search" :source-key="sourceKey" :epoch="data?.epoch || ''" :query="current.query" :tags="current.tags"
                   @search="apply" @clear="searching && !selected && back()" @error="notify" />
      <button class="icon" title="书架操作说明 (H)" aria-label="书架操作说明" aria-keyshortcuts="H" aria-haspopup="dialog"
              @click="showHelp = true">
        <Icon name="help" :size="19" />
      </button>
      <button class="icon" :title="prefs.dark ? '切换日间模式' : '切换夜间模式'" @click="prefs.dark = !prefs.dark">
        <Icon :name="prefs.dark ? 'sun' : 'moon'" :size="18" />
      </button>
    </DesktopToolbar>
    <div class="body-zone" :inert="showFavorites">
      <div v-show="!selected" class="shelf">
        <div v-if="narrow && drawer" class="nav-shade" @click="drawer = false" />
        <aside ref="rail" v-show="sideOpen" class="rail" :class="{ fly: narrow }">
          <div class="nav-main">
            <button :class="{ selected: !searching && category === 'latest' }" @click="categoryView()">
              <Icon name="fresh" />最近更新<small>{{ cards.length }}</small>
            </button>
            <button :class="{ selected: recent }" @click="categoryView('recent')">
              <Icon name="clock" />最近阅读<small>{{ visits.length }}</small>
            </button>
            <button :disabled="!!problem || !choices.length" @click="show(choices[Math.floor(Math.random() * choices.length)])">
              <Icon name="shuffle" />随便看看
            </button>
            <button :disabled="!data" @click="showFavorites = true">
              <Icon name="star" />收藏标签<Icon name="chevron-right" :size="15" />
            </button>
          </div>
          <div v-if="pinned.length" class="pins">
            <div class="rail-title">固定标签</div>
            <button v-for="({ tag, label }, i) in pinned" :key="tagKey(tag)" :title="tagType(tag.namespace) + ' · ' + tagLabel(tag, true)"
                    :class="{ selected: searching && activeTag && tagKey(activeTag) === tagKey(tag) }" @click="findTag(tag)">
              <Icon name="tag" :size="16" :style="{ color: ['#508ac2', '#d58b42', '#8b78bc', '#389d89'][i%4] }" />
              <span>{{ label }}</span>
            </button>
          </div>
          <div class="rail-title">
            <input v-if="filtering" v-model="filter" ref="groupSearch" placeholder="搜索分组" aria-label="搜索分组" />
            <template v-else>书库分组</template>
            <button :title="filtering ? '收起搜索' : '搜索分组'" @click="toggleFilter">
              <Icon :name="filtering ? 'close' : 'search'" :size="15" />
            </button>
          </div>
          <div class="folders">
            <button v-for="g in visibleGroups" :key="g.groupId" :class="{ selected: !searching && category === g.groupId }"
                    :title="g.name" @click="categoryView(g.groupId)">
              <Icon name="folder" :size="16" />
              <span>{{ g.name }}</span>
              <small>{{ counts.get(g.groupId) || 0 }}</small>
            </button>
            <p v-if="filter && !visibleGroups.length" class="none">没有匹配的分组</p>
          </div>
        </aside>
        <div class="content-zone">
          <div class="heading-row">
            <button class="icon panel-toggle" :title="sideOpen ? '收起分类栏' : '展开分类栏'"
                    @click="narrow ? drawer = !drawer : prefs.collapsed = !prefs.collapsed">
              <Icon name="sidebar" :size="19" />
            </button>
            <button v-if="searching" class="icon" title="返回上一层" @click="back"><Icon name="back" /></button>
            <h1 :title="title">{{ title }}</h1><span class="amount">{{ shown.length }} 部</span>
            <button v-if="activeTag" class="tag-action" :title="tagLabel(activeTag, true)" @click="toggle(activeTag)">
              <Icon name="star" :size="15" />
              <template v-if="confirming === tagKey(activeTag)">{{ index(activeTag) >= 0 ? '确认移除' : '确认收藏' }}</template>
              <template v-else>{{ index(activeTag) >= 0 ? '已收藏' : '收藏标签' }}</template>
            </button>
            <div class="tools">
              <button class="icon" title="刷新书架" :disabled="busy" @click="refresh">
                <Icon name="rotate" :class="{ spin: busy }" :size="17" />
              </button>
              <div v-if="!prefs.list" class="cover-size">
                <button title="缩小封面" @click="prefs.width = Math.max(110, prefs.width - 16)"><Icon name="minus" :size="14" /></button>
                <input type="range" min="110" max="230" v-model.number="prefs.width" aria-label="封面尺寸" :title="prefs.width + ' 像素'" />
                <button title="放大封面" @click="prefs.width = Math.min(230, prefs.width + 16)"><Icon name="plus" :size="14" /></button>
              </div>
              <div class="view-switch">
                <button :class="{ on: !prefs.list }" title="封面墙" @click="prefs.list = false"><Icon name="grid" :size="17" /></button>
                <button :class="{ on: prefs.list }" title="资料索引" @click="prefs.list = true"><Icon name="list" :size="17" /></button>
              </div>
            </div>
          </div>
          <div ref="area" class="scroll-area" :style="{ '--size': prefs.width + 'px' }" @scroll="scrolled">
            <div v-if="failure" class="blank" role="alert">
              <p>{{ failure }}</p>
              <button class="cta" @click="remote && problem ? emit('retry') : refresh()">重试</button>
              <button v-if="remote" @click="emit('connect')">管理远程连接</button>
              <button v-else @click="emit('organize')">返回整理</button>
            </div>
            <p v-else-if="!data || searching && !current.result" class="blank" role="status">正在加载书目…</p>
            <div v-else-if="!shown.length" class="blank">
              <Icon :name="recent ? 'clock' : 'search'" :size="31" />
              <h2>{{ searching ? '没有找到作品' : recent ? '暂无阅读记录' : '书架还是空的' }}</h2>
              <template v-if="searching">
                <p>换个关键词，或减少已选的标签</p>
                <button class="cta" @click="back">返回上一层</button>
              </template>
              <button v-else-if="recent || group" class="cta" @click="categoryView()">浏览最近更新</button>
              <button v-else-if="!remote" class="cta" @click="emit('organize')">管理本地漫画</button>
            </div>
            <ShelfCards v-else ref="cardView" :source-key="sourceKey" :catalog="data" :cards="shown" :history="history" :limit="current.limit" v-model:order="current.order"
                        :list="prefs.list" :recent="recent" @sidebar="focusSidebar" @open="show" @read="read" @tag="findTag" @error="message" />
          </div>
        </div>
      </div>
      <ShelfDetail v-if="selected?.book && data && !selected.error" ref="detailView"
                   :source-key="sourceKey" :epoch="data.epoch" :card="selected.book" :chapter="route.chapter"
                   v-model:show-info="selected.showInfo" v-model:scroll-top="selected.scrollTop" v-model:info-top="route.infoTop"
                   :history="history" @chapter="showChapter" @back="back" @read="read" @tag="findTag" />
      <div v-if="selected && (selected.error || !selected.book)" class="blank detail-message">
        <p>{{ problem || selected.error || '正在加载详情…' }}</p>
        <button v-if="selected.error || problem" class="cta" @click="remote && problem ? emit('retry') : refresh()">重试</button>
        <button @click="back">返回书架</button>
      </div>
    </div>

    <ShelfHelp v-if="showHelp" @close="showHelp = false" />
    <div v-if="showFavorites" class="shade-dialog" @click.self="dismiss">
      <section class="modal" role="dialog" aria-modal="true">
        <button class="icon dismiss" aria-label="关闭" @click="dismiss"><Icon name="close" /></button>
        <h2>收藏标签</h2><p>点击标签搜索全库，固定后可从分类栏直接打开。</p>
        <div v-for="(item, i) in favorites" :key="tagKey(item.tag)" class="fav">
          <button class="label" :title="tagType(item.tag.namespace) + ' · ' + tagLabel(item.tag, true)" @click="findTag(item.tag)">
            <Icon name="tag" :size="16" />{{ tagLabel(item.tag, true) }}
          </button>
          <button class="icon" :disabled="!i" title="上移" @click="move(i, -1)"><Icon name="up" :size="15" /></button>
          <button class="icon" :disabled="i === favorites.length - 1" title="下移" @click="move(i, 1)"><Icon name="down" :size="15" /></button>
          <button class="icon" :class="{ pinned: item.pinned }" :title="item.pinned ? '取消固定' : '固定到左侧'" @click="pin(item)">
            <Icon name="pin" :size="16" />
          </button>
          <button class="icon" title="移除收藏" @click="toggle(item.tag)">
            <span v-if="confirming === tagKey(item.tag)">确认移除</span><Icon v-else name="close" :size="15" />
          </button>
        </div>
        <p v-if="!favorites.length">单独搜索一个标签即可收藏</p>
      </section>
    </div>
    <div v-if="notice" class="tip" role="alert">{{ notice }}</div>
  </div>
</template>

<style>
/* The organizer's shared button defaults include inline-flex, padding and type settings. */
.desktop-shelf :where(button) {
  display: inline-block;
  justify-content: normal;
  gap: normal;
  padding: 0;
  border-radius: 0;
  font: inherit;
}
.desktop-shelf {
  --focus-color: #4868b5;
  --focus-tint: color-mix(in srgb, var(--focus-color) 9%, var(--surface));
  --focus-line: color-mix(in srgb, var(--focus-color) 72%, var(--surface));
}
.night .desktop-shelf { --focus-color: #a5c1ff; }
.desktop-shelf button:focus-visible { outline: 1.5px solid var(--focus-color); outline-offset: 2px; }
.desktop-shelf .rail button:focus-visible {
  outline: none;
  background: var(--focus-tint);
  box-shadow: inset 0 0 0 1px var(--focus-line);
  color: var(--focus-color);
}
.desktop-shelf svg { display: block; flex: none; pointer-events: none; }
.desktop-shelf * { scrollbar-width: thin; scrollbar-color: color-mix(in srgb, var(--muted) 36%, transparent) transparent; }
.desktop-shelf .icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  flex: none;
  color: var(--muted);
  border-radius: 8px;
}
.desktop-shelf .icon:hover { background: var(--soft); color: var(--ink); }
.desktop-shelf .none { color: var(--muted); padding: 15px 12px; font-size: 13px; }
</style>
<style scoped src="./shelf.css"></style>
