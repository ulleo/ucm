<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { Events, Window } from '@wailsio/runtime'
import { adjacentBook, currentBook, pageUrl, type Reading } from './reader'
import MangaReader, { plainReaderKey } from './MangaReader.vue'

const book = ref<Reading>()
const error = ref('')
const fullscreen = ref(false)
const switching = ref(false)
const switchError = ref('')
let request = 0

async function load() {
  const id = ++request
  error.value = ''
  switchError.value = ''
  switching.value = !!book.value
  try {
    const result = await currentBook()
    if (id !== request) return
    book.value = result ?? undefined
    if (!result) error.value = '漫画已关闭，请从漫画或系列详情重新打开。'
  } catch {
    if (id !== request) return
    book.value = undefined
    error.value = '无法加载漫画，请重试。'
  } finally {
    if (id === request) switching.value = false
  }
}

async function adjacent(direction: -1 | 1) {
  if (!book.value || switching.value) return
  const id = ++request
  switching.value = true
  switchError.value = ''
  try {
    const result = await adjacentBook(book.value.id, direction)
    if (id === request) book.value = result
  } catch (cause) {
    if (id !== request) return
    switchError.value = cause instanceof Error ? cause.message : '无法打开相邻漫画，请重试。'
  } finally {
    if (id === request) switching.value = false
  }
}

async function keydown(event: KeyboardEvent) {
  if ((event.key !== 'Escape' && event.key !== 'Enter') || event.defaultPrevented || !plainReaderKey(event)) return
  if (event.key === 'Enter' && event.target instanceof HTMLButtonElement) {
    if (event.repeat) event.preventDefault()
    return
  }
  if (event.key === 'Enter' && !book.value) return
  event.preventDefault()
  if (event.repeat) return
  if (event.key === 'Enter') return Window.ToggleFullscreen()
  if (await Window.IsFullscreen()) await Window.UnFullscreen()
  else await Window.Close()
}

// Subscribe before the initial snapshot so an open during startup cannot get lost.
const off = [
  Events.On('ucm:reader-changed', load),
  Events.On('common:WindowFullscreen', () => { fullscreen.value = true }),
  Events.On('common:WindowUnFullscreen', () => { fullscreen.value = false }),
]
onMounted(() => window.addEventListener('keydown', keydown))
onUnmounted(() => {
  window.removeEventListener('keydown', keydown)
  off.forEach(unsubscribe => unsubscribe())
})
Window.IsFullscreen().then(value => { fullscreen.value = value })
load()
</script>

<template>
  <MangaReader v-if="book" :book-id="book.id" :title="book.title" :total="book.total" :source="book.source"
               :page-url="page => pageUrl(book!.id, page)" :fullscreen="fullscreen"
               :previous="book.previous" :next="book.next"
               :switching="switching" :switch-error="switchError"
               @adjacent="adjacent" @toggle-fullscreen="Window.ToggleFullscreen()" />
  <main v-else class="flex h-screen items-center justify-center gap-3 bg-[#101114] text-sm text-slate-300">
    <template v-if="error">
      <p role="alert">{{ error }}</p>
      <button class="primary" @click="load">重试</button>
    </template>
    <p v-else role="status">正在打开漫画…</p>
  </main>
</template>
