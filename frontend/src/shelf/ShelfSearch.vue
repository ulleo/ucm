<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { suggest, type Tag } from './api'
import { labeledTags, tagKey, tagLabel, tagType } from './display'
import Icon from './ShelfIcon.vue'

const props = defineProps<{ sourceKey: string; epoch: string; query: string; tags: Tag[] }>()
const emit = defineEmits<{ search: [query: string, tags: Tag[]]; clear: []; error: [error: unknown] }>()
const field = ref<HTMLInputElement>()
let returnTo: HTMLElement | undefined
const menu = ref<HTMLElement>()
const open = ref(false)
const draft = ref('')
const chosen = ref<Tag[]>([])
const chips = computed(() => labeledTags(chosen.value))
const highlighted = ref(-1)
const suggestions = ref<Tag[]>([])
const loading = ref(false)
const shortcut = navigator.platform.includes('Mac') ? '⌘ K' : 'Ctrl K'
const options = computed(() => suggestions.value.filter(t => !chosen.value.some(x => tagKey(t) === tagKey(x))))

function reset() {
  draft.value = props.query
  chosen.value = [...props.tags]
  highlighted.value = -1
}

function focus() {
  open.value = true
  field.value?.focus()
}

function focusFrom(origin?: HTMLElement) {
  if (!open.value) returnTo = origin
  focus()
}

function dismiss() {
  if (!open.value) return false
  open.value = false
  // Restore before submit so the shelf can save its position. A click or
  // Tab out of the field already chose a different focus target.
  const restore = document.activeElement === field.value ? returnTo : undefined
  returnTo = undefined
  field.value?.blur()
  reset()
  restore?.focus({ preventScroll: true })
  return true
}

function submit(query: string, tags: Tag[]) {
  if (!query && !tags.length) {
    draft.value = ''
    chosen.value = []
    focus()
    emit('clear')
    return
  }
  dismiss()
  emit('search', query, tags)
}

function add(tag: Tag) {
  chosen.value.push(tag)
  draft.value = ''
  focus()
}

function remove(index: number) {
  chosen.value.splice(index, 1)
  if (!open.value) submit(draft.value.trim(), [...chosen.value])
}

function keydown(event: KeyboardEvent) {
  // WebKit may dispatch the IME confirmation key after compositionend.
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    const n = options.value.length
    if (!n) return
    const delta = event.key === 'ArrowDown' ? 1 : highlighted.value === -1 ? 0 : -1
    highlighted.value = (highlighted.value + delta + n) % n
    nextTick(() => menu.value?.querySelector('.highlighted')?.scrollIntoView?.({ block: 'nearest' }))
  } else if (event.key === 'Enter') {
    event.preventDefault()
    if (event.repeat) return
    const tag = options.value[highlighted.value]
    if (tag) submit('', [...chosen.value, tag])
    else submit(draft.value.trim(), [...chosen.value])
  } else if (event.key === 'Backspace' && !draft.value) {
    chosen.value.pop()
  }
}

watch([() => props.query, () => props.tags], reset, { immediate: true })
watch([open, draft, () => props.epoch], ([active, text, epoch], _, onCleanup) => {
  highlighted.value = -1
  suggestions.value = []
  loading.value = !!(active && text.trim() && epoch)
  if (!loading.value) return
  let cancelled = false
  const timer = setTimeout(async () => {
    try {
      const rows = await suggest(props.sourceKey, epoch, text.trim())
      if (!cancelled) suggestions.value = rows
    } catch (error) {
      if (!cancelled) emit('error', error)
    } finally {
      if (!cancelled) loading.value = false
    }
  }, 150)
  onCleanup(() => {
    cancelled = true
    clearTimeout(timer)
  })
})

defineExpose({ focusFrom, dismiss })
</script>

<template>
  <div class="searchbox" :class="{ focused: open }" @click="focus" @mousedown.prevent>
    <Icon name="search" />
    <div class="chosen">
      <button v-for="({ tag, label }, i) in chips" :key="tagKey(tag)" :title="tagType(tag.namespace) + ' · ' + tagLabel(tag, true)"
              @click.stop="remove(i)">
        {{ label }}<Icon name="close" :size="12" />
      </button>
    </div>
    <input ref="field" v-model="draft" :placeholder="chosen.length ? '叠加文字或标签' : '搜索全库作品或标签'"
           aria-label="搜索全库作品或标签" :aria-expanded="open" autocomplete="off" @mousedown.stop
           @focus="focus" @blur="dismiss" @keydown="keydown" />
    <button v-if="draft || chosen.length" class="icon clear" title="清除" @click.stop="submit('', [])">
      <Icon name="close" :size="16" />
    </button>
    <kbd v-else>{{ shortcut }}</kbd>
    <div v-if="open && (draft.trim() || chosen.length)" ref="menu" class="suggestions" @click.stop>
      <button class="execute" @click="submit(draft.trim(), [...chosen])">
        <Icon name="search" :size="16" /><span>搜索{{ draft.trim() ? '「' + draft.trim() + '」' : '选中标签' }}</span><small>回车</small>
      </button>
      <template v-if="draft.trim()">
        <span class="caption">{{ loading ? '正在查找标签…' : '匹配的标签' }}</span>
        <div v-for="(tag, i) in options" :key="tagKey(tag)" class="candidate" :class="{ highlighted: i === highlighted }">
          <button :title="tagLabel(tag, true)" @click="submit('', [...chosen, tag])">
            <small>{{ tagType(tag.namespace) }}</small><span>{{ tagLabel(tag, true) }}</span>
          </button>
          <button :title="'加入筛选 · ' + tagLabel(tag)" @click="add(tag)"><Icon name="plus" :size="16" /></button>
        </div>
        <p v-if="!loading && !options.length" class="none">没有匹配的标签，按回车搜索书名</p>
      </template>
    </div>
  </div>
</template>

<style scoped>
.searchbox {
  display: flex;
  align-items: center;
  position: relative;
  height: 36px;
  background: var(--soft);
  border-radius: 8px;
  gap: 8px;
  padding: 0 11px 0 13px;
  width: clamp(265px, 33vw, 540px);
  margin-left: auto;
  color: var(--muted);
  cursor: text;
  min-width: 0;
  border: 1px solid transparent;
}
.focused { border-color: var(--accent); background: var(--surface); box-shadow: 0 0 0 3px var(--tint); }
.chosen { display: flex; gap: 5px; overflow: auto; scrollbar-width: none; max-width: 65%; min-width: 0; }
.chosen:empty { display: none; }
.chosen button {
  display: flex;
  align-items: center;
  gap: 3px;
  padding: 4px 6px;
  background: var(--tint);
  color: var(--accent);
  border-radius: 6px;
  white-space: nowrap;
  font-size: 12px;
}
input { flex: 1; min-width: 64px; color: var(--ink); font-size: 14px; outline: none; }
input::placeholder { color: var(--muted); opacity: .9; }
kbd {
  font: 500 11px system-ui;
  white-space: nowrap;
  letter-spacing: .5px;
  background: var(--surface);
  border: 1px solid var(--line);
  padding: 2px 6px;
  border-radius: 5px;
}
.searchbox .clear { height: 26px; width: 26px; }
.suggestions {
  position: absolute;
  top: calc(100% + 9px);
  right: 0;
  width: max(100%, 320px);
  max-height: calc(100vh - 94px);
  overflow: auto;
  background: var(--surface);
  box-shadow: var(--shadow);
  border: 1px solid var(--line);
  padding: 6px;
  border-radius: 12px;
  color: var(--ink);
  cursor: default;
}
.suggestions button, .candidate { display: flex; gap: 10px; align-items: center; border-radius: 7px; }
.suggestions button { height: 36px; padding: 0 10px; width: 100%; min-width: 0; white-space: nowrap; }
.suggestions button:hover, .candidate:hover, .highlighted { background: var(--soft); }
.suggestions button span { overflow: hidden; text-overflow: ellipsis; }
.caption { color: var(--muted); display: block; padding: 8px 10px; font-size: 12px; }
.execute { color: var(--accent); }
small { font-size: 12px; color: var(--muted); }
.execute small { margin-left: auto; }
.candidate button:last-child { color: var(--muted); flex: none; width: 34px; }
.candidate button:last-child:hover { color: var(--accent); background: var(--tint); }
@media (max-width: 910px) { kbd { display: none; } }
</style>
