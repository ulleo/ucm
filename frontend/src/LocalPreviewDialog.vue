<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import LocalScan from './LocalScan.vue'
import { localPreviewResult, startLocalApply, type LocalChoice, type LocalPreview } from './local'
import { useTasks } from './tasks'

const props = defineProps<{ task: string }>()
const emit = defineEmits<{ detail: [gid: string] }>()
const { start, progress, running } = useTasks()!
const dialog = ref<HTMLDialogElement>()
const scan = ref<InstanceType<typeof LocalScan>>()
const preview = shallowRef<LocalPreview>()
const busy = ref('')
const error = ref('')

async function load() {
  busy.value = '正在读取预览…'
  error.value = ''
  try {
    preview.value = await localPreviewResult(props.task)
    await nextTick()
    dialog.value?.querySelector('h2')?.focus()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '读取预览失败，请重新扫描。'
  } finally {
    busy.value = ''
  }
}

function open() {
  if (running.value || busy.value) return
  dialog.value?.showModal()
  if (!preview.value) void load()
}

function showDetail(gid: string) {
  if (busy.value) return
  // Keep the preview mounted so returning restores the pending choices.
  dialog.value?.close()
  emit('detail', gid)
}

function cancel() {
  if (busy.value) return
  dialog.value?.close()
  preview.value = undefined
  error.value = ''
}

function apply(choices: LocalChoice[]) {
  if (!preview.value || !choices.length || busy.value || running.value) return
  const { source, token } = preview.value
  error.value = ''
  busy.value = '正在启动后台复核…'
  start(async () => {
    try {
      const id = await startLocalApply(source.id, token, choices)
      // Keep the review mounted so a failed verification retains the user's edits.
      dialog.value?.close()
      return id
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : '无法启动后台复核。'
      throw cause
    } finally {
      busy.value = ''
    }
  })
}

watch(progress, task => {
  if (task?.phase === 'local_apply' && task.status === 'failed') error.value = task.message
})

defineExpose({ open })
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <dialog ref="dialog" role="dialog" aria-labelledby="local-heading" @cancel.prevent="scan ? scan.cancel() : cancel()"
          class="m-auto w-[calc(100vw-2rem)] max-w-5xl rounded-2xl bg-white text-sm text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <LocalScan v-if="preview" ref="scan" :preview="preview" :busy="busy" :error="error" @cancel="cancel" @apply="apply" @detail="showDetail" />
    <div v-else class="space-y-3 p-6">
      <h2 id="local-heading" class="text-lg font-semibold">扫描预览</h2>
      <p v-if="busy" role="status">{{ busy }}</p>
      <template v-else-if="error">
        <p role="alert" class="text-rose-800 wrap-anywhere">{{ error }}</p>
        <div class="flex justify-end gap-3">
          <button class="secondary" @click="cancel">关闭</button>
          <button class="primary" @click="load">重新读取</button>
        </div>
      </template>
    </div>
  </dialog>
</template>
