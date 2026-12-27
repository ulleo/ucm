<script setup lang="ts">
import { computed, ref } from 'vue'
import type { LocalSource, Rule } from './local'
import { selectPath } from './settings'

const { source } = defineProps<{ source?: LocalSource }>()
const emit = defineEmits<{ save: [source: LocalSource, preview: boolean]; choose: [action: () => Promise<void>] }>()
const draft = ref({
  ...source, id: source?.id ?? '', root: source?.root ?? '', name: source?.name ?? '', disabled: source?.disabled ?? false,
  rules: source?.rules?.map(r => ({ ...r })) ?? [], ignored: [...(source?.ignored ?? [])],
})
const suggested = computed(() => draft.value.root.trim().split(/[\\/]/).filter(Boolean).pop() ?? '')
const attributes = { artist: '作者', group: '社团', language: '语言', folder: '建议分组', series: '系列' }
const meanings = { artist: '作者', group: '社团', folder: '建议分组', series: '系列' }

function choose() {
  emit('choose', async () => {
    const path = await selectPath('directory')
    if (path) draft.value.root = path
  })
}

function submit(event: Event) {
  const name = draft.value.name.trim() || suggested.value
  const preview = (event as SubmitEvent).submitter?.getAttribute('value') === 'preview'
  emit('save', { ...draft.value, name }, preview)
}

function addRule(rules: Rule[]) {
  rules.push({
    path: rules.length ? '' : '.', mode: '', children: '', merge: false,
    artist: '', group: '', folder: '', language: '', series: '',
  })
}
</script>

<template>
  <form id="source-form" class="space-y-4" @submit.prevent="submit">
    <div class="flex items-end gap-2">
      <label class="min-w-0 flex-1 font-medium">漫画所在的文件夹
        <input v-model="draft.root" aria-label="根目录" required placeholder="选择存放图片或 ZIP 的文件夹">
      </label>
      <button type="button" class="secondary" @click="choose">选择目录</button>
    </div>
    <p class="-mt-2 text-xs leading-5 text-slate-600">
      会扫描所有子目录。每个文件夹里的图片算一本，每个含图 ZIP 单独算一本。原件只读。
      <template v-if="source">迁移硬盘时请保持内部目录结构不变。</template>
    </p>
    <label class="block">来源名称 <span v-if="!source" class="text-xs text-slate-500">（默认使用文件夹名）</span>
      <input v-model="draft.name" aria-label="来源名称" :required="!suggested" :placeholder="suggested || '例如 移动硬盘'">
    </label>
    <details class="space-y-2 border-t border-slate-200 pt-4" :open="!!source?.rules?.length">
      <summary class="cursor-pointer font-medium text-teal-800">目录规则（可选） · 合并图片、忽略子目录或指定资料</summary>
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
    </details>
    <section v-if="draft.ignored.length" class="border-t border-slate-200 pt-4">
      <h3 class="font-semibold">已忽略单本 · {{ draft.ignored.length }}</h3>
      <p class="my-1 text-xs text-slate-600">同一位置换图后会重新出现。取消忽略后请保存来源。</p>
      <div v-for="(book, i) in draft.ignored" :key="book.path + book.hash" class="flex items-center justify-between gap-2">
        <span class="wrap-anywhere">{{ book.path }}</span>
        <button type="button" class="shrink-0 text-teal-800" @click="draft.ignored.splice(i, 1)">取消忽略</button>
      </div>
    </section>
  </form>
</template>

<style scoped>
@reference "./style.css";
input:not([type=checkbox]), select {
  @apply mt-1 block w-full min-w-0 rounded-lg border border-slate-300 bg-white px-2 py-1.5 text-sm outline-teal-700;
}
</style>
