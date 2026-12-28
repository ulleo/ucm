<script setup lang="ts">
import { ref, watch } from 'vue'
import { getCover } from './library'
import { openReader } from './reader'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ book: { gid: string }; name: string; seriesId?: number }>()
const emit = defineEmits<{ readerError: [message: string] }>()
const src = ref<string>()
const opening = ref(false)

async function read() {
  opening.value = true
  emit('readerError', '')
  const { book, seriesId } = props
  try {
    await openReader(book.gid, seriesId)
  } catch (cause) {
    if (book.gid === props.book.gid && seriesId === props.seriesId) {
      emit('readerError', cause instanceof Error ? cause.message : '打开失败，请重试。')
    }
  } finally {
    opening.value = false
  }
}

// A rescan can replace the original without changing the book's GID.
watch(() => props.book, async (book, _, onCleanup) => {
  let current = true
  onCleanup(() => { current = false })
  src.value = undefined
  try {
    const result = await getCover(book.gid)
    if (current) src.value = result
  } catch {
    if (current) src.value = ''
  }
}, { immediate: true })
</script>

<template>
  <button type="button" class="read group relative shrink-0" aria-label="浏览漫画"
          :title="opening ? '正在打开漫画…' : '在独立窗口中浏览漫画'"
          :aria-busy="opening" :disabled="opening" @click="read">
    <span class="cover block shrink-0">
      <img v-if="src" :src="src" :alt="name + '的封面'" draggable="false" @error="src = ''"
           class="size-full rounded-md bg-slate-100 object-contain shadow-sm ring-1 ring-slate-900/10">
      <span v-else class="flex size-full flex-col items-center justify-center gap-2 rounded-md border border-slate-200 bg-slate-50 pb-3 text-xs text-slate-500">
        <UiIcon name="library" class="size-6 text-slate-400" />
        {{ src === undefined ? '加载中…' : '暂无封面' }}
      </span>
    </span>
    <span class="absolute right-1 bottom-1 grid size-6 place-items-center rounded-md bg-slate-950/75 text-white shadow-sm ring-1 ring-white/35 group-hover:bg-teal-700 group-focus-visible:bg-teal-700">
      <UiIcon name="read" class="size-4" />
    </span>
  </button>
</template>

<style scoped>
button.read { padding: 0; border-radius: 0.375rem; }
button.read:enabled:hover { outline: 2px solid var(--color-teal-600); outline-offset: 2px; }
.cover { width: clamp(5rem, 22cqi, 7.5rem); aspect-ratio: 3 / 4; }
@media (max-height: 640px) {
  .cover { width: 4.5rem; }
}
</style>
