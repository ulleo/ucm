<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import FetchTagsButton from './FetchTagsButton.vue'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ disabled: boolean; noTarget?: boolean; noDownload?: boolean }>()
const missingScanPaths = computed(() => props.noTarget && props.noDownload)
defineEmits<{ verify: []; open: []; restore: []; webp: []; restoreWebp: [] }>()
const expanded = ref(false)
const tools = ref<HTMLElement>()
const trigger = ref<HTMLButtonElement>()

function show(open: boolean) {
  expanded.value = open
  trigger.value?.focus()
}

function outside(event: Event) {
  if (!tools.value?.contains(event.target as Node)) expanded.value = false
}

watch(expanded, (open, _, onCleanup) => {
  if (!open) return
  document.addEventListener('pointerdown', outside)
  document.addEventListener('focusin', outside)
  onCleanup(() => {
    document.removeEventListener('pointerdown', outside)
    document.removeEventListener('focusin', outside)
  })
})
watch(() => props.disabled, () => { expanded.value = false })
</script>

<template>
  <div ref="tools" class="relative" @keydown.esc="show(false)">
    <button ref="trigger" :disabled="disabled" aria-controls="library-tools" :aria-expanded="expanded"
            title="从 CBZ 恢复、WebP 转换与还原、深度扫描、补全标签、只读打开" class="hover:bg-slate-100 aria-expanded:bg-slate-100"
            @click="show(!expanded)">
      更多工具 <UiIcon name="down" class="size-3.5" />
    </button>
    <div v-show="expanded" id="library-tools" role="group" aria-label="更多工具"
         class="absolute top-full right-0 z-30 mt-2 max-h-[calc(100dvh-5rem)] w-60 overflow-auto rounded-xl border border-slate-200 bg-white p-1.5 shadow-lg"
         @click.capture="show(false)">
      <button :disabled="disabled || noTarget" @click="$emit('restore')">
        <UiIcon name="library" /><span>从 CBZ 恢复<span class="mt-0.5 block text-xs font-normal text-slate-500">{{ noTarget ? '请先在设置中选择目标目录' : '扫描目标书库，补录工作库记录' }}</span></span>
      </button>
      <button :disabled="disabled || noTarget" @click="$emit('webp')"
              :title="noTarget ? '请先在设置中选择目标目录' : '盘点已登记的 CBZ，可先试转再确认替换'">
        <UiIcon name="box" />转换为 WebP
      </button>
      <button :disabled="disabled || noTarget" aria-haspopup="dialog" @click="$emit('restoreWebp')"
              :title="noTarget ? '请先在设置中选择目标目录' : '选择 .cbz.bak 备份，还原单本 CBZ 和工作库登记'">
        <UiIcon name="restore" />还原 WebP 转换备份
      </button>
      <hr class="my-1 border-slate-100">
      <button :disabled="disabled || missingScanPaths" aria-haspopup="dialog" @click="$emit('verify')"
              :title="noTarget ? undefined : '逐本核验 EhViewer 和本地漫画已登记的 CBZ，耗时较长'">
        <UiIcon name="check" /><span>深度扫描<span v-if="missingScanPaths" class="mt-0.5 block text-xs font-normal">请先设置目标目录或 EhViewer 下载目录</span></span>
      </button>
      <FetchTagsButton :disabled="disabled"><UiIcon name="tag" />补全标签 <span class="ml-auto text-xs text-slate-500">联网</span></FetchTagsButton>
      <hr class="my-1 border-slate-100">
      <button :disabled="disabled" @click="$emit('open')"><UiIcon name="folder" />只读打开…</button>
    </div>
  </div>
</template>

<style scoped>
#library-tools :deep(button) {
  width: 100%;
  justify-content: start;
  text-align: left;
  border: 0;
  padding: 0.55rem 0.75rem;
  gap: 0.65rem;
}
#library-tools :deep(button:hover) { background: var(--color-teal-50); }
#library-tools :deep(svg) { color: var(--color-slate-500); }
</style>
