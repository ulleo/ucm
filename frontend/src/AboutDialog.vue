<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { Browser } from '@wailsio/runtime'
import { appVersion } from './settings'
import { focusItem } from './shelf/focus'
import Icon from './shelf/ShelfIcon.vue'

const props = defineProps<{ opener: HTMLButtonElement; version?: string }>()
const emit = defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement>()
const localVersion = ref('…')
const unavailable = ref('')
const repository = 'https://github.com/ulleo/ucm'
const links = [
  { title: '项目主页', icon: 'network', url: repository, note: 'github.com/ulleo/ucm' },
  { title: '操作手册', icon: 'book', url: repository + '/blob/main/docs/operations.md' },
  { title: '反馈问题', icon: 'message', url: repository + '/issues' },
  { title: '开源许可', icon: 'check', url: repository + '/blob/main/LICENSE', note: 'GNU GPL v3' },
] as const

onMounted(async () => {
  dialog.value?.showModal()
  if (props.version !== undefined) return
  try { localVersion.value = await appVersion() }
  catch { localVersion.value = '未知' }
})
onBeforeUnmount(() => {
  dialog.value?.close()
  // WebKit may not have focused the clicked button before showModal().
  props.opener.focus({ preventScroll: true })
})

function move(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229 || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
  event.preventDefault()
  const buttons = Array.from(dialog.value!.querySelectorAll('button'))
  const current = buttons.findIndex(button => button === document.activeElement)
  // From the title, Down selects the first link and Up reaches the close button.
  const next = Math.max(0, current) + (event.key === 'ArrowDown' ? 1 : -1)
  focusItem(buttons[Math.max(0, Math.min(next, buttons.length - 1))])
}

async function visit(url: string) {
  unavailable.value = ''
  try { await Browser.OpenURL(url) }
  catch { unavailable.value = url }
}

function sideButton(event: MouseEvent) {
  if (event.button !== 3 && event.button !== 4 && event.buttons !== 8 && event.buttons !== 16) return
  event.preventDefault()
  emit('close')
}
</script>

<template>
  <dialog ref="dialog" aria-labelledby="about-title" @cancel.stop.prevent="emit('close')" @click.self="emit('close')"
          @keydown="move" @keydown.backspace.prevent="emit('close')" @mousedown="sideButton">
    <div class="sheet">
      <header>
        <h2 id="about-title" autofocus tabindex="-1">关于 UCM</h2>
        <button type="button" aria-label="关闭关于" title="关闭 (Esc)" @click="emit('close')"><Icon name="close" /></button>
      </header>
      <div class="identity">
        <img src="/ucm.svg" alt="" width="88" height="88">
        <div>
          <h3>ucm</h3>
          <p>ulleo Comic Manager</p>
        </div>
      </div>
      <p class="summary">在电脑上整理漫画，生成 CBZ 书库。用桌面书架阅读，或通过 ucm Viewer 在手机和电视上看漫画。</p>
      <dl>
        <div><dt>当前版本</dt><dd>{{ version ?? localVersion }}</dd></div>
        <div><dt>开发者</dt><dd>ulleo</dd></div>
      </dl>
      <nav aria-label="项目链接">
        <button v-for="item in links" :key="item.url" type="button" :title="item.url" @click="visit(item.url)">
          <Icon :name="item.icon" :size="17" />{{ item.title }}
          <small>{{ 'note' in item ? item.note : '' }}</small>
          <Icon name="external" :size="15" />
        </button>
      </nav>
      <p v-if="unavailable" role="alert">无法打开浏览器，请复制网址访问。<span>{{ unavailable }}</span></p>
    </div>
  </dialog>
</template>

<style scoped>
dialog {
  margin: auto;
  width: min(458px, 94vw);
  max-height: 94dvh;
  padding: 0;
  overflow: auto;
  border: 1px solid var(--line);
  border-radius: 18px;
  color: var(--ink);
  background: var(--surface);
  box-shadow: var(--shadow);
  font-size: 14px;
}
dialog::backdrop { background: #0c17295c; backdrop-filter: blur(4px); }
.sheet { padding: 16px 26px 22px; background: linear-gradient(150deg, var(--tint), transparent 38%); }
header, .identity, dl, nav button { display: flex; align-items: center; }
header { justify-content: space-between; }
h2 { font-size: 15px; font-weight: 650; outline: none; }
header button { width: 32px; height: 32px; padding: 0; margin-right: -8px; color: var(--muted); }
header button:hover, nav button:hover { background: var(--soft); color: var(--accent); }
dialog button:focus-visible {
  --focus-color: #4868b5;
  color: var(--focus-color);
  background: color-mix(in srgb, var(--focus-color) 9%, var(--surface));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--focus-color) 72%, var(--surface));
  outline: none;
}
.night dialog button:focus-visible { --focus-color: #a5c1ff; }
.identity { gap: 12px; margin: 12px 0 10px -8px; }
h3 { font-size: 32px; font-weight: 720; letter-spacing: -1.5px; line-height: 1.15; }
.identity p { margin-top: 4px; color: var(--accent); font-weight: 550; }
.summary { line-height: 1.75; }
dl { align-items: stretch; margin: 20px 0 14px; border-block: 1px solid var(--line); padding-block: 14px; }
dl div:first-child { flex: 1; }
dl div + div { width: 30%; border-left: 1px solid var(--line); padding-left: 20px; }
dt, small { color: var(--muted); font-size: 12px; }
dd { margin-top: 3px; font-weight: 550; user-select: text; overflow-wrap: anywhere; }
nav { margin-inline: -10px; }
nav button { gap: 12px; width: 100%; padding: 11px 10px; text-align: left; }
nav button :deep(svg:first-child) { color: var(--accent); }
nav button :deep(svg:last-child) { color: var(--muted); }
small { margin-left: auto; font-weight: 400; }
[role=alert] { padding-top: 10px; color: var(--danger); font-size: 13px; }
[role=alert] span { display: block; user-select: text; overflow-wrap: anywhere; }
@media (max-height: 570px) {
  .sheet { padding-block: 10px; }
  .identity { margin-block: 2px; }
  .identity img { width: 72px; }
  dl { margin: 10px 0 6px; padding-block: 8px; }
  nav button { padding-block: 8px; }
}
</style>
