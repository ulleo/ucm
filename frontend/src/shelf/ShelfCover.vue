<script setup lang="ts">
import { ref, watch } from 'vue'
import ShelfIcon from './ShelfIcon.vue'

const props = defineProps<{ src: string }>()
const failed = ref(false)
watch(() => props.src, () => { failed.value = false })
</script>

<template>
  <div class="cover-art">
    <img v-if="!failed" :key="src" :src="src" alt="" loading="lazy" decoding="async" draggable="false" @error="failed = true" />
    <ShelfIcon v-else name="read" :size="22" />
  </div>
</template>

<style scoped>
.cover-art {
  position: relative;
  width: 100%;
  aspect-ratio: 2 / 3;
  border-radius: inherit;
  overflow: hidden;
  display: grid;
  place-items: center;
  background: var(--soft);
  color: var(--muted);
}
img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
</style>
