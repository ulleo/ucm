<template>
  <header class="desktop-toolbar">
    <slot />
  </header>
</template>

<style scoped>
.desktop-toolbar {
  --toolbar-gap: 12px;
  display: flex;
  align-items: center;
  flex: none;
  gap: var(--toolbar-gap);
  height: var(--toolbar-height);
  padding-inline: var(--gutter);
  background: var(--surface);
  color: var(--ink);
  box-shadow: inset 0 -1px var(--line);
}
.desktop-toolbar :deep(.toolbar-context) {
  min-width: 0;
  height: 36px;
  border-left: 1px solid var(--line);
  padding-left: var(--toolbar-gap);
}
@media (max-width: 960px) {
  .desktop-toolbar { --toolbar-gap: 8px; }
}
</style>
