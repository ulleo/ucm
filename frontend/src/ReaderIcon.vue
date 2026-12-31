<script setup lang="ts">
const paths = {
  minus: 'M4 12h16',
  plus: 'M4 12h16M12 4v16',
  back: 'M20 12H4m7-7-7 7 7 7',
  prev: 'M4 5v14M19 5 9 12l10 7Z',
  next: 'M20 5v14M5 5l10 7-10 7Z',
  full: 'M4 9V4h5m6 0h5v5m0 6v5h-5m-6 0H4v-5',
  exit: 'M9 4v5H4m16 0h-5V4m0 16v-5h5M4 15h5v5',
  close: 'M5 5l14 14M19 5 5 19',
  gear: 'M9.5 3 10 1.9h4L15 5l2 .9 3-.6 2 3.5-2.1 2.4v2.1l2.1 2.2-2 3.5-3-.6-2 .8-1 3.1h-4l-1-3.1-2-.8-3 .6-2-3.5 2.1-2.3V11L2 8.8l2-3.5 3 .6L9 5Z M15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0',
  help: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M8.9 9a3.2 3.2 0 1 1 5.1 2.6c-1.4.9-2 1.2-2 2.7m0 3.1v.1',
  keyboard: 'M4 5h16q2 0 2 2v10q0 2-2 2H4q-2 0-2-2V7q0-2 2-2ZM6 9h.1m3.9 0h.1m3.9 0h.1m3.9 0h.1M6 12h.1m3.9 0h.1m3.9 0h.1m3.9 0h.1M8 15h8',
  right: 'm10 6 6 6-6 6',
  retry: 'M3 4v6h6M3 10a9 9 0 1 1 2 8',
}
defineProps<{ name: keyof typeof paths }>()
</script>

<template>
  <svg class="shrink-0" aria-hidden="true" width="19" height="19" viewBox="0 0 24 24" fill="none"
       stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
    <path :d="paths[name]" />
  </svg>
</template>
