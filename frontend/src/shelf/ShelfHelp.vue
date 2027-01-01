<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import Icon from './ShelfIcon.vue'

defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement>()
const mac = navigator.platform.includes('Mac')
const sections = [
  {
    title: '浏览书架', icon: 'grid',
    rows: [
      ['选择作品', '←', '↑', '↓', '→'],
      ['最左列进分类栏 / 回到书目', '←', '→'],
      ['查看详情', 'Enter'],
      ['开始或继续阅读', '空格'],
      ['搜索全库', '/', '或', mac ? '⌘ K' : 'Ctrl K'],
      ['选择候选标签', '↑', '↓'],
    ],
    tip: '单击封面看详情，悬停可直接阅读。',
  },
  {
    title: '作品详情', icon: 'book',
    rows: [
      ['选择继续阅读或从头阅读', '←', '→'],
      ['在按钮、页签和章节间移动', '↑', '↓'],
      ['切换「章节」和「作品资料」', '←', '→'],
      ['确认选择或查看章节详情', 'Enter'],
      ['选章后从该章首页读', '空格'],
      ['滚动作品资料', '↑', '↓'],
    ],
    tip: '点章节缩略图看资料，点章名从首页读。',
  },
] as const

onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <dialog ref="dialog" aria-labelledby="shelf-help-title" @cancel.prevent="$emit('close')" @click.self="$emit('close')">
    <div class="sheet">
      <header>
        <h2 id="shelf-help-title">书架操作说明</h2>
        <button class="icon" aria-label="关闭操作说明" @click="$emit('close')"><Icon name="close" /></button>
      </header>
      <div class="columns">
        <section v-for="section in sections" :key="section.title">
          <h3><Icon :name="section.icon" :size="16" />{{ section.title }}</h3>
          <dl>
            <div v-for="[label, ...keys] in section.rows" :key="label">
              <dt>{{ label }}</dt>
              <dd>
                <template v-for="key in keys" :key="key">
                  <span v-if="key === '或'">或</span><kbd v-else>{{ key }}</kbd>
                </template>
              </dd>
            </div>
          </dl>
          <p>{{ section.tip }}</p>
        </section>
      </div>
      <dl class="common">
        <div><dt>跳到已加载的首项 / 末项</dt><dd><kbd>Home</kbd><kbd>End</kbd></dd></div>
        <div><dt>逐层返回或关闭面板</dt><dd><kbd>Esc</kbd> 或 <kbd>退格</kbd></dd></div>
        <div><dt>按浏览顺序后退 / 前进</dt><dd>鼠标侧键 或 <kbd>{{ mac ? '⌘ [' : 'Alt ←' }}</kbd><kbd>{{ mac ? '⌘ ]' : 'Alt →' }}</kbd></dd></div>
        <div><dt>打开或关闭操作说明</dt><dd><kbd>H</kbd></dd></div>
      </dl>
    </div>
  </dialog>
</template>

<style scoped>
dialog {
  margin: auto;
  padding: 0;
  width: min(704px, 94vw);
  max-height: 94vh;
  border: 1px solid var(--line);
  border-radius: 16px;
  background: var(--surface);
  color: var(--ink);
  box-shadow: var(--shadow);
  font-size: 14px;
}
dialog::backdrop { background: #0c17295c; backdrop-filter: blur(4px); }
.sheet { padding: 20px 26px 22px; }
header, h3, dl > div, dd { display: flex; align-items: center; }
header, dl > div { justify-content: space-between; }
header { margin-bottom: 18px; }
header button { margin-right: -7px; }
h2 { font-size: 20px; font-weight: 650; }
.columns { display: grid; grid-template-columns: 1fr 1fr; gap: 36px; }
h3 { gap: 7px; color: var(--accent); font-weight: 600; margin-bottom: 7px; }
dl > div { min-height: 36px; gap: 8px; }
dd { gap: 5px; color: var(--muted); font-size: 13px; white-space: nowrap; }
kbd {
  min-width: 25px;
  padding: 1px 6px 2px;
  font: 500 13px/19px system-ui, sans-serif;
  text-align: center;
  background: var(--soft);
  border: 1px solid var(--line);
  box-shadow: 0 1px var(--line);
  border-radius: 5px;
  color: var(--ink);
}
p { color: var(--muted); font-size: 13px; margin-top: 8px; }
.common { border-top: 1px solid var(--line); padding-top: 12px; margin-top: 18px; }
@media (max-height: 570px) {
  .sheet { padding-block: 12px 14px; }
  header, h3 { margin-bottom: 6px; }
  dl > div { min-height: 32px; }
  .common { margin-top: 12px; padding-top: 8px; }
}
</style>
