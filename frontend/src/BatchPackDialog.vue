<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import type { RepackCandidate, RepackSelection } from './library'
import { startBatchRepack, startPackAll } from './taskApi'
import { useTasks } from './tasks'
import { states } from './status'
import { listPageSize } from './listView'
import ListPager from './ListPager.vue'
import PackActions from './PackActions.vue'
import UiIcon from './UiIcon.vue'

const props = defineProps<{
  target: string
  disabled: boolean
  webpEnabled: boolean
  selectedOnly: boolean
  load: () => Promise<RepackSelection>
}>()
const emit = defineEmits<{ close: [] }>()
const tasks = useTasks()!
const dialog = ref<HTMLDialogElement>()
const repack = ref(props.selectedOnly)
const result = shallowRef<RepackSelection>()
const loading = ref(false)
const error = ref('')
const page = ref(1)
const items = computed(() => result.value?.items ?? [])
const pages = computed(() => Math.ceil(items.value.length / listPageSize))
const visible = computed(() => items.value.slice((page.value - 1) * listPageSize, page.value * listPageSize))
const selected = ref(new Set<string>())
const eligible = computed(() => items.value.filter(grouped).map(item => item.gid))
const omitted = computed(() => (result.value?.checked || items.value.length) - eligible.value.length)
function grouped(item: RepackCandidate) {
  return !!item.folder && item.folder !== '_unknown'
}

async function chooseBooks() {
  repack.value = true
  if (loading.value || result.value) return
  loading.value = true
  error.value = ''
  try {
    const scope = await props.load()
    if (props.selectedOnly && !scope.checked) throw new Error('目录勾选已变化，请重新选择。')
    result.value = scope
    if (scope.checked) selected.value = new Set(eligible.value)
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '无法读取筛选结果，请重试。'
  } finally {
    loading.value = false
  }
}

function submit(forceColor: boolean) {
  if (props.disabled || !props.target || !dialog.value?.open) return
  if (forceColor && (!props.webpEnabled || !repack.value)) return
  if (repack.value) {
    const gids = eligible.value.filter(gid => selected.value.has(gid))
    if (!gids.length) return
    dialog.value.close()
    tasks.start(() => startBatchRepack(gids, forceColor))
  } else {
    dialog.value.close()
    tasks.start(startPackAll)
  }
}

onMounted(() => {
  dialog.value?.showModal()
  if (props.selectedOnly) chooseBooks()
})
</script>

<template>
  <dialog ref="dialog" aria-labelledby="pack-heading" aria-describedby="pack-description"
          class="m-auto w-full rounded-2xl bg-white text-sm text-slate-800 shadow-xl backdrop:bg-slate-950/30"
          :class="repack ? 'max-w-2xl' : 'max-w-lg'" @close="emit('close')">
    <header class="shrink-0 px-5 pt-5">
      <h2 id="pack-heading" class="flex items-center gap-2 text-lg font-semibold">
        <UiIcon name="box" class="size-5 text-teal-700" />{{ selectedOnly ? '重打所选' : '批量打包' }}
      </h2>
      <p class="mt-1 truncate text-xs text-slate-500" :title="target">目标目录 · {{ target }}</p>
      <div v-if="!selectedOnly" role="group" aria-label="打包方式" class="modes mt-4 grid grid-cols-2 rounded-lg bg-slate-100 p-1">
        <button :aria-pressed="!repack" @click="repack = false">全库打包</button>
        <button :aria-pressed="repack" @click="chooseBooks">指定漫画重打</button>
      </div>
    </header>
    <p v-if="!repack" id="pack-description" class="px-5 py-4 leading-6 text-slate-600">
      按已保存的整理信息打包全部已分组漫画，不受当前筛选影响。已分组的「待整理」和「有错误」作品也会参与。已入库且核验通过的作品会自动跳过。
    </p>
    <template v-else>
      <p id="pack-description" class="shrink-0 px-5 py-3 text-[13px] leading-5 text-slate-600">
        仅处理勾选的漫画，<strong class="font-medium text-amber-800">已入库的也会重打并替换原包。</strong>需要强制转换时，点「重打」右侧的箭头。
      </p>
      <p v-if="loading" role="status" class="p-5 text-center text-slate-500">正在读取筛选结果…</p>
      <div v-else-if="error" role="alert" class="px-5 pb-4 text-rose-800 wrap-anywhere">{{ error }}</div>
      <template v-else-if="result">
        <div class="flex shrink-0 items-center gap-2 border-y border-slate-200 bg-slate-50 px-5 py-2 text-[13px]">
          <label class="flex shrink-0 cursor-pointer items-center gap-2 font-medium">
            <input type="checkbox" :disabled="!eligible.length" :checked="!!eligible.length && selected.size === eligible.length"
                   :indeterminate="!!selected.size && selected.size < eligible.length"
                   @change="selected = new Set(($event.target as HTMLInputElement).checked ? eligible : [])">
            全选{{ pages > 1 ? '所有页' : '' }} · {{ eligible.length }} 本
          </label>
          <span class="ml-auto truncate text-slate-600" :title="result.label">{{ result.label }}</span>
        </div>
        <p v-if="omitted" class="shrink-0 bg-amber-50 px-5 py-1.5 text-xs text-amber-900">
          {{ omitted }} 本{{ result.checked ? '不符合筛选或' : '' }}未分组，不参与重打。
        </p>
        <div :key="page" role="group" aria-label="重打候选" class="min-h-14 flex-1 divide-y divide-slate-100 overflow-auto">
          <p v-if="!items.length" class="p-5 text-center text-slate-500">当前筛选没有匹配的漫画。</p>
          <label v-for="item in visible" :key="item.gid" class="flex cursor-pointer items-center gap-3 px-5 py-2 hover:bg-slate-50 has-checked:bg-teal-50 has-disabled:cursor-default has-disabled:opacity-60">
            <input v-model="selected" type="checkbox" :value="item.gid" :disabled="!grouped(item)" :aria-label="'选择' + item.title + ' · ' + item.gid">
            <span class="min-w-0 flex-1">
              <span class="block truncate font-medium" :title="item.title">{{ item.title }}</span>
              <span class="block truncate text-xs text-slate-500" :title="item.gid">{{ grouped(item) ? item.folder : '未分组' }} · {{ item.gid }}</span>
            </span>
            <span v-if="item.has_warning" class="shrink-0 text-xs text-amber-800">{{ item.kept_original ? '保留原图' : '打包有警告' }}</span>
            <span class="shrink-0 rounded-md px-2 py-1 text-xs" :class="states[item.status].color">{{ states[item.status].label }}</span>
          </label>
        </div>
      </template>
    </template>
    <footer class="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-slate-200 px-5 py-3">
      <ListPager v-if="repack && pages > 1" label="重打候选" class="mr-auto" :page="page" :pages="pages" @change="page = $event" />
      <button autofocus class="secondary" @click="dialog?.close()">取消</button>
      <PackActions v-if="repack" variant="primary" :disabled="disabled || !selected.size" :webp-enabled="webpEnabled"
                   :count="selected.size" hint="按已保存的资料和当前转换设置重打所选漫画" @pack="submit">
        重打 {{ selected.size }} 本
      </PackActions>
      <button v-else class="primary" :disabled="disabled" @click="submit(false)">开始打包</button>
    </footer>
  </dialog>
</template>

<style scoped>
dialog[open] { display: flex; flex-direction: column; max-height: min(82vh, 720px); }
.modes button { color: var(--color-slate-600); }
.modes button[aria-pressed=true] { color: var(--color-teal-800); background: white; box-shadow: 0 1px 3px #0f172a1c; }
input[type=checkbox] { width: 1rem; height: 1rem; accent-color: var(--color-teal-700); }
@media (max-height: 620px) {
  dialog[open] { max-height: calc(100vh - 32px); }
  header { padding-top: 12px; }
  .modes { margin-top: 8px; }
}
</style>
