<script setup lang="ts">
import { computed, ref, toRefs } from 'vue'
import { useLibraryViews } from './editor'
import { packManga, type Detail } from './library'
import PackActions from './PackActions.vue'

const props = defineProps<{ item: Detail; saving: boolean }>()
const { refresh, canWrite, hasTarget, webPEnabled, singlePack } = useLibraryViews()
const { busy, message } = toRefs(singlePack)
const current = computed(() => singlePack.gid === props.item.gid)
const issues = computed(() => singlePack.issues.groups.get(props.item.gid))
const lastFailure = ref('')
const grouped = computed(() => props.item.target_folder && props.item.target_folder !== '_unknown')
const canPack = computed(() => canWrite.value && hasTarget() && !props.saving && grouped.value)

async function pack(force: boolean) {
  if (!canPack.value || (force && !webPEnabled())) return
  const gid = props.item.gid
  singlePack.gid = gid
  busy.value = true
  message.value = ''
  lastFailure.value = ''
  try {
    const result = await packManga(gid, force)
    message.value = `已打包 ${result.path}（图片和附件共 ${result.pages} 个文件）`
    if (force) message.value += ` · 强制转换 ${result.forced_color_pages ?? 0} 页`
    singlePack.issues.add(gid, 'warnings', result.skipped)
  } catch (cause) {
    lastFailure.value = cause instanceof Error ? cause.message : String(cause)
    singlePack.issues.add(gid, 'packHistory', [lastFailure.value])
  }
  // Even a failed repair can invalidate a previously packed record.
  try {
    await refresh()
    if (props.item.issues?.some(issue => issue.kind === 'pack' && issue.reason === lastFailure.value)) lastFailure.value = ''
  } catch {
    singlePack.issues.add(gid, 'warnings', ['刷新失败，请重新打开详情核对入库状态。'])
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <PackActions :key="item.gid" :disabled="!canPack" :webp-enabled="webPEnabled()"
               :hint="!hasTarget() ? '请先在设置中选择目标目录' : grouped ? '使用已保存的整理信息打包' : '请先将作品分组'"
               @pack="pack">
    {{ current && busy ? '打包中…' : item.packed_path ? '重新打包' : '打包入库' }}
  </PackActions>
  <div v-if="(current && message) || issues" class="order-last max-h-24 basis-full overflow-auto text-xs leading-5 wrap-anywhere"
       role="status">
    <p v-if="current && message" class="text-teal-800">{{ message }}</p>
    <template v-if="issues">
      <div class="flex items-baseline gap-3 text-slate-600">
        本次会话记录
        <button class="px-1! py-0.5! text-xs! hover:bg-slate-100" @click="singlePack.issues.groups.delete(item.gid); lastFailure = ''">清除此书的警告和错误</button>
      </div>
      <p v-if="lastFailure" role="alert" class="text-rose-800">打包失败，{{ lastFailure }}</p>
      <p v-for="error in issues.errors" :key="error" role="alert" class="text-rose-800">{{ error }}</p>
      <details v-if="issues.packHistory.size" class="text-slate-600">
        <summary class="cursor-pointer">查看 {{ issues.packHistory.size }} 条打包失败记录</summary>
        <p v-for="error in issues.packHistory" :key="error">{{ error }}</p>
      </details>
      <p v-for="warning in issues.warnings" :key="warning" class="text-amber-800">{{ warning }}</p>
    </template>
  </div>
</template>
