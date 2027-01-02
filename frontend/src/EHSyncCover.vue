<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Call, remote } from './bridge'
import UiIcon from './UiIcon.vue'

// The parent keys each instance by batch, GID and eligibility. A late
// response therefore cannot populate a row from a different invitation.
const props = defineProps<{ batch: string; gid: string; local: boolean; phone: boolean; preview?: string }>()
const box = ref<HTMLElement>()
const localCover = ref('')
const failed = ref(false)
const source = computed(() => props.local ? localCover.value : props.phone ? props.preview : '')
const hint = computed(() => {
  if (failed.value || !props.local && props.phone && props.preview === '') return '暂无缩略图'
  if (props.local) return '电脑本地原件'
  return props.phone ? '手机按需发送缩略图' : '接收后显示本地缩略图'
})
let observer: IntersectionObserver | undefined

onMounted(() => {
  if (!props.local || !box.value || !window.IntersectionObserver) return
  observer = new IntersectionObserver(entries => {
    if (entries.some(item => item.isIntersecting)) {
      observer?.disconnect()
      void Call.ByName(remote + '.EHCover', props.batch, props.gid)
        .then((data: string) => { localCover.value = data }).catch(() => {})
    }
  })
  observer.observe(box.value)
})
onUnmounted(() => observer?.disconnect())
</script>

<template>
  <span ref="box" class="thumbnail" :title="hint">
    <img v-if="source && !failed" :src="source" alt="" @error="failed = true">
    <UiIcon v-else name="original" />
  </span>
</template>

<style scoped>
.thumbnail { width:38px; height:51px; border-radius:5px; background:var(--soft); color:var(--muted); display:grid; place-items:center; overflow:hidden; }
img { width:100%; height:100%; object-fit:cover; }
</style>
