<script setup lang="ts">
import { ref, watch } from 'vue'
import { getCover } from './library'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ book: { gid: string }; name: string }>()
const src = ref<string>()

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
  <div class="cover shrink-0">
    <img v-if="src" :src="src" :alt="name + '的封面'" draggable="false" @error="src = ''"
         class="size-full rounded-md bg-slate-100 object-contain shadow-sm ring-1 ring-slate-900/10">
    <div v-else class="flex size-full flex-col items-center justify-center gap-2 rounded-md border border-slate-200 bg-slate-50 text-xs text-slate-500">
      <UiIcon name="library" class="size-6 text-slate-400" />
      {{ src === undefined ? '加载中…' : '暂无封面' }}
    </div>
  </div>
</template>

<style scoped>
.cover { width: clamp(5rem, 22cqi, 7.5rem); aspect-ratio: 3 / 4; }
@media (max-height: 640px) {
  .cover { width: 4.5rem; }
}
</style>
