<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowReactive, watch, type ObjectDirective } from 'vue'
import { coverUrl, detail, type Card, type Catalog, type Tag } from './api'
import { metadata, pageCounts, tagKey, tagLabel, tagType } from './display'
import type { useHistory } from './history'
import { focusItem, gridTarget } from './focus'
import Cover from './ShelfCover.vue'
import Icon from './ShelfIcon.vue'

const props = defineProps<{
  sourceKey: string
  catalog: Catalog
  cards: Card[]
  history: ReturnType<typeof useHistory>
  list: boolean
  recent: boolean
  limit: number
}>()
const emit = defineEmits<{ open: [card: Card]; read: [card: Card]; tag: [tag: Tag]; error: [error: unknown]; sidebar: [] }>()
const headings = [['name', '作品 / 作者'], ['', '分组及标签'], ['chap', '章节 / 页数'], ['progress', '阅读进度']] as const
const order = defineModel<string>('order', { required: true })
const revision = ref(0)
const groups = computed(() => new Map(props.catalog.groups.map(group => [group.groupId, group])))
const items = computed(() => {
  let cards = props.cards
  if (props.list && order.value) {
    cards = [...cards]
    if (order.value === 'chap') cards.sort((a, b) => b.members.length - a.members.length)
    if (order.value === 'progress') {
      const progress = new Map(cards.map(card => [card, props.history(card).progress]))
      cards.sort((a, b) => progress.get(b)! - progress.get(a)!)
    }
    if (order.value === 'name') cards.sort((a, b) => a.title.localeCompare(b.title, 'zh'))
  }
  return cards.slice(0, props.limit).map(card => {
    const labels = card.groupIds.map(id => groups.value.get(id))
    return {
      card,
      cover: coverUrl(props.sourceKey, props.catalog.epoch, card.cover),
      group: labels.map(group => group?.name).filter(Boolean).join('、'),
      state: props.history(card),
    }
  })
})

const grid = ref<HTMLElement>()

function focusAt(index: number) {
  const row = grid.value?.children[index + (props.list ? 1 : 0)]
  const button = row?.querySelector<HTMLElement>('.open-card, .index-title')
  if (button) focusItem(button)
}

function focusCard(id: string) {
  const index = items.value.findIndex(item => item.card.cardId === id)
  if (index >= 0) focusAt(index)
}

function handleKey(key: string): boolean {
  const el = grid.value
  if (!el || !items.value.length) return false
  const active = document.activeElement
  const row = el.contains(active) ? active?.closest('article') : null
  const index = row ? items.value.findIndex(item => item.card.cardId === row.dataset.id) : -1
  if (key === 'Enter' || key === ' ') {
    if (index < 0 || !active?.matches('.open-card, .index-title')) return false
    const { card, state } = items.value[index]
    if (key === ' ' && state.resume) emit('read', card)
    else emit('open', card)
    return true
  }
  const target = gridTarget(el, index, key)
  if (index >= 0 && target === index && key === 'ArrowLeft') emit('sidebar')
  else if (target >= 0) focusAt(target)
  return true
}

defineExpose({ handleKey, focusCard })

// Checking a row may open every packed chapter. Keep a small queue of visible
// rows and drop work that scrolls out of view before it starts.
function rowInfo(card: Card) {
  const info = metadata(card.members)
  return {
    authors: info.authors.flatMap(row => row.items.map(item => item.label)).join('、'),
    tags: info.tags.flatMap(row => row.items).slice(0, 5),
    pages: pageCounts(card.members),
  }
}
const rows = shallowReactive(new Map<string, ReturnType<typeof rowInfo> | null>())
const visible = new Set<string>()
let observer: IntersectionObserver | undefined
let pending = 0
function loadVisible() {
  for (const id of visible) {
    if (pending >= 2 || !props.list) break
    if (rows.has(id)) continue
    const catalog = props.catalog
    rows.set(id, null)
    pending++
    detail(props.sourceKey, catalog.epoch, id, 'index').then(card => {
      if (catalog === props.catalog) rows.set(id, rowInfo(card))
    }).catch(error => {
      if (catalog === props.catalog) emit('error', error)
    }).finally(() => {
      pending--
      loadVisible()
    })
  }
}
const vVisible: ObjectDirective<HTMLElement> = {
  mounted(el) {
    if (typeof IntersectionObserver === 'undefined') return
    observer ??= new IntersectionObserver(entries => {
      for (const entry of entries) {
        const id = (entry.target as HTMLElement).dataset.id!
        if (entry.isIntersecting) visible.add(id)
        else visible.delete(id)
      }
      loadVisible()
    })
    observer.observe(el)
  },
  beforeUnmount(el) {
    observer?.unobserve(el)
    visible.delete(el.dataset.id!)
  },
}
watch(() => props.catalog, () => {
  revision.value++
  rows.clear()
  loadVisible()
}, { flush: 'post' })
onBeforeUnmount(() => {
  observer?.disconnect()
  visible.clear()
})
</script>

<template>
  <section v-if="!list" ref="grid" class="wall">
    <article v-for="{ card, cover, group, state } in items" :key="card.cardId" class="tile" :data-id="card.cardId">
      <button class="open-card" :title="card.title + ' · 查看详情'" @click="emit('open', card)">
        <div class="image">
          <Cover :key="revision" :src="cover" />
          <span v-if="state.unpacked" class="missing flag">未入库</span>
          <span v-else-if="card.seriesId" class="flag">{{ card.members.length }} 章</span>
          <span v-if="state.complete" class="done" aria-label="已读完"><Icon name="check" :size="14" /></span>
          <div v-else-if="state.updated" class="barline"><i :style="{ width: state.progress * 100 + '%' }" /></div>
        </div>
        <strong>{{ card.title }}</strong>
        <div class="subline">{{ recent ? state.position : group }}</div>
      </button>
      <button v-if="state.resume" class="hover-read" @click="emit('read', card)">
        <Icon name="book" :size="16" />{{ state.action }}
      </button>
    </article>
  </section>
  <section v-else ref="grid" class="index-list">
    <div class="line headings">
      <button v-for="[id, text] in headings" :key="text" @click="order = order === id ? '' : id" :class="{ sorted: order && order === id }">
        {{ text }}<Icon v-if="id" :name="order === id ? 'up' : 'down'" :size="13" />
      </button>
      <span>阅读</span>
    </div>
    <article v-for="{ card, cover, group, state } in items" :key="card.cardId" v-visible
             class="line item" :data-id="card.cardId" @click="emit('open', card)">
      <button class="index-title" :title="card.title" @click.stop="emit('open', card)">
        <Cover :key="revision" :src="cover" />
        <span><strong>{{ card.title }}</strong><small>{{ rows.get(card.cardId)?.authors }}</small></span>
      </button>
      <div class="group-info">
        <span :title="group">{{ group }}</span>
        <div class="chips">
          <button v-for="{ tag, label } in rows.get(card.cardId)?.tags" :key="tagKey(tag)"
                  :title="tagType(tag.namespace) + ' · ' + tagLabel(tag, true)" @click.stop="emit('tag', tag)">{{ label }}</button>
        </div>
      </div>
      <div>
        <span>{{ card.seriesId ? card.members.length + ' 章' : '单本' }}</span>
        <small>{{ rows.get(card.cardId)?.pages || '— 页' }}</small>
      </div>
      <div class="status" :class="{ empty: !state.updated }">
        <span><Icon name="check" v-if="state.complete" :size="14" />{{ state.position }}</span>
        <div class="linebar"><i :style="{ width: 100 * state.progress + '%' }" /></div>
      </div>
      <button class="read" @click.stop="state.resume ? emit('read', card) : emit('open', card)">
        <Icon :name="state.resume ? 'book' : 'info'" :size="15" />{{ state.resume ? state.action : '查看详情' }}
      </button>
    </article>
  </section>
</template>

<style scoped>
.wall {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(var(--size), 1fr));
  gap: 24px clamp(14px, 1.65vw, 25px);
  align-items: start;
  padding-top: 8px;
}
.open-card { display: block; text-align: left; width: 100%; overflow: visible; scroll-margin-block: 9px; }
.tile { position: relative; min-width: 0; container-type: inline-size; isolation: isolate; }
.open-card:focus-visible, .index-title:focus-visible { outline: none; }
.tile:has(.open-card:focus-visible)::before {
  content: '';
  position: absolute;
  inset: -6px;
  z-index: -1;
  border-radius: 14px;
  background: var(--focus-tint);
  box-shadow: inset 0 0 0 1px var(--focus-line), 0 3px 10px #20376b14;
}
.open-card:focus-visible strong, .index-title:focus-visible strong { color: var(--focus-color); }
.image {
  position: relative;
  border-radius: 9px;
  overflow: hidden;
  box-shadow:
    0 2px 5px #101c3221,
    0 0 0 1px #00000008;
  transition:
    transform 0.16s,
    box-shadow 0.16s;
}
.image:after {
  position: absolute;
  inset: 0;
  content: '';
  background: linear-gradient(transparent 44%, #05111ad1);
  opacity: 0;
  transition: opacity 0.14s;
  box-shadow: inset 0 0 0 1px #00000009;
}
.open-card strong {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  line-height: 1.38;
  font-size: 15px;
  font-weight: 610;
  margin-top: 11px;
}
.subline { font-size: 12.5px; color: var(--muted); margin-top: 4px; }
.flag,
.done {
  position: absolute;
  display: flex;
  align-items: center;
  justify-content: center;
  color: white;
  backdrop-filter: blur(6px);
  font-weight: 550;
}
.flag {
  bottom: 8px;
  right: 8px;
  font-size: 11px;
  background: #101922c7;
  border-radius: 5px;
  padding: 3px 7px;
  transition: opacity 0.15s;
}
.missing { background: #472808ce; }
.done {
  width: 21px;
  height: 21px;
  border-radius: 50%;
  background: #007c6b;
  top: 8px;
  right: 8px;
  box-shadow: 0 0 0 1px #ffffff94;
}
.barline { position: absolute; bottom: 0; left: 0; width: 100%; background: #0f172a75; height: 4px; }
.barline i { height: 100%; display: block; background: #39e5bd; box-shadow: 0 0 0 1px #0c645b5c; }
.hover-read {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  position: absolute;
  left: 9px;
  right: 9px;
  top: calc(150cqw - 47px);
  background: #fff;
  color: #09463f;
  box-shadow: 0 2px 9px #0003;
  height: 34px;
  font-weight: 600;
  font-size: 13px;
  border-radius: 7px;
  opacity: 0;
  transform: translateY(5px);
  transition:
    opacity 0.14s,
    transform 0.14s;
  pointer-events: none;
}
.tile:hover:not(:has(.open-card:focus-visible)) .image { transform: translateY(-3px); box-shadow: 0 6px 16px #13273a34; }
.tile:hover .hover-read, .hover-read:focus-visible { opacity: 1; pointer-events: auto; transform: translateY(0); }
.tile:is(:hover, :has(.hover-read:focus-visible)):has(.hover-read) .image:after { opacity: 1; }
.tile:is(:hover, :has(.hover-read:focus-visible)):has(.hover-read) .flag { opacity: 0; }
.hover-read:hover { background: #d6fff1; }
.tile:hover strong { color: var(--accent); }
.index-list { container-type: inline-size; }
.line {
  display: grid;
  grid-template-columns: minmax(155px, 1.45fr) minmax(170px, 1.3fr) minmax(92px, 0.68fr) minmax(120px, 0.85fr) 99px;
  align-items: center;
  gap: 14px;
  border-bottom: 1px solid var(--line);
  padding: 13px 14px;
  font-size: 13px;
}
.headings {
  position: sticky;
  top: 0;
  background: var(--soft);
  color: var(--muted);
  z-index: 2;
  border-radius: 7px 7px 0 0;
  font-size: 12px;
  padding-block: 11px;
}
.headings button,
.status span,
.read,
.index-title { display: flex; gap: 6px; align-items: center; }
.headings span { text-align: center; }
.item { cursor: pointer; transition: background 0.12s; }
.item:hover { background: var(--soft); }
.item:has(.index-title:focus-visible) {
  background: var(--focus-tint);
  box-shadow: inset 0 0 0 1px var(--focus-line);
  border-radius: 8px;
  border-color: transparent;
}
.index-title { text-align: left; min-width: 0; gap: 15px; scroll-margin-block: 60px 16px; }
.index-title > div { width: 52px; flex: none; border-radius: 4px; box-shadow: 0 1px 3px #0003; }
.index-title > span { min-width: 0; }
.index-title strong {
  font-size: 15px;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
small { font-size: 12px; color: var(--muted); display: block; margin-top: 6px; }
.chips { display: flex; gap: 5px; align-items: center; flex-wrap: wrap; margin-top: 7px; }
.chips button {
  background: var(--soft);
  padding: 3px 7px;
  color: var(--muted);
  font-size: 12px;
  border-radius: 4px;
}
.read {
  font-size: 13px;
  justify-content: center;
  padding: 8px 6px;
  color: var(--accent);
  background: var(--tint);
  border-radius: 8px;
  font-weight: 550;
}
.read:hover,
.chips button:hover { background: var(--primary); color: white; }
.status,
.index-title:hover,
.headings button:hover,
.sorted { color: var(--accent); }
.empty { color: var(--muted); }
.linebar {
  width: min(112px, 95%);
  height: 4px;
  overflow: hidden;
  background: var(--line);
  border-radius: 9px;
  margin-top: 8px;
}
.linebar i { height: 100%; display: block; background: var(--accent); }
@container (max-width:790px) {
  .line {
    grid-template-columns: minmax(160px, 1fr) 92px 124px 97px;
    gap: 10px;
  }
  .line > :nth-child(2) {
    display: none;
  }
}
@container (max-width:535px) {
  .line {
    grid-template-columns: minmax(138px, 1fr) 104px 88px;
    padding-inline: 4px;
  }
  .line > :nth-child(3) {
    display: none;
  }
  .index-title > div {
    width: 40px;
  }
  .index-title {
    gap: 7px;
  }
}
.subline,
.group-info > span,
.chips button,
.index-title small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 100%; }
.group-info > span { display: block; }
.open-card strong,
.index-title strong { overflow-wrap: anywhere; }
.chips { max-height: 56px; overflow: hidden; }
</style>
