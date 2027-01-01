<script setup lang="ts">
import { computed, ref } from 'vue'
import { states } from './status'
import { useLibraryViews } from './editor'
import ListPager from './ListPager.vue'
import ListSort from './ListSort.vue'
import UiIcon from './UiIcon.vue'
import type { Page } from './library'
import type { ListOrder } from './listView'

const props = defineProps<{ data: Page; order: ListOrder; busy: boolean; filtered: boolean; canAdd?: boolean; selected?: string; emptyHint?: string }>()
const emit = defineEmits<{ sources: []; changePage: [page: number]; select: [gid: string]; sort: [order: ListOrder] }>()
const pages = computed(() => Math.ceil(props.data.total / props.data.page_size) || 1)
const { hasDraft, hasTarget } = useLibraryViews()
const scroller = ref<HTMLElement>()
defineExpose({ scroller })

const columns = [
  { key: 'title', label: '标题', style: '' },
  { key: 'status', label: '状态', style: 'w-24' },
  { key: 'category', label: '分类', style: 'category w-24' },
  { key: 'language', label: '语言', style: 'language w-20' },
  { key: 'gid', label: 'GID', style: 'gid w-32' },
  { key: 'created_at', label: '添加时间', style: 'added w-44' },
]
const active = computed(() => props.order.key ? props.order : { key: 'created_at', descending: true })

function sort(order: ListOrder) {
  emit('sort', order.key === 'created_at' && order.descending ? { key: '', descending: false } : order)
}

function nextOrder(key: string): ListOrder {
  if (props.order.key !== key) return { key, descending: false }
  return props.order.descending ? { key: '', descending: false } : { key, descending: true }
}

function sortHint(key: string) {
  const next = nextOrder(key)
  if (!next.key) return '恢复默认顺序'
  return next.descending ? '降序排列' : '升序排列'
}

const date = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
})

function formatDate(value?: string) {
  if (!value) return '-'
  const time = Date.parse(value)
  return Number.isNaN(time) ? '-' : date.format(time)
}
</script>

<template>
  <section aria-label="漫画列表" :aria-busy="busy"
           class="@container flex min-w-0 flex-1 flex-col overflow-hidden bg-white">
    <div ref="scroller" class="flex min-h-0 flex-1 flex-col overflow-auto">
      <table class="w-full table-fixed text-left text-sm">
        <thead class="sticky top-0 z-10 bg-slate-50 text-xs text-slate-600">
          <tr>
            <th v-for="{ key, label, style } in columns" :key="key" :class="style" scope="col"
                :aria-sort="key === active.key ? (active.descending ? 'descending' : 'ascending') : undefined">
              <div class="flex items-center gap-2">
                <button type="button" :disabled="busy || !data.stats.total" @click="sort(nextOrder(key))"
                        :title="(key === 'created_at' ? '首次添加到整理库的时间（本地时间） · ' : '') + sortHint(key)"
                        :aria-label="label + '，' + sortHint(key)">
                  {{ label }}{{ key === active.key ? (active.descending ? ' ↓' : ' ↑') : '' }}
                </button>
                <ListSort v-if="key === 'title'" class="compact-order" label="漫画列表" :fields="columns" :model-value="active"
                          :disabled="busy || !data.stats.total" @update:model-value="sort" />
              </div>
            </th>
          </tr>
        </thead>
        <tbody class="divide-y divide-slate-100">
          <tr v-for="item in data.items" :key="item.gid" class="hover:bg-slate-50"
              :class="{ selected: selected === item.gid, 'cursor-pointer': !busy }"
              @click="!busy && $emit('select', item.gid)">
            <td>
              <div class="flex items-center gap-2">
                <button class="title" :disabled="busy" :title="item.final_title || item.title" :aria-pressed="selected === item.gid">
                  <span class="truncate">{{ item.final_title || item.title || item.gid }}</span>
                </button>
                <span v-if="hasDraft(item.gid)" class="shrink-0 rounded bg-amber-50 px-1.5 py-0.5 text-xs text-amber-800"
                      title="有未保存的修改，点击作品继续编辑">草稿</span>
                <span v-if="item.has_warning" :title="item.kept_original ? '转码时有页面保留原图' : '打包有警告'"
                      :aria-label="item.kept_original ? '保留原图' : '打包有警告'" class="shrink-0 text-amber-700">
                  <UiIcon :name="item.kept_original ? 'original' : 'warning'" class="size-4" />
                </span>
                <span v-if="item.gid.startsWith('local:')" :title="item.source_name || '未关联本地来源'"
                      class="max-w-1/3 shrink-0 truncate rounded bg-slate-100 px-1.5 py-0.5 text-xs text-slate-600">
                  {{ item.source_name || '本地 · 无源' }}
                </span>
                <span v-else-if="!item.has_token" class="shrink-0 text-xs text-amber-800" title="缺少 EhViewer 元数据">缺资料</span>
              </div>
            </td>
            <td>
              <span class="inline-flex items-center gap-1.5 rounded-full px-2 py-1 text-xs font-medium" :class="states[item.status]?.color">
                <span class="size-1.5 rounded-full bg-current opacity-75"></span>{{ states[item.status]?.label || item.status }}
              </span>
            </td>
            <td class="category" :title="item.category">{{ item.category || '-' }}</td>
            <td class="language" :title="item.language">{{ item.language || '-' }}</td>
            <td class="gid font-mono text-xs" :title="item.gid">{{ item.gid }}</td>
            <td class="added tabular-nums">{{ formatDate(item.created_at) }}</td>
          </tr>
        </tbody>
      </table>
      <div v-if="!data.total" class="m-auto flex flex-col items-center gap-2 p-4 text-center text-sm text-slate-500">
        <UiIcon :name="data.stats.total ? 'search' : 'library'" class="size-8 text-teal-700" />
        <p class="font-medium text-slate-700">{{ data.stats.total ? '没有匹配的漫画' : '工作库中还没有漫画' }}</p>
        <p v-if="data.stats.total" class="max-w-sm leading-6">{{ emptyHint || '试试其他关键词，或清除筛选。' }}</p>
        <template v-else-if="data.writable">
          <p>从本地目录或 EhViewer 导入，整理分组后打包到目标目录。</p>
          <button class="primary my-1" aria-haspopup="dialog" :disabled="!canAdd" @click="$emit('sources')">
            <UiIcon name="folder" />添加漫画来源
          </button>
          <p v-if="hasTarget()" class="text-xs">已有打包好的书库？在「更多工具」中选择「从 CBZ 恢复」。</p>
          <div v-else-if="canAdd" class="text-xs leading-5">
            <p>有 UCM 备份？打开「设置 → 备份与恢复」。</p>
            <p>只有 CBZ？先在「设置」中选择目标书库，再用「更多工具 → 从 CBZ 恢复」。</p>
          </div>
        </template>
      </div>
    </div>
    <footer class="flex shrink-0 flex-wrap items-center gap-2 border-t border-slate-200 px-4 py-2 text-[13px] text-slate-600 tabular-nums">
      <span class="mr-auto" aria-live="polite">
        <template v-if="busy">正在搜索…</template>
        <template v-else>{{ filtered ? '筛选结果' : '共' }} {{ data.total }} 本</template>
      </span>
      <ListPager label="漫画列表" :page="data.page" :pages="pages" :disabled="busy" @change="$emit('changePage', $event)" />
    </footer>
  </section>
</template>

<style scoped>
th, td {
  padding-inline: 0.875rem;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
th { height: 2.5rem; font-weight: 500; box-shadow: inset 0 -1px var(--line); }
th button { flex: 1; height: 2.125rem; justify-content: flex-start; gap: 0.25rem; padding: 0; font-size: inherit; outline-offset: -2px; }
th:not([aria-sort]) button:is(:hover, :focus-visible)::after { content: '↕'; color: var(--muted); }
th[aria-sort], th button:enabled:hover { color: var(--color-teal-800); }
.compact-order { display: none; }
td { height: 2.875rem; color: var(--color-slate-600); font-size: 0.8125rem; }
td.gid, td.added { color: var(--muted); font-size: 12px; }
th:first-child, td:first-child { padding-left: var(--gutter); }
tr.selected { background: var(--tint); }
button.title { color: var(--ink); padding: 0.15rem 0; min-width: 0; text-align: left; font-weight: 450; }
tr.selected button.title { font-weight: 620; }
tr:hover button.title, tr.selected button.title { color: var(--color-teal-800); }
@container (width < 896px) {
  th, td { padding-inline: 0.5rem; }
  th:nth-child(2) { width: 5rem; }
  th.category { width: 4.5rem; }
  th.language { width: 4rem; }
  th.gid { width: 7rem; }
  th.added { width: 8.75rem; }
}
@container (width < 760px) {
  .added { display: none; }
  .compact-order { display: flex; }
}
@container (width < 660px) {
  .category, .language { display: none; }
}
@container (width < 480px) {
  .gid { display: none; }
  footer { padding-inline: 0.625rem; gap: 0.25rem; }
}
@media (max-height: 640px) {
  th { height: 2.25rem; }
  td { height: 2.5rem; }
  footer { padding-block: 0.375rem; }
}
</style>
