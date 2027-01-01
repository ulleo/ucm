<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { Clipboard } from '@wailsio/runtime'
import { reveal, revealPacked } from './settings'
import { visitGallery, type Tag } from './library'
import { kinds } from './local'
import { useLibraryViews } from './editor'
import MangaCover from './MangaCover.vue'
import SeriesMembership from './SeriesMembership.vue'
import TagGroups from './TagGroups.vue'
import TagEditor from './TagEditor.vue'
import OrganizeManga from './OrganizeManga.vue'
import PackButton from './PackButton.vue'
import RemoveArchive from './RemoveArchive.vue'
import FetchTagsButton from './FetchTagsButton.vue'
import UiIcon from './UiIcon.vue'
import { states } from './status'

const props = defineProps<{ gid: string; locate?: boolean; seriesId?: number; outsidePage?: boolean }>()
const local = props.gid.startsWith('local:')
defineEmits<{ close: []; locate: []; searchTag: [tag: Tag] }>()
const { writable, editor } = useLibraryViews()
const session = editor(props.gid)
const { item, form, load, error, editing, saving, canSave, save, discard, dirty, hasDraft, feedback, tagInputs } = session
const { hasDraft: hasChapterDraft, saving: savingChapter, savingSpecial } = session.chapters
const fields = {
  sub_title: '子标题', title: '原标题',
  title_japanese: '日文标题', category: '分类', language: '语言',
}
const issueLabels = {
  scan: 'EhViewer 扫描失败', local: '本地扫描失败', webp: '原件 WebP 检查失败',
  archive: '登记包核验失败', target: '目标书库扫描失败', pack: '打包失败',
}

const content = ref<HTMLElement>()
const titleInput = ref<HTMLInputElement>()
watch(editing, active => {
  if (content.value) content.value.scrollTop = 0
  if (active) titleInput.value?.focus({ preventScroll: true })
}, { flush: 'post' })

const actionError = ref('')
const copied = ref('')
function parentDirectory(path: string) {
  const separator = path.startsWith('/') ? '/' : '\\'
  const parent = path.slice(0, path.lastIndexOf(separator))
  return !parent || /^[a-z]:$/i.test(parent) ? parent + separator : parent
}

async function open(action: 'source' | 'target' | 'gallery') {
  if (!item.value) return
  actionError.value = ''
  try {
    if (action === 'source') {
      const path = item.value.source_path
      await reveal(item.value.source_kind === 'zip' ? parentDirectory(path) : path)
    } else if (action === 'target') await revealPacked(props.gid)
    else await visitGallery(props.gid)
  } catch (cause) {
    actionError.value = cause instanceof Error ? cause.message : '打开失败，请重试。'
  }
}

async function copy(text: string, label: string) {
  try {
    await Clipboard.SetText(text)
    copied.value = '已复制' + label
  } catch {
    copied.value = '复制失败，请手动复制。'
  }
}

onMounted(load)
</script>

<template>
  <aside aria-label="漫画详情" class="flex min-h-0 min-w-0 flex-col overflow-hidden bg-white text-sm">
    <header class="max-h-[38%] shrink-0 overflow-auto border-b border-slate-200">
      <div class="shortcuts">
        <template v-if="item">
          <button aria-label="打开源目录"
                  :title="item.source_exists ? item.source_path : '源目录不存在或无法访问'"
                  :disabled="!item.source_path || !item.source_exists" @click="open('source')">
            <UiIcon name="folder" />{{ item.source_kind === 'zip' ? 'ZIP 所在目录' : '源目录' }}
          </button>
          <button aria-label="打开上次打包目录" :disabled="!item.packed_path"
                  :title="item.packed_path ? '打开上次打包所在目录 · ' + item.packed_path : '尚未打包，暂无目标目录'"
                  @click="open('target')">
            <UiIcon name="box" />打包目录
          </button>
          <button v-if="item.has_token && /^ehv:\d+$/.test(gid)" title="在默认浏览器中打开原站" @click="open('gallery')">
            原站
            <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
              <path d="M6 3H3v10h10v-3M8 2h6v6M14 2 7 9" />
            </svg>
          </button>
          <button v-if="locate" class="link ml-auto" @click="$emit('locate')"><UiIcon name="tree" />在树中定位</button>
        </template>
        <button class="close" title="关闭详情" @click="$emit('close')"><UiIcon name="close" /><span class="sr-only">关闭详情</span></button>
      </div>
      <p v-if="item && outsidePage" role="status" class="px-2 py-1 text-xs text-amber-800">当前作品不在本页</p>
      <p v-if="actionError" role="alert" class="mt-1 text-xs text-rose-800 wrap-anywhere">{{ actionError }}</p>
      <p v-if="error" role="alert" class="mt-1 text-rose-800 wrap-anywhere">{{ error }} <button class="secondary" @click="load">重试</button></p>
    </header>
    <p v-if="!item && !error" class="p-4 text-slate-500" role="status">正在加载详情…</p>
    <div v-if="item && form" ref="content" class="detail-content min-h-0 flex-1 overflow-auto leading-5 wrap-anywhere">
      <div class="flex items-start gap-4">
        <MangaCover :book="item" :name="item.final_title || item.title || gid" :series-id="seriesId"
                    @reader-error="actionError = $event" />
        <div class="min-w-0 flex-1">
          <h2 class="text-lg leading-6 font-semibold text-slate-900" :class="{ truncate: editing }" :title="item.final_title || item.title">{{ item.final_title || item.title }}</h2>
          <div class="mt-2 flex flex-wrap items-center gap-1.5 text-xs">
            <span class="rounded-md px-2 py-1" :class="states[item.status]?.color">
              {{ states[item.status]?.label || item.status }}{{ item.status === 'error' ? ' · 手动' : '' }}
            </span>
            <span v-if="item.issues?.length && item.status !== 'error'" class="rounded-md bg-rose-50 px-2 py-1 text-rose-800">有错误</span>
            <span v-if="item.packed_path && item.status !== 'packed'" class="rounded-md bg-amber-50 px-2 py-1 text-amber-800"
                  :title="item.packed_path">待重打</span>
            <span v-if="item.is_special" class="rounded-md bg-violet-50 px-2 py-1 text-violet-800">特典</span>
            <span class="text-slate-600">{{ [item.category, item.language].filter(Boolean).join(' · ') }}</span>
          </div>
          <p class="mt-2 truncate font-mono text-xs text-slate-500" :title="gid">{{ gid }}</p>
          <label v-if="editing" class="mt-2 block text-xs font-medium text-slate-600">
            整理后标题
            <input ref="titleInput" v-model="form.final_title" aria-label="整理后标题" class="field">
          </label>
        </div>
      </div>
      <section v-if="item.issues?.length" aria-label="待处理错误" class="mt-3 rounded-lg border border-rose-100 bg-rose-50 px-3 py-2">
        <div v-for="issue in item.issues" :key="issue.kind" class="mb-1.5 text-rose-950">
          <h3 class="flex items-center gap-1.5 text-[13px] font-semibold text-rose-800">
            <UiIcon name="error" class="size-4" />{{ issueLabels[issue.kind] }}
          </h3>
          <p class="mt-0.5 select-text text-[13px] whitespace-pre-wrap">{{ issue.reason }}</p>
        </div>
        <p class="text-xs leading-5 text-slate-600">修复后重新执行对应操作，成功后会自动清除该项。</p>
      </section>
      <details v-if="item.pack_warnings?.length" class="mt-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-[13px] text-amber-950">
        <summary class="cursor-pointer font-semibold text-amber-900">
          上次打包有 {{ item.pack_warnings.length }} 条警告{{ item.kept_original ? ' · 保留原图' : '' }}
        </summary>
        <div class="mt-1.5 max-h-44 space-y-1 overflow-auto select-text whitespace-pre-wrap">
          <p v-for="(warning, i) in item.pack_warnings" :key="i">{{ warning }}</p>
        </div>
      </details>
      <div v-if="!item.source_exists || (!local && !item.has_token && item.source_path)" class="mt-2 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-900">
        <p v-if="local">
          {{ item.source_path ? '原件不存在或无法访问。' : '未关联本地来源。' }}
          <template v-if="item.packed_path">请保留原 CBZ，核实归属后可用它重新打包。</template>
        </p>
        <p v-else-if="!item.source_path && item.packed_path">未关联下载源。请保留原 CBZ，核实归属后可用它重新打包。</p>
        <p v-else-if="!item.source_exists">源目录不存在或无法访问。<template v-if="item.packed_path">请保留上次打包的 CBZ。</template></p>
        <p v-if="!local && !item.has_token && item.source_path">缺少 EhViewer 元数据。<template v-if="writable">可在「漫画来源」中编辑 EhViewer，选择导出库后重新扫描。</template></p>
      </div>
      <TagGroups v-if="editing" :session="session" primary />
      <div v-if="editing" class="mt-3 grid grid-cols-3 gap-2 border-t border-slate-200 pt-3 text-xs text-slate-600">
        <label v-for="(label, key) in fields" :key="key" :class="{ 'col-span-3': key !== 'category' && key !== 'language' }">
          {{ label }}
          <input v-model="form[key]" :aria-label="label" class="field">
        </label>
        <label>整理状态
          <select v-model="form.status" aria-label="整理状态" class="field">
            <option v-for="(state, key) in states" :key="key" :value="key" :disabled="key === 'packed'">{{ state.label }}</option>
          </select>
        </label>
        <label class="col-span-3">备注
          <textarea v-model="form.notes" aria-label="备注" rows="2" class="field"></textarea>
        </label>
      </div>
      <OrganizeManga v-if="writable" :item="item" :saving="saving" :load-error="error" />
      <dl v-else class="metadata">
        <dt>目标分组</dt>
        <dd>{{ item.target_folder && item.target_folder !== '_unknown' ? item.target_folder : '未分组' }}</dd>
      </dl>
      <TagGroups v-if="!editing" :session="session" primary @search-tag="$emit('searchTag', $event)" />
      <dl class="metadata">
        <template v-if="!editing">
          <template v-if="item.title && item.final_title && item.final_title !== item.title"><dt>原标题</dt><dd>{{ item.title }}</dd></template>
          <template v-if="item.title_japanese"><dt>日文标题</dt><dd>{{ item.title_japanese }}</dd></template>
          <template v-if="item.sub_title"><dt>子标题</dt><dd>{{ item.sub_title }}</dd></template>
        </template>
        <dt>系列</dt>
        <dd>
          <label v-if="editing && item.series.length" class="mb-2 flex items-center gap-2">
            <input v-model="form.is_special" type="checkbox" aria-label="标记为特典" class="accent-teal-700"
                   :disabled="saving || savingSpecial || !!error">
            标记为特典（SP）
          </label>
          <p v-if="editing && item.series.length > 1" class="mb-2 text-xs text-slate-600">
            特典标记适用于本作的所有系列，编号分别更新。
          </p>
          <template v-for="series in item.series" :key="series.id">
            <SeriesMembership v-if="editing" :session="session" :gid="gid" :series="series" :special="form.is_special" />
            <div v-else>
              {{ series.name }} <span v-if="series.label ?? series.chapter" class="text-slate-600">{{ item.is_special ? '' : 'Ch.' }}{{ series.label ?? series.chapter }}</span>
            </div>
          </template>
          <span v-if="!item.series.length" class="text-slate-500">未加入系列</span>
        </dd>
        <template v-if="!editing">
          <dt>备注</dt><dd class="whitespace-pre-wrap" :class="{ 'text-slate-500': !item.notes }">{{ item.notes || '暂无备注' }}</dd>
        </template>
      </dl>
      <TagGroups :session="session" @search-tag="$emit('searchTag', $event)" />
      <TagEditor v-if="editing" :session="session" />
      <dl class="metadata border-t border-slate-200 pt-3 text-xs leading-5">
        <template v-if="local">
          <dt>本地来源</dt>
          <dd>{{ item.source_name || '未关联' }}<template v-if="item.source_kind"> · {{ kinds[item.source_kind] }}</template></dd>
          <dt>完整编号</dt>
          <dd class="font-mono select-text">{{ gid }} <button class="link" @click="copy(gid, '编号')">复制编号</button></dd>
          <template v-if="item.url"><dt>原始网址</dt><dd class="select-text">{{ item.url }}</dd></template>
        </template>
        <dt>{{ item.source_kind === 'zip' ? '原始 ZIP' : '源目录' }}</dt>
        <dd class="select-text">{{ item.source_path || '未记录' }}</dd>
        <dt>入库路径</dt>
        <dd class="select-text">
          <p v-if="item.packed_path && item.status !== 'packed'" class="text-amber-800">上次打包位置，待重打</p>
          {{ item.packed_path || '尚未入库' }}
          <RemoveArchive v-if="writable && item.packed_path" :gid="gid" :saving="saving || savingChapter" />
          <template v-if="!item.packed_path && item.final_title">
            <p>按标题复制 · {{ item.final_title }}.cbz</p>
            <button class="link" title="仅复制标题加扩展名，实际打包按系列和章节命名" @click="copy(item.final_title + '.cbz', '文件名')">复制文件名</button>
          </template>
        </dd>
      </dl>
      <p v-if="copied" class="text-xs text-slate-600" role="status">{{ copied }}</p>
    </div>
    <footer v-if="item && writable" class="flex shrink-0 flex-wrap items-center gap-2 border-t border-slate-200">
      <span v-if="feedback || (hasDraft && !saving)" role="status"
            class="feedback basis-full text-xs text-slate-600 wrap-anywhere">{{ feedback }} {{ dirty && !saving ? '有未保存修改' : '' }}
        <span v-if="hasChapterDraft" class="text-amber-800">章节编号待更新</span>
        <span v-if="tagInputs.size" class="text-amber-800">标签尚未添加</span>
        <span v-if="hasDraft && !saving"> · 打包使用已保存的资料</span>
      </span>
      <FetchTagsButton v-if="!local" :gids="[gid]" :disabled="saving" />
      <PackButton :item="item" :saving="saving" />
      <div class="edit-actions ml-auto flex items-center gap-3">
        <button v-if="!editing" class="primary shrink-0" :disabled="!canSave"
                :title="!canSave ? '写入已暂停，任务结束后可编辑' : undefined"
                @click="feedback = ''; editing = true">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" aria-hidden="true">
            <path d="M15 5l4 4M4 20l4.5-1L21 6.5a2.83 2.83 0 0 0-4-4L5 15z"/>
          </svg>
          编辑
        </button>
        <template v-else>
          <button class="shrink-0 text-slate-600" :class="hasDraft ? 'hover:bg-rose-50 hover:text-rose-800' : 'hover:bg-slate-50'" :disabled="saving || savingSpecial"
                  :title="hasDraft ? '仅放弃未保存的修改，已更新的章节和标签来源会保留' : undefined"
                  @click="discard">{{ hasDraft ? '放弃修改' : '返回浏览' }}</button>
          <button class="primary shrink-0" :disabled="!canSave || !dirty" @click="save()">{{ saving ? '保存中…' : '保存修改' }}</button>
        </template>
      </div>
    </footer>
  </aside>
</template>

<style scoped>
aside { container-type: inline-size; }
header { padding: 4px 9px; }
.shortcuts { display: flex; align-items: center; flex-wrap: wrap; gap: 2px; }
header button, button.link {
  flex: none;
  gap: 4px;
  padding: 6px 7px;
  font-size: 13px;
  color: var(--color-slate-600);
}
header button:enabled:hover { background: var(--soft); color: var(--ink); }
button.close { width: 32px; height: 32px; padding: 0; }
button.close:only-child { margin-left: auto; }
button.link { color: var(--accent); }
button.link:hover { background: var(--tint); color: var(--accent); }
.detail-content { padding: 18px 20px; }
footer { padding: 10px 16px; }
footer :deep([role=status]) { max-height: min(10vh, 80px); overflow: auto; }
footer :deep([role=status]:not(.feedback)) { order: -1; }
@container (width < 455px) {
  .detail-content { padding: 14px 16px; }
  footer { padding: 8px 12px; gap: 6px; }
  footer :deep(button:not(.force-action)) { padding-inline: 8px; font-size: 13px; }
}
@container (width < 400px) {
  header { padding-inline: 6px; }
  header button { padding-inline: 5px; }
  header button[aria-label] :deep(svg) { display: none; }
  footer { padding-inline: 8px; gap: 4px; }
  footer :deep(button:not(.force-action)) { padding-inline: 6px; }
  .detail-content { padding: 12px; }
}
.field {
  display: block;
  width: 100%;
  margin-top: 0.25rem;
  border: 1px solid var(--color-slate-300);
  border-radius: 0.5rem;
  padding: 0.35rem 0.5rem;
  color: var(--color-slate-800);
  font-size: 0.875rem;
  line-height: 1.25rem;
  background: white;
}
.metadata {
  margin-top: 0.875rem;
  display: grid;
  grid-template-columns: 4rem minmax(0, 1fr);
  gap: 0.5rem;
}
.metadata dt {
  font-size: 0.75rem;
  color: var(--color-slate-500);
}
</style>
