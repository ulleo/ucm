<script setup lang="ts">
import { computed } from 'vue'
import type { Metadata } from './local'

const props = defineProps<{ detected: Metadata; current: Metadata | null; editable: boolean }>()
const edit = defineModel<Metadata>()
const fields = {
  title: '原标题', category: '分类', language: '语言', folder: '建议分组', series: '原始系列',
  volume: '卷号', number: '章节号', url: '网址', notes: '备注',
}

function describe(m: Metadata) {
  const tags = m.tags?.map(t => t.namespace + ':' + t.name).join('、') ?? ''
  return { ...m, tags }
}

const differences = computed(() => {
  if (!props.current) return []
  const old = describe(props.current)
  const next = describe(props.detected)
  const labels = { ...fields, tags: '标签' }
  return (Object.keys(labels) as (keyof Metadata)[])
    .filter(k => old[k] !== next[k])
    .map(k => labels[k] + ' ' + (old[k] || '空') + ' → ' + (next[k] || '空'))
})

function correct() {
  edit.value = { ...props.detected, tags: props.detected.tags?.map(t => ({ ...t })) ?? [] }
}
</script>

<template>
  <div class="space-y-1">
    <ul v-if="differences.length" class="rounded-lg bg-slate-50 px-3 py-2 text-slate-700">
      <li class="font-medium">现有资料 → 识别结果</li>
      <li v-for="change in differences" :key="change">{{ change }}</li>
    </ul>
    <details>
      <summary class="cursor-pointer text-teal-800">识别资料 · {{ detected.tags?.length ?? 0 }} 个标签</summary>
      <dl class="my-1 grid grid-cols-[4rem_1fr] gap-x-2">
        <template v-for="(label, key) in fields" :key="key">
          <dt v-if="detected[key]">{{ label }}</dt><dd v-if="detected[key]">{{ detected[key] }}</dd>
        </template>
        <template v-if="detected.tags?.length">
          <dt>标签</dt><dd>{{ describe(detected).tags }}</dd>
        </template>
      </dl>
    </details>
    <template v-if="editable">
      <button v-if="!edit" class="px-0! py-0! text-xs! text-teal-800" @click="correct">修正资料</button>
      <section v-else class="space-y-2 rounded-xl border border-teal-200 bg-teal-50 p-3">
        <div class="grid grid-cols-3 gap-2">
          <label v-for="(label, key) in fields" :key="key" :class="{ 'col-span-3': ['title', 'url', 'notes'].includes(key) }">
            {{ label }}
            <textarea v-if="key === 'notes'" v-model="edit[key]" :aria-label="label" rows="2"></textarea>
            <input v-else v-model="edit[key]" :aria-label="label">
          </label>
        </div>
        <div v-for="(tag, i) in edit.tags" :key="i" class="flex items-center gap-2">
          <input v-model.trim="tag.namespace" placeholder="命名空间" aria-label="标签命名空间">
          <input v-model.trim="tag.name" placeholder="标签原名" aria-label="标签原名">
          <button class="shrink-0 text-rose-800" @click="edit.tags?.splice(i, 1)">删除标签</button>
        </div>
        <div class="flex justify-between">
          <button class="secondary" @click="edit.tags?.push({ namespace: 'tag', name: '' })">添加标签</button>
          <button class="text-teal-800" @click="edit = undefined">还原资料</button>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
@reference "./style.css";
input, textarea { @apply block w-full min-w-0 rounded-md border border-slate-300 bg-white px-2 py-1 text-sm text-slate-800; }
</style>
