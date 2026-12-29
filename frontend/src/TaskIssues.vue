<script setup lang="ts">
import TaskMessage from './TaskMessage.vue'
import { taskLabels, useTasks } from './tasks'

defineEmits<{ detail: [gid: string] }>()
const { issues, alerts, clearIssues } = useTasks()!

function label(phase: string, kind: string) {
  if (kind === 'errors') return '失败原因'
  if (phase === 'packing') return '警告'
  return phase === 'local_preview' ? '核验提示' : '提示'
}
</script>

<template>
  <div class="flex items-baseline gap-3 text-xs text-slate-600">
    本次会话
    <button class="px-1! py-0.5! text-xs! hover:bg-slate-100" @click="clearIssues">清除警告和错误</button>
  </div>
  <p v-for="message in alerts" :key="message" role="alert" class="text-rose-800">{{ message }}</p>
  <template v-for="[phase, group] in issues" :key="phase">
    <template v-for="(messages, kind) in group" :key="kind">
      <details v-if="messages.size" :class="kind === 'errors' ? 'text-rose-800' : 'text-amber-900'">
        <summary class="cursor-pointer">
          查看 {{ messages.size }} 条{{ label(phase, kind) }} · {{ taskLabels[phase] }}
        </summary>
        <ul class="max-h-24 overflow-auto text-xs leading-5 whitespace-pre-wrap wrap-anywhere">
          <li v-for="message in messages" :key="message">
            <TaskMessage :message="message" @detail="$emit('detail', $event)" />
          </li>
        </ul>
      </details>
    </template>
  </template>
</template>
