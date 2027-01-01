<script setup lang="ts">
import { computed } from 'vue'
import { useLibraryViews } from './editor'
import PackActions from './PackActions.vue'
import type { Series } from './series'
import { startBatchPack, startBatchRepack } from './taskApi'
import { useTasks } from './tasks'

const props = defineProps<{ series: Series; loading: boolean }>()
const { canWrite, hasTarget, webPEnabled } = useLibraryViews()
const tasks = useTasks()
const gids = computed(() => props.series.members
  .filter(book => book.target_folder && book.target_folder !== '_unknown')
  .map(book => book.gid))
const disabled = computed(() => props.loading || !tasks || !canWrite.value || !hasTarget() || !gids.value.length)
const packHint = computed(() => {
  if (!hasTarget()) return '请先在设置中选择目标目录'
  if (!gids.value.length) return '请先将系列成员分组'
  return `打包全系列已分组的 ${gids.value.length} 本，跳过已入库且核验通过的作品。点右侧箭头可选「强制转换打包」。`
})

function pack(forceColor: boolean) {
  if (disabled.value || (forceColor && !webPEnabled())) return
  const books = gids.value
  tasks?.start(() => forceColor ? startBatchRepack(books, true) : startBatchPack(books))
}
</script>

<template>
  <footer class="detail-actions mt-auto">
    <PackActions align-start :disabled="disabled" :count="gids.length" :webp-enabled="webPEnabled()" :hint="packHint" @pack="pack">
      打包系列
    </PackActions>
    <p v-if="gids.length !== series.members.length" class="text-xs text-amber-800">
      {{ series.members.length - gids.length }} 本未分组，不参与打包。
    </p>
  </footer>
</template>
