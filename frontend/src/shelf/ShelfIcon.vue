<script setup lang="ts">
import UiIcon from '../UiIcon.vue'
type SharedIcon = InstanceType<typeof UiIcon>['$props']['name']
withDefaults(defineProps<{ name: SharedIcon | keyof typeof paths; size?: number }>(), { size: 18 })
const paths = {
  back: 'M20 12H4m7-7-7 7 7 7',
  'chevron-right': 'm9 6 6 6-6 6',
  book: 'M12 6C8 3.6 4.5 4 2 4.9V19c3-1 6.5-1.4 10 1 3.5-2.4 7-2 10-1V4.9c-2.5-.9-6-1.3-10 1v14',
  grid: 'M4 3h5q1 0 1 1v5q0 1-1 1H4q-1 0-1-1V4q0-1 1-1Zm11 0h5q1 0 1 1v5q0 1-1 1h-5q-1 0-1-1V4q0-1 1-1ZM4 14h5q1 0 1 1v5q0 1-1 1H4q-1 0-1-1v-5q0-1 1-1Zm11 0h5q1 0 1 1v5q0 1-1 1h-5q-1 0-1-1v-5q0-1 1-1Z',
  check: 'M4 12l5 5L20 6',
  clock: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 7v5l3.5 2',
  up: 'm6 15 6-6 6 6',
  rotate: 'M20 7v5h-5M4 17v-5h5M4 8a8.6 8.6 0 0 1 16 3m0 5A8.6 8.6 0 0 1 4 13',
  locate: 'M20 12a8 8 0 1 1-16 0 8 8 0 1 1 16 0ZM12 2v4m0 12v4M2 12h4m12 0h4M14 12a2 2 0 1 1-4 0 2 2 0 1 1 4 0Z',
  info: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 11v5m0-9v.5',
  help: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M8.9 9a3.2 3.2 0 1 1 5.1 2.6c-1.4.9-2 1.2-2 2.7m0 3.1v.1',
  star: 'm12 2 3 6.5 7 1-5 5 1.2 7L12 18l-6.2 3.5L7 14.5l-5-5 7-1Z',
  minus: 'M5 12h14',
  sidebar: 'M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Zm4 0v16',
  monitor: 'M4 4h16q1.5 0 1.5 1.5V16q0 1-1.5 1H4q-1.5 0-1.5-1V5.5Q2.5 4 4 4Zm8 13v4m-4 0h8',
  shuffle: 'M3 6h2c6 0 7 12 13 12h3m-3-3 3 3-3 3M3 18h2q2 0 4-3M15 8q1-2 4-2h2m-3-3 3 3-3 3',
  pin: 'm16 3 5 5m-6-4-6 5-4 .5-1 1 9.5 9.5 1-1 .5-4 5-6M3 21l6-6',
  moon: 'M20.6 14.4A9 9 0 0 1 9.6 3.4a9.1 9.1 0 1 0 11 11Z',
  sun: 'M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0ZM12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1',
  folder: 'M2.5 6q0-1.5 1.5-1.5h6l2.5 2.8H20q1.5 0 1.5 1.5V18q0 1.5-1.5 1.5H4q-1.5 0-1.5-1.5Z',
  fresh: 'M5 4h13a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6q-2 0-2-2V5q0-1 1-1ZM8 4v16m4-12h4',
}
</script>
<template>
  <svg
    v-if="paths[name as keyof typeof paths]"
    aria-hidden="true"
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.75"
    stroke-linecap="round"
    stroke-linejoin="round"
  >
    <path :d="paths[name as keyof typeof paths]" />
  </svg>
  <UiIcon v-else :name="name as SharedIcon" :width="size" :height="size" />
</template>
