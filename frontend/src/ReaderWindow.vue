<script setup lang="ts">
import { onMounted, onUnmounted, ref, shallowRef, computed } from 'vue'
import { Events, Window } from '@wailsio/runtime'
import { autoStrip, currentBook, pageUrl, type ChapterTarget } from './reader'
import { readerChapters, type Chapter, type ReaderChapters } from './readerChapters'
import MangaReader from './MangaReader.vue'
import { openingMode, shortcut, type Mode } from './readerPreferences'

const chapters = shallowRef<ReaderChapters>()
const book = computed(() => chapters.value?.current.value)
// The reading window owns the mode, even when another cover replaces its pages.
const mode = ref<Mode>()
const detected = ref(false)
const startAtEnd = ref(false)
const error = ref('')
const updatedSession = ref('')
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
    if (result?.id === updatedSession.value) return
    if (result) updatedSession.value = ''
    startAtEnd.value = false
    if (result && mode.value === undefined) {
      mode.value = openingMode(result.key)
      if (result.shelf) detected.value = result.shelf.strip
      else if (result.key) autoStrip(result.id).then(strip => { detected.value = strip }, () => {})
    }
    chapters.value = result ? readerChapters(result) : undefined
    if (!result) error.value = '漫画已关闭，请从漫画或系列详情重新打开。'
  } catch {
    if (id !== request) return
    chapters.value = undefined
    error.value = '无法加载漫画，请重试。'
  } finally {
    if (id === request) switching.value = false
  }
}

async function adjacent(target: ChapterTarget, from?: Chapter) {
  if (!chapters.value || !book.value || switching.value) return
  const id = ++request
  switching.value = true
  switchError.value = ''
  try {
    const result = await chapters.value.prepare(from ?? book.value, target === 'next' ? 1 : -1, () => id === request)
    if (id !== request || !chapters.value) return
    startAtEnd.value = target === 'previousEnd'
    chapters.value.focus(result)
  } catch (cause) {
    if (id !== request) return
    switchError.value = cause instanceof Error ? cause.message : '无法打开相邻漫画，请重试。'
  } finally {
    if (id === request) switching.value = false
  }
}

async function keydown(event: KeyboardEvent) {
  if (event.defaultPrevented || shortcut(event) !== 'Esc') return
  event.preventDefault()
  if (event.repeat) return
  if (await Window.IsFullscreen()) await Window.UnFullscreen()
  else await Window.Close()
}

// Subscribe before the initial snapshot so an open during startup cannot get lost.
const off = [
  Events.On('ucm:reader-changed', load),
  Events.On('ucm:shelf-reader-updated', event => {
    // The event can arrive after a different book has taken over the same
    // native window. Unmount this run only, cancelling images and preloads.
    if (!book.value?.shelf || !chapters.value || chapters.value.session !== event.data) return
    updatedSession.value = chapters.value.session
    chapters.value = undefined
  }),
  Events.On('common:WindowFullscreen', () => { fullscreen.value = true }),
  Events.On('common:WindowUnFullscreen', () => { fullscreen.value = false }),
]
onMounted(() => window.addEventListener('keydown', keydown))
onUnmounted(() => {
  request++
  window.removeEventListener('keydown', keydown)
  off.forEach(unsubscribe => unsubscribe())
})
Window.IsFullscreen().then(value => { fullscreen.value = value })
load()
</script>

<template>
  <MangaReader v-if="book && chapters" :key="chapters.session" :chapters="chapters" :book-id="book.id" v-model:mode="mode"
               :auto-strip="detected" :start-at-end="startAtEnd"
               :title="book.title" :total="book.total" :source="book.source"
               :page-url="page => pageUrl(book!.id, page)" :fullscreen="fullscreen"
               :previous="book.previous" :next="book.next"
               :switching="switching" :switch-error="switchError"
               @adjacent="adjacent" @toggle-fullscreen="Window.ToggleFullscreen()" />
  <main v-else class="flex h-screen items-center justify-center gap-3 bg-black text-sm text-slate-300">
    <template v-if="updatedSession">
      <p role="alert">漫画已更新，请从书架重新打开。</p>
      <button class="primary" @click="Window.Close()">关闭</button>
    </template>
    <template v-else-if="error">
      <p role="alert">{{ error }}</p>
      <button class="primary" @click="load">重试</button>
    </template>
    <p v-else role="status">正在打开漫画…</p>
  </main>
</template>
