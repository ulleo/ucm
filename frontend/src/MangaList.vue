<script setup lang="ts">
import { computed, ref } from 'vue'
import { states } from './status'
import { useLibraryViews } from './editor'
import UiIcon from './UiIcon.vue'
import type { Page } from './library'

const props = defineProps<{ data: Page; busy: boolean; filtered: boolean; canAdd?: boolean; selected?: string }>()
defineEmits<{ sources: []; changePage: [page: number]; select: [gid: string] }>()
const pages = computed(() => Math.ceil(props.data.total / props.data.page_size) || 1)
const { hasDraft } = useLibraryViews()
const scroller = ref<HTMLElement>()
defineExpose({ scroller })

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
           class="@container flex min-w-0 flex-1 flex-col overflow-hidden rounded-xl border border-slate-200 bg-white shadow-xs">
    <div ref="scroller" class="flex min-h-0 flex-1 flex-col overflow-auto">
      <table class="w-full table-fixed text-left text-sm">
        <thead class="sticky top-0 z-10 bg-slate-50 text-xs text-slate-600">
          <tr>
            <th>标题</th>
            <th class="w-24">状态</th>
            <th class="category w-24">分类</th>
            <th class="language w-20">语言</th>
            <th class="gid w-32">GID</th>
            <th class="added w-44" aria-sort="descending" title="首次添加到整理库的时间（本地时间）">添加时间 ↓</th>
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
                <span v-if="item.gid.startsWith('local:')" :title="item.source_name || '未关联本地来源'"
                      class="max-w-1/3 shrink-0 truncate rounded bg-teal-50 px-1.5 py-0.5 text-xs text-teal-800">
                  {{ item.source_name || '本地 · 无源' }}
                </span>
                <span v-else-if="!item.has_token" class="shrink-0 text-xs text-amber-800" title="缺少 EhViewer 元数据">缺资料</span>
              </div>
            </td>
            <td>
              <span class="inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-xs font-medium" :class="states[item.status]?.color">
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
        <p v-if="data.stats.total">试试其他关键词，或清除筛选。</p>
        <template v-else-if="data.writable">
          <p>从本地目录或 EhViewer 导入，整理分组后打包到目标目录。</p>
          <button class="primary my-1" aria-haspopup="dialog" :disabled="!canAdd" @click="$emit('sources')">
            <UiIcon name="folder" />添加漫画来源
          </button>
          <p class="text-xs">已有打包好的书库？在「更多工具」中选择「从 CBZ 恢复」。</p>
        </template>
      </div>
    </div>
    <footer class="flex shrink-0 items-center gap-2 border-t border-slate-200 px-4 py-2 text-[13px] text-slate-600 tabular-nums">
      <span class="mr-auto" aria-live="polite">
        <template v-if="busy">正在搜索…</template>
        <template v-else>{{ filtered ? '筛选结果' : '共' }} {{ data.total }} 本</template>
      </span>
      <button class="secondary" :disabled="busy || data.page <= 1" @click="$emit('changePage', data.page - 1)">
        <UiIcon name="previous" class="size-3.5" />上一页
      </button>
      <span class="min-w-12 text-center" aria-live="polite">{{ data.page }} / {{ pages }}</span>
      <button class="secondary" :disabled="busy || data.page >= pages" @click="$emit('changePage', data.page + 1)">
        下一页<UiIcon name="next" class="size-3.5" />
      </button>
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
th { height: 2.25rem; font-weight: 500; box-shadow: inset 0 -1px var(--color-slate-200); }
td { height: 2.75rem; color: var(--color-slate-600); font-size: 0.8125rem; }
th:first-child, td:first-child { padding-left: 1.125rem; }
tr.selected { background: #e6f5f2; box-shadow: inset 3px 0 var(--color-teal-600); }
button.title { color: var(--color-slate-800); padding: 0.15rem 0; min-width: 0; text-align: left; }
tr:hover button.title, tr.selected button.title { color: var(--color-teal-800); }
footer button { font-size: 0.8125rem; min-height: 2rem; padding: 0.25rem 0.6rem; }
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
}
@container (width < 660px) {
  .category, .language { display: none; }
}
@container (width < 480px) {
  .gid { display: none; }
  footer { padding-inline: 0.625rem; gap: 0.25rem; }
  footer button { padding-inline: 0.4rem; }
}
@media (max-height: 640px) {
  td { height: 2.5rem; }
  footer { padding-block: 0.375rem; }
}
</style>
