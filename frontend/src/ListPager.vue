<script setup lang="ts">
import { computed, ref, watch } from 'vue'

const props = withDefaults(defineProps<{ page: number, pages: number, disabled?: boolean, label?: string }>(), { label: '' })
const emit = defineEmits<{ change: [page: number] }>()
const target = ref('')
const canJump = computed(() => !props.disabled && /^\d+$/.test(target.value))
watch(() => [props.page, props.pages], () => { target.value = '' })

function jump() {
  if (!canJump.value) return
  const page = Math.min(props.pages, Math.max(1, Number(target.value)))
  target.value = ''
  if (page !== props.page) emit('change', page)
}
</script>

<template>
  <nav class="list-pager" :aria-label="label + '翻页'">
    <button type="button" class="secondary" :aria-label="label + '上一页'" :disabled="disabled || page <= 1" @click="emit('change', page - 1)">上一页</button>
    <span class="tabular-nums" aria-live="polite">{{ page }} / {{ pages }}</span>
    <button type="button" class="secondary" :aria-label="label + '下一页'" :disabled="disabled || page >= pages" @click="emit('change', page + 1)">下一页</button>
    <template v-if="pages > 1">
      <input v-model.trim="target" inputmode="numeric" :aria-label="label + '页码'" placeholder="页码"
        :disabled="disabled" @keydown.enter.stop.prevent="jump" />
      <button type="button" class="secondary" :disabled="!canJump" @click="jump">跳转</button>
    </template>
  </nav>
</template>

<style scoped>
.list-pager { display: inline-flex; align-items: center; justify-content: center; flex-wrap: wrap; gap: 0.375rem; color: var(--color-slate-600); font-size: 0.8125rem; white-space: nowrap; }
.list-pager button, .list-pager input { min-height: 1.875rem; font-size: inherit; padding: 0.2rem 0.45rem; }
.list-pager input { width: 3.5rem; text-align: center; background: white; border: 1px solid var(--color-slate-300); border-radius: 0.375rem; }
</style>
