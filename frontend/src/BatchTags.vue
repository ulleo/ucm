<script setup lang="ts">
import { computed, nextTick, reactive, ref, useId } from 'vue'
import { batchTagHeading, tagLabel, type Editor } from './editor'
import type { BatchTagEdit, TagKey } from './library'
import TagEditor from './TagEditor.vue'

const props = defineProps<{
  count: number
  disabled: boolean
  preview?: boolean
  apply: (edit: BatchTagEdit) => void | Promise<void>
}>()
const emit = defineEmits<{ open: [] }>()
const dialog = ref<HTMLDialogElement>()
const opened = ref(false)
const busy = ref(false)
const error = ref('')
const mode = ref<'append' | 'replace'>('append')
const modeName = useId()
const language = ref('')
const category = ref('')
const tags = ref<(TagKey & { display_name: string | null })[]>([])
const tagInputs = reactive(new Map<string, string>())
const namespace = ref('artist')
const pending = computed(() => tagInputs.get('')?.trim() ?? '')
const hasInput = computed(() => tags.value.length || pending.value || language.value.trim() || category.value.trim())

const addTag: Editor['addTag'] = tag => {
  if (!tag.namespace || !tag.name) {
    error.value = '请输入标签类型和名称。'
    return false
  }
  error.value = ''
  if (!tags.value.some(t => t.namespace === tag.namespace && t.name === tag.name)) {
    tags.value.push({ ...tag, display_name: tag.display_name ?? null })
  }
  return true
}
const session = { namespace, tagInputs, addTag }

async function open() {
  if (props.disabled || !props.count) return
  mode.value = 'append'
  namespace.value = 'artist'
  language.value = category.value = error.value = ''
  tags.value = []
  tagInputs.clear()
  emit('open')
  opened.value = true
  await nextTick()
  dialog.value?.showModal()
}

function close() {
  dialog.value?.close()
  opened.value = false
}

async function submit() {
  if (!hasInput.value || props.disabled || busy.value || !props.count) return
  if (pending.value && !addTag({ namespace: namespace.value.trim(), name: pending.value })) return
  tagInputs.clear()
  busy.value = true
  error.value = ''
  try {
    await props.apply({
      tags: tags.value.map(({ namespace, name }) => ({ namespace, name })),
      language: language.value.trim(), category: category.value.trim(), replace: mode.value === 'replace',
    })
    close()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '批量设置失败，请重试。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <button class="secondary" :disabled="disabled || !count" aria-haspopup="dialog"
          :title="preview ? '处理当前筛选内勾选的导入和重用资料项' : '为勾选的漫画设置标签、语言和分类'" @click="open">批量设置标签</button>
  <dialog v-if="opened" ref="dialog" aria-label="批量设置标签" @cancel.stop.prevent="!busy && close()"
          class="m-auto w-lg max-w-[92vw] rounded-xl bg-white text-sm text-slate-800 shadow-xl backdrop:bg-slate-950/35">
    <div class="p-5">
      <h2 class="text-lg font-semibold">批量设置标签 · {{ count }} 本</h2>
      <p class="mt-1 text-xs leading-5 text-slate-600">
        {{ preview ? '仅处理筛选内已勾选的导入和重用资料项，确认扫描结果后写入。' : '仅修改勾选的漫画，保留已保存的分组。没有指定分组的作品可能显示在其他目录。影响入库资料的修改需重新打包。' }}
      </p>
      <fieldset :disabled="busy || disabled" class="mt-4 min-w-0">
        <div class="flex gap-6" role="radiogroup" aria-label="设置方式">
          <label v-for="(label, value) in { append: '追加', replace: '替换' }" :key="value"
                 class="flex cursor-pointer items-center gap-2 font-medium">
            <input v-model="mode" type="radio" :name="modeName" :value="value" class="size-4 accent-teal-700">{{ label }}
          </label>
        </div>
        <p v-if="mode === 'append'" class="mt-1.5 text-xs leading-5 text-slate-600">保留已有标签，跳过重复项。语言和分类只填空值。</p>
        <p v-else class="mt-1.5 text-xs leading-5 text-amber-800">替换所填类型下的全部标签，包括手动标签。填入的语言和分类会覆盖原值。</p>
        <TagEditor :session="session" batch />
        <div v-if="tags.length" class="mt-2 flex flex-wrap gap-1.5">
          <button v-for="(tag, i) in tags" :key="i" :aria-label="'移除 ' + tag.namespace + ':' + tag.name"
                  class="max-w-full rounded-md bg-teal-50 px-2! py-1! text-xs! text-teal-800 hover:bg-teal-100" @click="tags.splice(i, 1)">
            <span class="min-w-0 wrap-anywhere">{{ batchTagHeading(tag.namespace) }} · {{ tagLabel(tag) }}</span> ×
          </button>
        </div>
        <div class="mt-4 grid grid-cols-2 gap-3 text-xs text-slate-600">
          <label>语言
            <input v-model="language" aria-label="语言" placeholder="留空不改" class="mt-1 block w-full rounded-lg border border-slate-300 px-2 py-1.5 text-sm text-slate-800">
          </label>
          <label>分类
            <input v-model="category" aria-label="分类" placeholder="留空不改" class="mt-1 block w-full rounded-lg border border-slate-300 px-2 py-1.5 text-sm text-slate-800">
          </label>
        </div>
      </fieldset>
      <p v-if="error" role="alert" class="mt-3 text-rose-800 wrap-anywhere">{{ error }}</p>
    </div>
    <footer class="flex justify-end gap-2 border-t border-slate-200 bg-slate-50 px-5 py-3">
      <button class="secondary" :disabled="busy" @click="close">取消</button>
      <button class="primary" :disabled="busy || disabled || !count || !hasInput" @click="submit">
        {{ busy ? '正在应用…' : '应用到 ' + count + ' 本' }}
      </button>
    </footer>
  </dialog>
</template>
