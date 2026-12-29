<script setup lang="ts">
import type { ListOrder } from './listView'

withDefaults(defineProps<{
  fields: readonly { key: string, label: string }[]
  label?: string
  disabled?: boolean
}>(), { label: '' })
const order = defineModel<ListOrder>({ required: true })
</script>

<template>
  <div class="list-sort">
    <select :value="order.key" :aria-label="label + '排序字段'" :disabled="disabled"
      @change="order = { key: ($event.target as HTMLSelectElement).value, descending: false }">
      <option value="">默认顺序</option>
      <option v-for="field in fields" :key="field.key" :value="field.key">按{{ field.label }}</option>
    </select>
    <button type="button" class="secondary" :disabled="disabled || !order.key" :aria-label="label + '切换排序方向'"
      @click="order = { key: order.key, descending: !order.descending }">{{ order.descending ? '↓ 降序' : '↑ 升序' }}</button>
  </div>
</template>

<style scoped>
.list-sort { display: inline-flex; gap: 0.25rem; align-items: center; font-size: 0.8125rem; color: var(--color-slate-700); white-space: nowrap; }
.list-sort select, .list-sort button { min-height: 1.875rem; font-size: inherit; padding: 0.2rem 0.45rem; }
.list-sort select { background: white; border: 1px solid var(--color-slate-300); border-radius: 0.375rem; }
</style>
