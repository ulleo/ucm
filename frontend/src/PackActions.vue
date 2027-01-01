<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import UiIcon from './UiIcon.vue'

const props = defineProps<{
  disabled: boolean
  webpEnabled: boolean
  hint: string
  count?: number
  alignStart?: boolean
}>()
const emit = defineEmits<{ pack: [forceColor: boolean] }>()
const variant = computed(() => props.count === undefined ? 'secondary' : 'primary')
const optionsId = useId()
const group = ref<HTMLElement>()
const trigger = ref<HTMLButtonElement>()
const forceAction = ref<HTMLButtonElement>()
const position = ref<{ left?: string; right?: string; bottom?: string; top?: string }>()

function close() {
  position.value = undefined
}

function showOptions(keyboard = false) {
  if (props.disabled || !trigger.value || !group.value) return
  // Use the viewport so a scrolling detail header or footer cannot clip the menu.
  const rect = group.value.getBoundingClientRect()
  const offset = props.alignStart ? rect.left : window.innerWidth - rect.right
  const edge = `clamp(8px, ${offset}px, calc(100vw - 16rem - 8px))`
  const anchor = props.alignStart ? { left: edge } : { right: edge }
  const below = window.innerHeight - rect.bottom
  // Keep the series name visible above the menu when there is room below.
  const above = below < rect.top && (!props.alignStart || below < 180)
  position.value = above
    ? { ...anchor, bottom: `${window.innerHeight - rect.top + 6}px` }
    : { ...anchor, top: `${rect.bottom + 6}px` }
  trigger.value.focus({ preventScroll: true })
  if (keyboard && props.webpEnabled) nextTick(() => forceAction.value?.focus())
}

function dismiss(event: KeyboardEvent) {
  if (!position.value) return
  event.preventDefault()
  event.stopPropagation()
  close()
  trigger.value?.focus()
}

watch(() => props.disabled, close)
watch(position, (open, _, onCleanup) => {
  if (!open) return
  function outside(event: Event) {
    if (!group.value?.contains(event.target as Node)) close()
  }
  document.addEventListener('pointerdown', outside)
  document.addEventListener('focusin', outside)
  document.addEventListener('scroll', outside, true)
  window.addEventListener('resize', close)
  onCleanup(() => {
    document.removeEventListener('pointerdown', outside)
    document.removeEventListener('focusin', outside)
    document.removeEventListener('scroll', outside, true)
    window.removeEventListener('resize', close)
  })
})

function choose(forceColor: boolean) {
  close()
  if (!props.disabled && (!forceColor || props.webpEnabled)) emit('pack', forceColor)
}
</script>

<template>
  <div ref="group" class="inline-flex shrink-0" @keydown.esc="dismiss">
    <button :class="variant" class="pack-main" :disabled="disabled" :title="hint" @click="choose(false)">
      <slot />
    </button>
    <button ref="trigger" :class="variant" class="pack-options" :disabled="disabled" title="更多打包选项"
            aria-label="更多打包选项" :aria-expanded="!!position" :aria-controls="position ? optionsId : undefined"
            @click="position ? close() : showOptions()" @keydown.down.prevent="showOptions(true)" @keydown.up.prevent="showOptions(true)">
      <UiIcon name="down" class="size-3.5" :class="{ 'rotate-180': position }" />
    </button>
    <div v-if="position" :id="optionsId" :style="position" role="group" aria-label="打包选项"
         class="fixed z-30 w-64 rounded-xl border border-slate-200 bg-white p-1.5 shadow-lg">
      <button ref="forceAction" aria-label="强制转换打包" :aria-describedby="optionsId + '-hint'"
              class="force-action w-full text-left text-slate-800 enabled:hover:bg-teal-50"
              :disabled="!webpEnabled || disabled" @click="choose(true)">
        <UiIcon name="box" class="mt-0.5 text-teal-700" />
        <span>强制转换打包<template v-if="count !== undefined"> · {{ count }} 本</template>
          <span :id="optionsId + '-hint'" class="mt-1 block text-xs leading-5 font-normal text-slate-600">
            <template v-if="webpEnabled">
              <span v-if="count !== undefined" class="block text-amber-800">已入库的也会重打并替换原包。</span>
              仅本次尝试将色彩或位深不兼容的静图转为 WebP，可能导致偏色、明暗变化和精度损失。需要可读原件。
            </template>
            <template v-else>请先在设置中开启「转换图片为 WebP」。</template>
          </span>
        </span>
      </button>
    </div>
  </div>
</template>

<style scoped>
.pack-main { border-top-right-radius: 0; border-bottom-right-radius: 0; }
.pack-options {
  padding-inline: 0.5rem;
  border-left: 0;
  border-top-left-radius: 0;
  border-bottom-left-radius: 0;
}
.pack-options.primary { border-left: 1px solid rgb(255 255 255 / 30%); }
.pack-options.primary[aria-expanded="true"] { background: var(--color-teal-800); }
.pack-options.secondary[aria-expanded="true"] { background: var(--color-slate-100); }
.force-action { align-items: start; gap: 0.625rem; padding: 0.5rem 0.625rem; }
.force-action:focus-visible {
  background: var(--color-teal-50);
  outline: 1px solid #5988bd;
  outline-offset: -1px;
}
.force-action:disabled { opacity: 1; color: var(--color-slate-400); }
</style>
