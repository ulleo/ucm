<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useLibraryViews } from './editor'
import PackActions from './PackActions.vue'
import type { Series } from './series'
import { revealPacked } from './settings'
import { startBatchPack, startBatchRepack } from './taskApi'
import { useTasks } from './tasks'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ series: Series; loading: boolean }>()
const { canWrite, hasTarget, webPEnabled } = useLibraryViews()
const tasks = useTasks()
const gids = computed(() => props.series.members
  .filter(book => book.target_folder && book.target_folder !== '_unknown')
  .map(book => book.gid))
const disabled = computed(() => props.loading || !tasks || !canWrite.value || !hasTarget() || !gids.value.length)
const packHint = computed(() => {
  if (!hasTarget()) return '请先在设置中选择目标目录'
  if (!gids.value.length) return '请先将系列成员分组'
  return `打包全系列已分组的 ${gids.value.length} 本，跳过已入库且核验通过的作品`
})
const folders = computed(() => props.series.packed_dirs ?? [])
const picker = ref<HTMLDialogElement>()
const opening = ref(false)
const folderDisabled = computed(() => props.loading || !canWrite.value || opening.value || !folders.value.length)
const error = ref('')

function folderLabel(path: string) {
  return path.split(/[\\/]/).filter(Boolean).slice(-2).join(' / ') || path
}

watch([() => props.series, canWrite], () => {
  picker.value?.close()
  error.value = ''
})

function pack(forceColor: boolean) {
  if (disabled.value || (forceColor && !webPEnabled())) return
  const books = gids.value
  tasks?.start(() => forceColor ? startBatchRepack(books, true) : startBatchPack(books))
}

async function openFolder(gid?: string) {
  if (folderDisabled.value) return
  error.value = ''
  if (!gid && folders.value.length > 1) {
    picker.value?.showModal()
    return
  }
  opening.value = true
  try {
    await revealPacked(gid ?? folders.value[0].gid)
    picker.value?.close()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '无法打开目标目录，请核对书库位置。'
  } finally {
    opening.value = false
  }
}
</script>

<template>
  <div class="series-packing mt-2.5 flex flex-wrap items-center gap-2">
    <PackActions align-start :disabled="disabled" :count="gids.length" :webp-enabled="webPEnabled()" :hint="packHint" @pack="pack">
      <UiIcon name="box" class="size-4" />打包系列
    </PackActions>
    <button class="secondary" aria-label="打开目标目录" :disabled="folderDisabled"
            :aria-haspopup="folders.length > 1 ? 'dialog' : undefined"
            :title="!folders.length ? '系列尚无已登记的打包目录' : folders.length === 1 ? folders[0].path : '选择要打开的打包目录'"
            @click="openFolder()">
      <UiIcon name="folder" class="size-4" />目标目录
      <span v-if="folders.length > 1" class="text-xs tabular-nums text-slate-500">{{ folders.length }}</span>
    </button>
  </div>
  <p v-if="gids.length !== series.members.length" class="mt-1 text-xs text-amber-800">
    {{ series.members.length - gids.length }} 本未分组，不参与打包。
  </p>
  <p v-if="error && folders.length === 1" role="alert" class="mt-1 text-xs text-rose-800">{{ error }}</p>
  <dialog v-if="folders.length > 1" ref="picker" aria-labelledby="series-folder-title"
          class="m-auto w-lg max-w-[90vw] rounded-2xl bg-white p-5 text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <h2 id="series-folder-title" class="text-lg font-semibold">选择目标目录</h2>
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
.series-packing :deep(button:not(.force-action)) { font-size: 0.8125rem; min-height: 2rem; }
@container (width < 430px) {
  .series-packing { gap: 0.375rem; }
  .series-packing :deep(button:not(.force-action)) { padding-inline: 0.5rem; }
}
</style>
