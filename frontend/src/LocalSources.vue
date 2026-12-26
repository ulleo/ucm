<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { applyLocal, previewLocal, type LocalChoice, type LocalPreview } from './local'
import LocalScan from './LocalScan.vue'
import { localSources, saveLocalSource, previewLocalRemoval, removeLocalSource, type LocalSource, type Rule, type LocalRemoval } from './local'
import { selectPath } from './settings'
import UiIcon from './UiIcon.vue'

const emit = defineEmits<{ close: []; changed: [sources: LocalSource[]] }>()
const dialog = ref<HTMLDialogElement>()
const sources = ref<LocalSource[]>([])
const draft = ref<LocalSource & { rules: Rule[]; ignored: NonNullable<LocalSource['ignored']> }>()
const attributes = { artist: '作者', group: '社团', language: '语言', folder: '建议分组', series: '系列' }
const meanings = { artist: '作者', group: '社团', folder: '建议分组', series: '系列' }
const removal = ref<LocalRemoval & { source: LocalSource }>()
const preview = shallowRef<LocalPreview & { source: LocalSource }>()
const message = ref('')
const heading = computed(() => {
  if (draft.value) return draft.value.id ? '编辑来源' : '添加来源'
  if (removal.value) return '移除来源'
  return '本地来源'
})
const busy = ref('')
const error = ref('')

async function run(label: string, action: () => Promise<void>) {
  if (busy.value) return
  busy.value = label
  error.value = ''
  message.value = ''
  try { await action() }
  catch (cause) { error.value = cause instanceof Error ? cause.message : '操作失败，请重试。' }
  finally { busy.value = '' }
}

onMounted(() => {
  dialog.value?.showModal()
  run('正在读取来源…', async () => { sources.value = await localSources() })
})
onBeforeUnmount(() => dialog.value?.close())

function back() {
  if (busy.value) return
  error.value = ''
  if (draft.value) draft.value = undefined
  else if (removal.value) removal.value = undefined
  else if (preview.value) preview.value = undefined
  else emit('close')
}

function edit(source?: LocalSource) {
  error.value = ''
  draft.value = source ? { ...source, rules: source.rules?.map(r => ({ ...r })) ?? [], ignored: [...(source.ignored ?? [])] }
    : { id: '', name: '', root: '', rules: [], ignored: [], disabled: false }
}

function choose() {
  run('正在选择…', async () => {
    const path = await selectPath('directory')
    if (path && draft.value) draft.value.root = path
  })
}

function addRule(rules: Rule[]) {
  rules.push({
    path: rules.length ? '' : '.', mode: '', children: '', merge: false,
    artist: '', group: '', folder: '', language: '', series: '',
  })
}

function save(source: LocalSource) {
  run('正在保存…', async () => {
    const saved = await saveLocalSource(source)
    const index = sources.value.findIndex(s => s.id === saved.id)
    if (index === -1) sources.value.push(saved)
    else sources.value[index] = saved
    draft.value = undefined
    emit('changed', sources.value)
  })
}

function askToRemove(source: LocalSource) {
  run('正在核对登记…', async () => {
    removal.value = { source, ...await previewLocalRemoval(source.id) }
  })
}

function scan(source: LocalSource) {
  run('正在读取原件…', async () => {
    preview.value = { source, ...await previewLocal(source.id) }
  })
}

function apply(choices: LocalChoice[]) {
  if (!preview.value || !choices.length) return
  const { source, token } = preview.value
  run('正在复核并写入…', async () => {
    await applyLocal(source.id, token, choices)
    preview.value = undefined
    message.value = '已处理 ' + choices.length + ' 本'
    emit('changed', sources.value)
    if (choices.some(c => c.action === 'ignore' || c.action === 'move' || c.action === 'reconnect')) {
      sources.value = await localSources()
    }
  })
}

function remove() {
  if (!removal.value) return
  const { source, token } = removal.value
  run('正在移除…', async () => {
    await removeLocalSource(source.id, token)
    sources.value = sources.value.filter(s => s.id !== source.id)
    removal.value = undefined
    emit('changed', sources.value)
  })
}
</script>

<template>
  <dialog ref="dialog" role="dialog" aria-labelledby="local-heading" @cancel.prevent="back"
          :class="preview ? 'max-w-5xl' : 'max-w-3xl'"
          class="m-auto w-full rounded-2xl bg-white text-sm text-slate-800 shadow-xl backdrop:bg-slate-950/30">
    <LocalScan v-if="preview" :preview="preview" :busy="busy" :error="error" @cancel="back" @apply="apply" />
    <div v-else class="flex max-h-[calc(100dvh-3rem)] flex-col">
      <header class="flex shrink-0 items-center gap-2 border-b border-slate-200 px-6 py-4">
        <UiIcon name="folder" class="size-5 text-teal-700" />
        <h2 id="local-heading" class="text-lg font-semibold">{{ heading }}</h2>
      </header>
      <fieldset :disabled="!!busy" class="min-h-0 min-w-0 overflow-auto px-6 py-5">
        <form v-if="draft" id="source-form" class="space-y-4" @submit.prevent="save(draft)">
          <label class="block">来源名称
            <input v-model.trim="draft.name" aria-label="来源名称" required placeholder="例如 移动硬盘">
          </label>
          <div class="flex items-end gap-2">
            <label class="min-w-0 flex-1">根目录
              <input v-model="draft.root" aria-label="根目录" required placeholder="只读扫描图片与 ZIP">
            </label>
            <button type="button" class="secondary" @click="choose">选择目录</button>
          </div>
          <p class="text-xs text-slate-600">迁移硬盘后请修改根目录，保留原有相对路径。保存后手动扫描，不会自动导入。</p>
          <div class="space-y-2 border-t border-slate-200 pt-4">
            <h3 class="font-semibold">目录规则</h3>
            <p class="text-xs leading-5 text-slate-600">
              默认递归查找，每层图片和每个 ZIP 各为一本。用 . 表示根目录，用 / 分隔子目录。
              资料留空继承，填 - 清除。合并只适用于尚未导入的图片。
            </p>
            <section v-for="(rule, i) in draft.rules" :key="i"
                     class="space-y-3 rounded-xl border border-slate-200 bg-slate-50 p-3 text-xs">
              <div class="flex items-end gap-2">
                <label class="min-w-0 grow">相对目录
                  <input v-model="rule.path" aria-label="相对目录" required placeholder="例如 合集/四季">
                </label>
                <label>识别方式
                  <select v-model="rule.mode" aria-label="识别方式">
                    <option value="">继承</option>
                    <option value="auto">自动识别</option>
                    <option value="images">仅图片目录</option>
                    <option value="zip">仅 ZIP</option>
                    <option value="ignore">忽略整棵目录</option>
                  </select>
                </label>
                <button type="button" class="text-rose-800" @click="draft.rules.splice(i, 1)">删除规则</button>
              </div>
              <template v-if="rule.mode !== 'ignore'">
                <div class="grid grid-cols-3 gap-2">
                  <label>直接子目录名用作
                    <select v-model="rule.children" aria-label="直接子目录">
                      <option value="">仅遍历</option>
                      <option v-if="rule.children === 'none'" value="none">仅遍历</option>
                      <option v-for="(label, key) in meanings" :key="key" :value="key">{{ label }}</option>
                    </select>
                  </label>
                  <label v-for="(label, key) in attributes" :key="key">{{ label }}
                    <input v-model="rule[key]" :aria-label="label" placeholder="继承">
                  </label>
                </div>
                <label class="flex items-center gap-2">
                  <input v-model="rule.merge" type="checkbox" aria-label="合并图片" class="accent-teal-700">
                  将此目录及子目录的图片合为一本，ZIP 仍单列
                </label>
              </template>
              <p v-else class="text-amber-800">同时跳过今后新增的内容。更改识别方式即可取消忽略。</p>
            </section>
            <button type="button" class="secondary" @click="addRule(draft.rules)">添加规则</button>
          </div>
          <section v-if="draft.ignored.length" class="border-t border-slate-200 pt-4">
            <h3 class="font-semibold">已忽略单本 · {{ draft.ignored.length }}</h3>
            <p class="my-1 text-xs text-slate-600">同一位置换图后会重新出现。取消忽略后请保存来源。</p>
            <div v-for="(book, i) in draft.ignored" :key="book.path + book.hash" class="flex items-center justify-between gap-2">
              <span class="wrap-anywhere">{{ book.path }}</span>
              <button type="button" class="shrink-0 text-teal-800" @click="draft.ignored.splice(i, 1)">取消忽略</button>
            </div>
          </section>
        </form>
        <div v-else-if="removal" class="space-y-3 leading-6 wrap-anywhere">
          <h3 class="font-semibold">{{ removal.source.name }} · {{ removal.source.root }}</h3>
          <p>保留 {{ removal.keep }} 本有入库登记的作品，解除来源关联。待重打的作品也会保留。</p>
          <p class="font-medium text-rose-800">删除 {{ removal.remove }} 本无入库登记的作品记录及其专属关联。</p>
          <p>原件与 CBZ 均保留。若只是暂时离线，建议停用来源以保留设置和全部记录。</p>
        </div>
        <template v-else>
          <p class="mb-4 text-slate-600">每次扫描一个来源。原件始终只读，预览并确认后才导入工作库。</p>
          <p v-if="!sources.length && !busy && !error" class="rounded-xl bg-slate-50 p-8 text-center text-slate-500">
            请先添加存有图片目录或 ZIP 的来源。
          </p>
          <article v-for="s in sources" :key="s.id" class="flex flex-wrap items-center gap-2 border-t border-slate-200 py-3">
            <div class="min-w-0 flex-1 basis-48 wrap-anywhere">
              <h3 class="font-semibold">{{ s.name }} <span v-if="s.disabled" class="text-xs text-amber-800">已停用</span></h3>
              <p class="mt-1 text-xs text-slate-600">{{ s.root }}</p>
              <p class="mt-1 text-xs text-slate-500">目录规则 {{ s.rules?.length ?? 0 }} · 已忽略单本 {{ s.ignored?.length ?? 0 }}</p>
            </div>
            <button class="primary" :disabled="s.disabled" @click="scan(s)"><UiIcon name="scan" />扫描预览</button>
            <button class="secondary" @click="edit(s)">编辑</button>
            <button class="secondary" title="停用后保留配置与所有记录" @click="save({ ...s, disabled: !s.disabled })">
              {{ s.disabled ? '启用' : '停用' }}
            </button>
            <button class="text-rose-800" @click="askToRemove(s)">移除</button>
          </article>
        </template>
      </fieldset>
      <p v-if="error" role="alert" class="max-h-24 shrink-0 overflow-auto px-6 pb-3 whitespace-pre-wrap text-rose-800 wrap-anywhere">{{ error }}</p>
      <footer class="flex shrink-0 items-center justify-end gap-3 border-t border-slate-200 bg-slate-50 px-6 py-3">
        <span v-if="busy" class="mr-auto text-slate-600" role="status">{{ busy }}</span>
        <span v-else-if="message && !draft" class="mr-auto text-teal-800" role="status">{{ message }}</span>
        <button class="secondary" :disabled="!!busy" @click="back">{{ draft || removal ? '取消' : '关闭' }}</button>
        <button v-if="draft" class="primary" :disabled="!!busy" type="submit" form="source-form">保存来源</button>
        <button v-else-if="removal" class="bg-rose-700 text-white" :disabled="!!busy" @click="remove">确认移除</button>
        <button v-else class="primary" :disabled="!!busy" @click="edit()">添加来源</button>
      </footer>
    </div>
  </dialog>
</template>

<style scoped>
@reference "./style.css";
input:not([type=checkbox]), select {
  @apply mt-1 block w-full min-w-0 rounded-lg border border-slate-300 bg-white px-2 py-1.5 text-sm outline-teal-700;
}
</style>
