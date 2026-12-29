<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { useLibraryViews } from './editor'
import ListPager from './ListPager.vue'
import ListSort from './ListSort.vue'
import { listPageSize, orderedItems, useListPage, type ListOrder } from './listView'
import { detectSeries, applyDetectedSeries, type SeriesPreview } from './series'

const props = defineProps<{ gids: string[]; selected: boolean }>()
const emit = defineEmits<{ done: [] }>()
const { refresh, canWrite } = useLibraryViews()
const feedback = ref('')
const choices = ref<{ target: number | ''; name: string }[]>([])
let scope: string[]
const dialog = ref<HTMLDialogElement>()
const preview = ref<SeriesPreview>()
const error = ref('')
const busy = ref(false)
const fields = [
  { key: 'name', label: '系列名称' }, { key: 'target_folder', label: '目标分组' }, { key: 'count', label: '本数' },
]
const order = ref<ListOrder>({ key: '', descending: false })
// Decisions are positional in the original preview, even after sorting and paging.
const groups = computed(() => orderedItems(
  preview.value?.groups.map((group, index) => ({ group, index })) ?? [], order.value,
  ({ group }, key) => {
    if (key === 'count') return group.members.length
    return key === 'target_folder' ? group.target_folder : group.name
  },
))
const { page, pages, visible, list: content } = useListPage(groups, order)

function bookList(key: 'singles' | 'skipped', label: string) {
  const order = ref<ListOrder>({ key: '', descending: false })
  const items = computed(() => orderedItems(preview.value?.[key] ?? [], order.value, book => book.title))
  return reactive({ key, label, order, ...useListPage(items, order) })
}
const bookLists = [bookList('singles', '独立作品'), bookList('skipped', '已跳过作品')]

async function detect() {
  busy.value = true
  error.value = feedback.value = ''
  scope = [...props.gids]
  try {
    const data = await detectSeries(scope)
    order.value = { key: '', descending: false }
    for (const list of bookLists) list.order = { key: '', descending: false }
    choices.value = data.groups.map(group => ({
      target: group.candidates.length > 1 ? '' : group.candidates[0]?.id ?? 0,
      name: group.name,
    }))
    preview.value = {
      ...data,
      groups: data.groups.map(group => ({
        ...group,
        members: [...group.members].sort((a, b) => (a.chapter_order ?? 0) - (b.chapter_order ?? 0)),
      })),
    }
    await nextTick()
    dialog.value?.showModal()
  } catch (cause) {
    preview.value = undefined
    error.value = cause instanceof Error ? cause.message : '无法识别系列，请重试。'
  } finally {
    busy.value = false
  }
}

function cancel() {
  if (busy.value) return
  preview.value = undefined
  error.value = ''
}

function invalid(index: number, message: string): never {
  const position = groups.value.findIndex(row => row.index === index)
  page.value = Math.floor(position / listPageSize) + 1
  const control = choices.value[index].target === 0 ? 'input' : 'select'
  nextTick(() => content.value?.querySelector<HTMLElement>(`[data-group="${index}"] ${control}`)?.focus())
  throw new Error(message)
}

async function apply() {
  if (!canWrite.value || busy.value || !preview.value) return
  busy.value = true
  error.value = ''
  try {
    const decisions = preview.value.groups.map((group, i) => {
      const { target, name } = choices.value[i]
      if (target === '') invalid(i, '请选择要加入的系列，或改名新建。')
      if (target) return { existing_id: target }
      const clean = name.trim()
      if (!clean || [...clean].length > 256) invalid(i, '系列名称须为 1–256 个字符。')
      if (group.candidates.length > 1 && clean === group.name) invalid(i, '请选择具体系列或改名新建。')
      return { new_name: clean }
    })
    const { created, linked } = await applyDetectedSeries(scope, preview.value.token, decisions)
    preview.value = undefined
    feedback.value = `已创建 ${created} 个系列，关联 ${linked} 本漫画。`
    emit('done')
    await refresh()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '应用系列失败，请重试。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <button class="secondary" :disabled="!canWrite || busy || !gids.length" @click="detect">
    识别系列 · {{ selected ? '所选' : '本目录' }}
  </button>
  <p v-if="feedback" role="status" class="w-full text-teal-800">{{ feedback }}</p>
  <p v-if="error && !preview" role="alert" class="w-full text-rose-800">{{ error }}</p>
  <dialog v-if="preview" ref="dialog" aria-label="系列识别预览" @cancel.prevent="cancel"
    class="m-auto w-xl max-w-[90vw] rounded-xl bg-white p-5 text-slate-800 shadow-xl backdrop:bg-slate-900/40">
    <h3 class="text-base font-semibold">系列识别预览</h3>
    <div v-if="preview.groups.length" class="mt-2 flex flex-wrap items-center justify-between gap-2">
      <ListSort v-model="order" :fields="fields" :disabled="busy" label="系列识别" />
      <ListPager v-if="pages > 1" :page="page" :pages="pages" :disabled="busy" label="系列识别" @change="page = $event" />
    </div>
    <div ref="content" class="my-4 max-h-[56vh] space-y-3 overflow-y-auto wrap-anywhere">
      <p v-if="!preview.groups.length">未识别到系列</p>
      <div v-for="{ group, index: i } in visible" :key="i" :data-group="i" class="space-y-2 rounded-lg border border-slate-200 p-3">
        <p class="font-medium">{{ group.name }} · {{ group.target_folder || '未分组' }} · {{ group.members.length }} 本</p>
        <select v-if="group.candidates.length" v-model="choices[i].target" :disabled="busy"
          :aria-label="group.name + '的候选系列'" class="w-full rounded-lg border border-slate-300 p-2">
          <option value="" disabled>请选择同目录的系列</option>
          <option v-for="item in group.candidates" :key="item.id" :value="item.id">
            加入 #{{ item.id }} · {{ item.name }}
          </option>
          <option :value="0">改名新建</option>
        </select>
        <label v-if="choices[i].target === 0" class="block text-slate-600">
          新系列名称
          <input v-model="choices[i].name" :disabled="busy" aria-label="新系列名称"
            class="mt-1 w-full rounded-lg border border-slate-300 p-2 text-slate-800">
        </label>
        <p v-for="book in group.members" :key="book.gid" class="text-slate-600">
          <span v-if="book.chapter" class="mr-2 text-teal-800">{{ book.is_special ? 'SP' : 'Ch.' }}{{ book.chapter }}</span>{{ book.title }}
        </p>
      </div>
      <template v-for="list in bookLists" :key="list.key">
        <details v-if="preview[list.key].length">
          <summary class="cursor-pointer">{{ list.key === 'singles' ? '独立作品 ·' : '已在系列中，跳过' }} {{ preview[list.key].length }} 本</summary>
          <div class="my-2 flex flex-wrap items-center justify-between gap-2">
            <ListSort v-model="list.order" :fields="[{ key: 'title', label: '漫画标题' }]" :disabled="busy" :label="list.label" />
            <ListPager v-if="list.pages > 1" :page="list.page" :pages="list.pages" :disabled="busy" :label="list.label" @change="list.page = $event" />
          </div>
          <p v-for="book in list.visible" :key="book.gid" class="pl-4 text-slate-600">{{ book.title }}</p>
        </details>
      </template>
    </div>
    <p v-if="error" role="alert" class="mb-3 text-rose-800">{{ error }}</p>
    <div class="flex items-center justify-end gap-2">
      <p v-if="pages > 1" class="mr-auto text-xs text-slate-600">确认后应用全部 {{ preview.groups.length }} 个系列</p>
      <button class="secondary" :disabled="busy" @click="cancel">取消</button>
      <button v-if="preview.groups.length" class="primary" :disabled="!canWrite || busy" @click="apply">确认应用</button>
    </div>
  </dialog>
</template>
