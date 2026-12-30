<script setup lang="ts">
const paths = {
  network: 'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0ZM3 12h18M12 3c5 5 5 13 0 18-5-5-5-13 0-18Z',
  device: 'M7 4q0-2 2-2h6q2 0 2 2v16q0 2-2 2H9q-2 0-2-2zM11 18h2',
  read: 'M12 6C9 4 5 4 2 5v14c3-1 7-1 10 1 3-2 7-2 10-1V5c-3-1-7-1-10 1v14',
  plus: 'M12 5v14M5 12h14',
  scan: 'M3 8V5a2 2 0 0 1 2-2h3m8 0h3a2 2 0 0 1 2 2v3M3 16v3a2 2 0 0 0 2 2h3m8 0h3a2 2 0 0 0 2-2v-3M3 12h18M8 8h8M8 16h5',
  library: 'M3 4h4v16H3zm4 1h5v15H7zm6 1 4-1 4 14-4 1zM3 8h4M3 16h4',
  box: 'M3 7l9-5 9 5v10l-9 5-9-5zm0 0 9 5 9-5m-9 5v10M7.5 4.5l9 5',
  settings: 'M3 7h5m4 0h9M3 17h9m4 0h5M12 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zm5 10a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0z',
  down: 'm6 9 6 6 6-6',
  folder: 'M2.5 18V5a1 1 0 0 1 1-1H10l2 3h7a1 1 0 0 1 1 1v3M3 19l3-8h16l-3 8z',
  check: 'm8 12 3 3 5-6m-4-7 8 3v6q0 7-8 11-8-4-8-11V5z',
  tag: 'M3 3h8l10 10-8 8L3 11zM9 8a1 1 0 1 1-2 0 1 1 0 0 1 2 0z',
  list: 'M9 5h12M9 12h12M9 19h12M3 5h1M3 12h1M3 19h1',
  tree: 'M3 3h6v5H3zm12 7h6v4h-6zm0 7h6v4h-6zM6 8v11h9m-9-7h9',
  search: 'M17 10.5a6.5 6.5 0 1 1-13 0 6.5 6.5 0 0 1 13 0zM15.5 15.5 21 21',
  close: 'm6 6 12 12M6 18 18 6',
  previous: 'm15 6-6 6 6 6',
  restore: 'M3 4v6h6M3 10a9 9 0 1 1 2 8M12 7v5l3 2',
  next: 'm9 6 6 6-6 6',
}
defineProps<{ name: keyof typeof paths }>()
</script>

<template>
  <svg aria-hidden="true" width="17" height="17" class="shrink-0" viewBox="0 0 24 24" fill="none"
       stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
    <path :d="paths[name]" />
  </svg>
</template>
