<script setup lang="ts">
import { onUnmounted, ref, shallowRef, watch, watchEffect } from 'vue'

const props = defineProps<{ url: string; active: boolean; decode: boolean; visible: boolean; page: number; shelf?: boolean }>()
const emit = defineEmits<{ ready: [still: boolean, ratio: number, imageId: string]; failed: [reason: string]; loading: [] }>()
const controller = new AbortController()
onUnmounted(() => controller.abort())
const data = shallowRef<Blob>()
const image = ref<HTMLImageElement>()
const src = ref('')
const unsupported = '图片损坏、过大或格式不受支持'

let still = false
let imageId = ''
let prefetched = false
let confirmed = 0

// A page can enter the viewport while its speculative fetch or decode is
// pending. Reuse a success, but give a failure one foreground attempt.
function reportFailure(reason: string) {
  if (controller.signal.aborted) return
  if (!prefetched || !props.active) return emit('failed', reason)
  data.value = undefined
  load()
}

async function load(firstFrame = false) {
  prefetched = !props.active && !firstFrame
  try {
    const query = firstFrame ? '?still=1' : props.shelf && prefetched ? '?prefetch=1' : ''
    const response = await fetch(props.url + query, { signal: controller.signal })
    if (!response.ok) {
      reportFailure(response.headers.get('X-Ucm-Page-Error') === 'unsupported' ? unsupported : '无法读取图片')
      return
    }
    still = firstFrame || response.headers.get('X-Ucm-First-Frame') === '1'
    if (props.shelf) imageId = response.headers.get('X-Image-Id') ?? ''
    data.value = await response.blob()
    confirmed = Date.now()
  } catch {
    reportFailure('无法读取图片')
  }
}
load()

// Check an old cached page only when it re-enters the viewport. Visible
// images keep playing, and success reuses the bytes already in this window.
if (props.shelf) watch(() => props.active, async active => {
  const blob = data.value
  const age = Date.now() - confirmed
  if (!active || !blob || (age >= 0 && age < 30_000)) return
  data.value = undefined
  emit('loading')
  try {
    const response = await fetch(props.url + '?check=1', { signal: controller.signal })
    if (response.ok) {
      confirmed = Date.now()
      data.value = blob
      return
    }
  } catch { /* A failed check must never reveal stale bytes. */ }
  if (!controller.signal.aborted) emit('failed', '无法读取图片')
})

function failed(event: Event) {
  if (event.currentTarget !== image.value) return
  if (still || data.value?.type === 'image/jpeg') return reportFailure(unsupported)
  data.value = undefined
  load(true)
}

// A hidden <img> can consume a finite animation's only loop. Store just
// its bytes until visible, creating a fresh URL every time it enters.
watchEffect(onCleanup => {
  const blob = data.value
  if (!blob) return
  if (!(blob.type === 'image/jpeg' ? props.decode : props.active)) {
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
  emit('ready', still, img.naturalHeight / img.naturalWidth, imageId)
}
</script>

<template>
  <img v-if="src" v-show="visible" ref="image" :key="src" :src="src" :alt="'第 ' + page + ' 页'"
       class="pointer-events-none block size-full bg-white object-contain" draggable="false"
       @load="loaded" @error="failed">
</template>
