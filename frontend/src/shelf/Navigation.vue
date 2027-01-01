<script setup lang="ts">
import { ref, watch } from 'vue'
import Icon from './ShelfIcon.vue'
import type { Host } from './api'

defineProps<{ organizer?: boolean; remote?: boolean; host?: Host; offline?: boolean; busy?: boolean }>()
const emit = defineEmits<{ organize: []; shelf: []; source: [remote: boolean]; connect: []; about: [opener: HTMLButtonElement] }>()
const open = ref(false)
const chooser = ref<HTMLElement>()
function dismiss(event: FocusEvent) {
  if (!chooser.value?.contains(event.relatedTarget as Node)) open.value = false
}
function outside(event: PointerEvent) {
  // Let the shelf consume a side button as a single dismissal on mousedown.
  if (event.button === 3 || event.button === 4 || event.buttons === 8 || event.buttons === 16) return
  if (!chooser.value?.contains(event.target as Node)) open.value = false
}
function escape(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.isComposing) return
  event.preventDefault()
  event.stopPropagation()
  open.value = false
}
watch(open, (show, _, onCleanup) => {
  if (!show) return
  document.addEventListener('pointerdown', outside)
  document.addEventListener('keydown', escape, true)
  onCleanup(() => {
    document.removeEventListener('pointerdown', outside)
    document.removeEventListener('keydown', escape, true)
  })
})
function choose(remote: boolean) {
  open.value = false
  emit('source', remote)
}
</script>

<template>
  <nav class="ucm-navigation" aria-label="使用模式">
    <button type="button" class="logo" title="关于 UCM" aria-label="关于 UCM" aria-haspopup="dialog"
            @click="emit('about', $event.currentTarget as HTMLButtonElement)">
      <img src="/ucm.svg" alt=""><strong>ucm</strong>
    </button>
    <button :disabled="busy" :aria-pressed="!!organizer" @click="!organizer && emit('organize')">整理</button>
    <button :disabled="busy" :aria-pressed="!organizer" @click="organizer && emit('shelf')">书架</button>
    <div v-if="!organizer" ref="chooser" class="chooser toolbar-context" @focusout="dismiss" @click.stop>
      <button class="host-button" :title="remote ? host?.name : undefined" :disabled="busy" :aria-expanded="open" @click="open = !open">
        <Icon :name="remote ? 'monitor' : 'library'" :size="17"/>
        <span>{{ remote ? host?.name || '远程书库' : '本地书库' }}</span><i :class="{ offline }"/><Icon name="down" :size="15"/>
      </button>
      <div v-if="open" class="source-menu" @mousedown.prevent>
        <small>书架来源</small>
        <button @click="choose(false)"><Icon name="library"/>本地书库<Icon v-if="!remote" name="check"/></button>
        <button v-if="host?.id" @click="choose(true)"><Icon name="monitor"/><span>{{ host.name }}</span><Icon v-if="remote" name="check"/></button>
        <button @click="open = false; emit('connect')"><Icon name="settings"/>{{ host?.id ? '管理远程连接' : '连接远程书库' }}</button>
      </div>
    </div>
  </nav>
</template>

<style scoped>
.ucm-navigation, .logo, .ucm-navigation button { display:flex; align-items:center; white-space:nowrap; }
.ucm-navigation { height:100%; flex-shrink:0; gap:var(--toolbar-gap); }
.ucm-navigation .logo { gap:6px; padding:0; margin-right:6px; font-size:21px; line-height:28px; letter-spacing:-1px; }
.logo img { width:40px; height:40px; max-width:none; flex:none; margin-left:-4px; }
.ucm-navigation button { gap:8px; padding:0 10px; border-radius:8px; font-size:14px; line-height:20px; font-weight:500; }
.ucm-navigation > button[aria-pressed] { position:relative; width:50px; height:100%; padding:0; justify-content:center; font-size:15px; color:var(--muted); }
.ucm-navigation > button:hover, .ucm-navigation > button[aria-pressed=true] { color:var(--accent); }
.ucm-navigation > button[aria-pressed=true] { font-weight:650; }
.ucm-navigation > button[aria-pressed=true]::after { content:''; position:absolute; inset:auto 6px 0; height:3px; border-radius:3px; background:currentColor; }
.chooser { position:relative; }
.chooser .host-button { height:36px; padding:0 8px; }
.chooser button:hover, .host-button[aria-expanded=true] { background:var(--soft); }
.chooser span { overflow:hidden; text-overflow:ellipsis; max-width:145px; }
.host-button i { width:7px; height:7px; border-radius:50%; background:#20ac7e; }
.host-button .offline { background:#d69430; }
.source-menu { position:absolute; left:var(--toolbar-gap); top:calc(100% + 8px); z-index:70; background:var(--surface); border:1px solid var(--line); border-radius:12px; padding:7px; width:226px; box-shadow:var(--shadow); }
.source-menu small { display:block; color:var(--muted); margin:6px 10px; font-size:12px; }
.source-menu button { width:100%; justify-content:start; padding:10px; font-size:13px; }
.source-menu button :deep(svg:nth-of-type(2)) { margin-left:auto; color:var(--accent); }
.source-menu button:last-child { margin-top:6px; border-top:1px solid var(--line); }
@media (max-width:1020px) {
  .logo strong { display:none; }
  .chooser span { max-width:105px; }
}
</style>
