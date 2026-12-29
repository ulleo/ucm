<script setup lang="ts">
import { computed, nextTick, ref, toRefs, useId, watch } from 'vue'
import { useLibraryViews } from './editor'
import { packManga, type Detail } from './library'
import UiIcon from './UiIcon.vue'

const props = defineProps<{ item: Detail; saving: boolean }>()
const { refresh, canWrite, hasTarget, webPEnabled, singlePack } = useLibraryViews()
const { busy, message } = toRefs(singlePack)
const current = computed(() => singlePack.gid === props.item.gid)
const issues = computed(() => singlePack.issues.groups.get(props.item.gid))
const grouped = computed(() => props.item.target_folder && props.item.target_folder !== '_unknown')
const canPack = computed(() => canWrite.value && hasTarget() && !props.saving && grouped.value)
const optionsId = useId()
const group = ref<HTMLElement>()
const trigger = ref<HTMLButtonElement>()
const forceAction = ref<HTMLButtonElement>()
const position = ref<{ right: string; bottom: string }>()

function close() {
  position.value = undefined
}

function showOptions(keyboard = false) {
  if (!canPack.value || !trigger.value) return
  // The detail footer scrolls, so place the options above it in the viewport.
  const { top, right } = trigger.value.getBoundingClientRect()
  position.value = { right: `${window.innerWidth - right}px`, bottom: `${window.innerHeight - top + 6}px` }
  trigger.value.focus({ preventScroll: true })
  if (keyboard && webPEnabled()) nextTick(() => forceAction.value?.focus())
}

function dismiss(event: KeyboardEvent) {
  if (!position.value) return
  event.stopPropagation()
  close()
  trigger.value?.focus()
}

watch([canPack, () => props.item.gid], close)
watch(position, (open, _, onCleanup) => {
  if (!open) return
  function outside(event: Event) {
    if (!group.value?.contains(event.target as Node)) close()
  }
  document.addEventListener('pointerdown', outside)
  document.addEventListener('focusin', outside)
  document.addEventListener('scroll', outside, true)
  window.addEventListener('resize', close)
  onCleanup(() => {
    document.removeEventListener('pointerdown', outside)
    document.removeEventListener('focusin', outside)
    document.removeEventListener('scroll', outside, true)
    window.removeEventListener('resize', close)
  })
})

async function pack(force: boolean) {
  close()
  if (!canPack.value || (force && !webPEnabled())) return
  const gid = props.item.gid
  singlePack.gid = gid
  busy.value = true
  message.value = ''
  try {
    const result = await packManga(gid, force)
    message.value = `已打包 ${result.path}（图片和附件共 ${result.pages} 个文件）`
    if (force) message.value += ` · 强制转换 ${result.forced_color_pages ?? 0} 页`
    singlePack.issues.add(gid, 'warnings', result.skipped)
  } catch (cause) {
    singlePack.issues.add(gid, 'errors', ['打包失败，' + (cause instanceof Error ? cause.message : String(cause))])
  }
  // Even a failed repair can invalidate a previously packed record.
  try {
    await refresh()
  } catch {
    singlePack.issues.add(gid, 'warnings', ['刷新失败，请重新打开详情核对入库状态。'])
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div ref="group" class="inline-flex shrink-0" @keydown.esc="dismiss">
    <button class="secondary pack-main" :disabled="!canPack"
            :title="!hasTarget() ? '请先在设置中选择目标目录' : grouped ? '使用已保存的整理信息打包' : '请先将作品分组'" @click="pack(false)">
      {{ current && busy ? '打包中…' : item.packed_path ? '重新打包' : '打包入库' }}
    </button>
    <button ref="trigger" class="secondary pack-options" :disabled="!canPack" title="更多打包选项"
            aria-label="更多打包选项" :aria-expanded="!!position" :aria-controls="position ? optionsId : undefined"
            @click="position ? close() : showOptions()" @keydown.down.prevent="showOptions(true)" @keydown.up.prevent="showOptions(true)">
      <UiIcon name="down" class="size-3.5" :class="{ 'rotate-180': position }" />
    </button>
    <div v-if="position" :id="optionsId" :style="position" role="group" aria-label="打包选项"
         class="fixed z-30 w-64 rounded-xl border border-slate-200 bg-white p-1.5 shadow-lg">
      <button ref="forceAction" aria-label="强制转换打包" :aria-describedby="optionsId + '-hint'"
              class="force-action w-full text-left text-slate-800 enabled:hover:bg-teal-50"
              :disabled="!webPEnabled() || !canPack" @click="pack(true)">
        <UiIcon name="box" class="mt-0.5 text-teal-700" />
        <span>强制转换打包
          <span :id="optionsId + '-hint'" class="mt-1 block text-xs leading-5 font-normal text-slate-600">
            {{ webPEnabled() ? '仅本次将色彩或位深不兼容的页面转为 WebP，可能导致偏色、明暗变化和精度损失。' : '请先在设置中开启「转换图片为 WebP」。' }}
          </span>
        </span>
      </button>
    </div>
  </div>
  <div v-if="(current && message) || issues" class="order-last max-h-24 basis-full overflow-auto text-xs leading-5 wrap-anywhere"
       role="status">
    <p v-if="current && message" class="text-teal-800">{{ message }}</p>
    <template v-if="issues">
      <div class="flex items-baseline gap-3 text-slate-600">
        本次会话
        <button class="px-1! py-0.5! text-xs! hover:bg-slate-100" @click="singlePack.issues.groups.delete(item.gid)">清除此书的警告和错误</button>
      </div>
      <p v-for="error in issues.errors" :key="error" role="alert" class="text-rose-800">{{ error }}</p>
      <p v-for="warning in issues.warnings" :key="warning" class="text-amber-800">{{ warning }}</p>
    </template>
  </div>
</template>

<style scoped>
.pack-main { border-top-right-radius: 0; border-bottom-right-radius: 0; }
.pack-options {
  padding-inline: 0.5rem;
  border-left: 0;
  border-top-left-radius: 0;
  border-bottom-left-radius: 0;
}
.pack-options[aria-expanded="true"] { background: var(--color-slate-100); }
.force-action { align-items: start; gap: 0.625rem; padding: 0.5rem 0.625rem; }
.force-action:disabled { opacity: 1; color: var(--color-slate-400); }
</style>
