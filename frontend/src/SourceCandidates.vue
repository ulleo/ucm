<script setup lang="ts">
import { computed, ref } from 'vue'
import ListPager from './ListPager.vue'
import ListSort from './ListSort.vue'
import { orderedItems, useListPage, type ListOrder } from './listView'
import { confirmSource, type SourceCandidate } from './taskApi'

const props = defineProps<{ candidates: SourceCandidate[]; disabled: boolean }>()
const emit = defineEmits<{ connected: [] }>()
const dialog = ref<HTMLDialogElement>()
const selected = ref<SourceCandidate>()
const connected = ref(new Set<string>())
const busy = ref(false)
const error = ref('')
const fields = [
  { key: 'gid', label: 'GID' }, { key: 'source_path', label: '原件路径' },
  { key: 'reason', label: '原因' }, { key: 'connected', label: '接回状态' },
]
const order = ref<ListOrder>({ key: '', descending: false })
const ordered = computed(() => orderedItems(props.candidates, order.value, (source, key) => {
  if (key === 'connected') return connected.value.has(source.gid)
  if (key === 'source_path') return source.source_path
  return key === 'reason' ? source.reason : source.gid
}))
const { page, pages, visible } = useListPage(ordered, order)

function review(candidate: SourceCandidate) {
  selected.value = candidate
  error.value = ''
  dialog.value?.showModal()
}

async function connect() {
  const candidate = selected.value
  if (!candidate || props.disabled || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await confirmSource(candidate)
    connected.value.add(candidate.gid)
    dialog.value?.close()
    emit('connected')
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '接回原件失败，请重新扫描。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <details open class="mt-1 text-amber-900">
    <summary class="cursor-pointer">发现 {{ candidates.length }} 本候选原件 · 已接回 {{ connected.size }} 本</summary>
    <div class="flex flex-wrap items-center gap-2 py-1 text-slate-700">
      <ListSort v-model="order" :fields="fields" label="候选原件" />
      <ListPager v-if="pages > 1" :page="page" :pages="pages" label="候选原件" @change="page = $event" />
    </div>
    <ul class="divide-y divide-amber-100 text-xs leading-5">
      <li v-for="source in visible" :key="source.gid" class="flex items-center gap-3 py-1">
        <div class="min-w-0 flex-1 wrap-anywhere">
          <p class="select-text text-slate-800">{{ source.gid }} · {{ source.source_path }}</p>
          <p>{{ source.reason }}</p>
        </div>
        <span v-if="connected.has(source.gid)" class="text-teal-800">已接回</span>
        <button v-else class="secondary shrink-0 py-1" :disabled="disabled" @click="review(source)">核对原件</button>
      </li>
    </ul>
  </details>
  <dialog ref="dialog" aria-labelledby="source-heading" aria-describedby="source-description"
          class="m-auto w-full max-w-md rounded-2xl bg-white p-6 text-slate-800 shadow-xl backdrop:bg-slate-950/30"
          @cancel="busy && $event.preventDefault()">
    <h2 id="source-heading" class="text-xl font-semibold">接回原件 · {{ selected?.gid }}</h2>
    <div id="source-description" class="my-4 space-y-2 leading-6 wrap-anywhere">
      <p class="select-text">{{ selected?.source_path }}</p>
      <p class="text-amber-900">{{ selected?.reason }}</p>
      <p>接回后会保留整理资料。下次重新打包时会使用这个目录中的图片和附件，可能改变原 CBZ 的内容。</p>
      <p v-if="error" role="alert" class="text-rose-800">{{ error }}</p>
    </div>
    <div class="flex justify-end gap-3">
      <button class="secondary" autofocus :disabled="busy" @click="dialog?.close()">取消</button>
      <button class="primary" :disabled="busy || disabled" @click="connect">{{ busy ? '接回中…' : '确认接回' }}</button>
    </div>
  </dialog>
</template>
