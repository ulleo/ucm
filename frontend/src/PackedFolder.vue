<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { PackedDir } from './library'
import { revealPacked, revealPackedGroup } from './settings'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ folders?: PackedDir[]; disabled: boolean; group?: boolean }>()
const folders = computed(() => props.folders ?? [])
const picker = ref<HTMLDialogElement>()
const opening = ref(false)
const folderDisabled = computed(() => props.disabled || opening.value || !folders.value.length)
const error = ref('')

function folderLabel(path: string) {
  return path.split(/[\\/]/).filter(Boolean).slice(-2).join(' / ') || path
}

watch([folders, () => props.disabled], () => {
  picker.value?.close()
  error.value = ''
})

async function openFolder(gid?: string) {
  if (folderDisabled.value) return
  error.value = ''
  if (!gid && folders.value.length > 1) {
    picker.value?.showModal()
    return
  }
  opening.value = true
  try {
    const open = props.group ? revealPackedGroup : revealPacked
    await open(gid ?? folders.value[0].gid)
    picker.value?.close()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '无法打开目录，请核对书库位置。'
  } finally {
    opening.value = false
  }
}
</script>

<template>
  <button class="packed-folder" aria-label="打开目标目录" :disabled="folderDisabled"
          :aria-haspopup="folders.length > 1 ? 'dialog' : undefined"
          :title="!folders.length ? '尚未打包，暂无目标目录' : folders.length === 1 ? '打开上次打包所在目录 · ' + folders[0].path : '选择要打开的目标目录'"
          @click="openFolder()">
    <UiIcon name="box" />目标目录
    <span v-if="folders.length > 1" class="min-w-4 rounded-md bg-slate-100 px-1 text-xs tabular-nums text-slate-600">{{ folders.length }}</span>
  </button>
  <p v-if="error && folders.length === 1" role="alert" class="order-last w-full px-2 text-xs text-rose-800">{{ error }}</p>
  <dialog v-if="folders.length > 1" ref="picker" aria-labelledby="packed-folder-title"
          class="m-auto w-lg max-w-[90vw] rounded-2xl bg-white p-5 text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <h2 id="packed-folder-title" class="text-lg font-semibold">选择目标目录</h2>
    <div class="my-3 max-h-[50vh] divide-y divide-slate-100 overflow-auto">
      <button v-for="folder in folders" :key="folder.gid" class="w-full justify-start gap-2 text-left hover:bg-slate-50"
              :disabled="folderDisabled" :aria-label="folder.path" @click="openFolder(folder.gid)">
        <UiIcon name="folder" class="text-teal-700" />
        <span class="min-w-0 flex-1 wrap-anywhere">
          {{ folderLabel(folder.path) }}
          <span class="mt-0.5 block text-xs leading-4 font-normal text-slate-500">{{ folder.path }}</span>
        </span>
        <UiIcon name="next" class="size-4 text-slate-400" />
      </button>
    </div>
    <p v-if="error" role="alert" class="mb-2 text-sm text-rose-800">{{ error }}</p>
    <div class="flex justify-end"><button class="secondary" autofocus @click="picker?.close()">取消</button></div>
  </dialog>
</template>

<style scoped>
button.packed-folder { gap: 4px; padding: 6px 7px; font-size: 13px; color: var(--color-slate-600); }
.packed-folder:enabled:hover { background: var(--soft); color: var(--ink); }
@container (width < 400px) {
  .packed-folder :deep(svg) { display: none; }
}
</style>
