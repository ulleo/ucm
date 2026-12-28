<script setup lang="ts">
import { onUnmounted, ref, shallowRef, watchEffect } from 'vue'

const props = defineProps<{ url: string; active: boolean; visible: boolean; page: number }>()
const emit = defineEmits<{ ready: [still: boolean]; failed: []; loading: [] }>()
const controller = new AbortController()
onUnmounted(() => controller.abort())
const data = shallowRef<Blob>()
const image = ref<HTMLImageElement>()
const src = ref('')
const width = ref('')

let still = false
async function load(firstFrame = false) {
  try {
    const response = await fetch(props.url + (firstFrame ? '?still=1' : ''), { signal: controller.signal })
    if (!response.ok) throw new Error()
    still = firstFrame || response.headers.get('X-Ucm-First-Frame') === '1'
    data.value = await response.blob()
  } catch {
    if (!controller.signal.aborted) emit('failed')
  }
}
load()

function failed(event: Event) {
  if (event.currentTarget !== image.value) return
  if (still || data.value?.type === 'image/jpeg') return emit('failed')
  data.value = undefined
  load(true)
}

// A hidden <img> may already consume a finite animation's only loop.
// Keep adjacent animations as bytes. A fresh URL starts each visit at frame one.
watchEffect(onCleanup => {
  const blob = data.value
  if (!blob) return
  if (blob.type !== 'image/jpeg' && !props.active) {
    emit('loading')
    return
  }
  const url = URL.createObjectURL(blob)
  src.value = url
  onCleanup(() => {
    URL.revokeObjectURL(url)
    src.value = ''
  })
})

function loaded(event: Event) {
  const img = image.value
  if (!img || event.currentTarget !== img) return
  // Fit the white paper to the image, keeping the letterbox dark.
  if (img.naturalHeight) width.value = 'min(100%, ' + (100 * img.naturalWidth / img.naturalHeight) + 'vh)'
  emit('ready', still)
}
</script>

<template>
  <img v-if="src" v-show="visible" ref="image" :key="src" :src="src" :alt="'第 ' + page + ' 页'" :style="{ width }"
       class="pointer-events-none absolute max-h-full bg-white object-contain" draggable="false"
       @load="loaded" @error="failed">
</template>
