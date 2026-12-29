<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ message: string }>()
defineEmits<{ detail: [gid: string] }>()

// Task results are plain text. Match the ID fields in a line, a scan
// bullet, a WebP title or a local preview without interpreting filenames.
const parts = computed(() => {
  const fields = /(^· |^|（|：)(ehv:\p{Nd}+|local:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})(?=：| |）：|$)/gmu
  const result: { text: string; gid?: string }[] = []
  let start = 0
  for (const match of props.message.matchAll(fields)) {
    const [, prefix, gid] = match
    const index = match.index + prefix.length
    result.push({ text: props.message.slice(start, index), gid })
    start = index + gid.length
  }
  result.push({ text: props.message.slice(start) })
  return result
})
</script>

<template>
  <template v-for="(part, i) in parts" :key="i">
    {{ part.text }}<button v-if="part.gid" type="button" :aria-label="'查看漫画详情 ' + part.gid" title="查看漫画详情"
            class="inline! rounded-sm! p-0! text-xs! text-teal-800 underline decoration-teal-600 underline-offset-2 hover:bg-teal-50"
            @click="$emit('detail', part.gid)">{{ part.gid }}</button>
  </template>
</template>
