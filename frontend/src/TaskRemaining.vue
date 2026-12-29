<script setup lang="ts">
import { ref, watch } from 'vue'
import { remainingTime } from './taskTime'

const props = defineProps<{ end?: number }>()
const remaining = ref('')

watch(() => props.end, (end, _, onCleanup) => {
  let timer: ReturnType<typeof setTimeout>
  function tick() {
    const ms = (end ?? 0) - Date.now()
    remaining.value = remainingTime(ms)
    if (ms > 0) timer = setTimeout(tick, ms % 1000 || 1000)
  }
  tick()
  onCleanup(() => clearTimeout(timer))
}, { immediate: true })
</script>

<template>
  <span role="timer" aria-live="off" title="按当前阶段已完成项目的平均用时估算"
        class="shrink-0 text-xs whitespace-nowrap text-slate-600 tabular-nums">预计剩余 {{ remaining }}</span>
</template>
