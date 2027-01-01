<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { tagLabel, useLibraryViews } from './editor'
import { loadTree, organize, moveToFolder, moveToTag, type Detail, type Tag } from './library'

const props = defineProps<{ item: Detail; saving: boolean; loadError: string }>()
const { refresh, canWrite } = useLibraryViews()
const busy = ref(false)
const error = ref('')
const message = ref('')

const mode = ref<'tag' | 'folder'>()
const folders = ref<string[]>([])
const target = ref('')
const names: Record<string, string> = { artist: '作者', group: '社团', cosplayer: '角色扮演者' }
const authors = computed(() => props.item.tags.filter(t => Object.hasOwn(names, t.namespace)))
const grouped = computed(() => props.item.target_folder && props.item.target_folder !== '_unknown')

watch([() => props.item.target_folder, () => props.item.status, () => props.loadError], () => {
  message.value = error.value = ''
  mode.value = undefined
})

function choose(next?: 'tag') {
  error.value = message.value = ''
  mode.value = next
}

async function chooseFolder() {
  choose()
  busy.value = true
  target.value = ''
  try {
    const tree = await loadTree()
    const current = props.item.target_folder || '_unknown'
    folders.value = tree.map(node => node.name).filter(name => name !== '待整理' && name !== current)
    if (folders.value.length) mode.value = 'folder'
    else message.value = '暂无其他分组。'
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '无法读取目录。'
  } finally {
    busy.value = false
  }
}

async function submit(tag?: Tag) {
  if (!canWrite.value || busy.value || props.saving) return
  const moving = !!mode.value
  busy.value = true
  error.value = message.value = ''
  try {
    if (tag) await moveToTag(props.item.gid, tag)
    else if (mode.value === 'folder') await moveToFolder(props.item.gid, target.value)
    else await organize(props.item.gid)
    mode.value = undefined
    await refresh()
    if (props.loadError) return
    if (moving) message.value = grouped.value ? '已更新目标分组。' : '已设为未分组，不参与全库打包。'
    else if (!grouped.value) message.value = '已整理标题，还需选择分组。'
    else if (props.item.status !== 'packed') message.value = '已整理，打包后写入目标目录。'
    else message.value = '已整理，现有 CBZ 无需重打。'
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '整理失败，请重试。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <fieldset class="mt-4 min-w-0 rounded-xl bg-(--rail) p-3" aria-label="目标分组" :disabled="busy || saving || !!loadError || !canWrite">
    <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <p>
        <span class="text-xs text-slate-600">目标分组 · </span>
        <span v-if="grouped" class="font-semibold">{{ item.target_folder }}</span>
        <span v-else class="text-amber-800">未分组，无法入库</span>
      </p>
      <span v-if="authors.length > 1 && !mode" class="text-xs text-slate-600" title="可用「按标签分组」选择">多个候选分组</span>
      <span v-if="item.suggested_folder && item.suggested_folder !== '_unknown' && item.suggested_folder !== item.target_folder"
            class="text-xs text-teal-800">建议分组 · {{ item.suggested_folder }}</span>
    </div>
    <div v-if="!mode" class="actions mt-2 flex flex-wrap items-center gap-1.5">
      <button class="auto" title="按已保存的标题和标签整理" @click="submit()">自动整理</button>
      <button v-if="authors.length" class="secondary" @click="choose('tag')">按标签分组</button>
      <button class="secondary" @click="chooseFolder">选择已有分组</button>
    </div>
    <div v-else class="mt-2 flex flex-wrap gap-1.5">
      <template v-if="mode === 'folder'">
        <select v-model="target" aria-label="目标分组" class="min-w-0 flex-1 rounded-lg border border-slate-300 bg-white px-2">
          <option value="" disabled>选择目标分组</option>
          <option v-for="name in folders" :key="name" :value="name">{{ name === '_unknown' ? '未分组' : name }}</option>
        </select>
        <button class="primary" :disabled="!target" @click="submit()">确认分组</button>
      </template>
      <button v-for="tag in authors" v-else :key="tag.id" class="secondary max-w-full text-left wrap-anywhere" @click="submit(tag)">
        {{ names[tag.namespace] }} · {{ tagLabel(tag) }}
      </button>
      <button class="text-slate-600" @click="choose()">取消</button>
    </div>
    <p v-if="!loadError && !grouped && !mode" class="mt-2 text-xs text-slate-600">
      <template v-if="item.suggested_folder === '_unknown'">
        来源指定了未分组。可选择已有分组，或{{ authors.length ? '' : '在「编辑」中添加并保存作者标签后' }}点「按标签分组」。
      </template>
      <template v-else-if="authors.length || item.suggested_folder">可直接点「自动整理」尝试分组。</template>
      <template v-else>在「编辑」中添加作者或社团标签，保存后点「自动整理」。</template>
    </p>
    <p v-if="!loadError && (message || (grouped && item.status === 'pending'))" role="status" class="mt-1 text-xs text-teal-800">
      {{ message }}
      <template v-if="grouped && item.status === 'pending'">作品仍在「待整理」，会参与全库打包。</template>
    </p>
    <p v-if="error" role="alert" class="mt-1 text-xs text-rose-800">{{ error }}</p>
  </fieldset>
</template>

<style scoped>
button {
  padding-inline: 0.625rem;
  font-size: 0.8125rem;
}
button.auto { min-height: 34px; color: var(--accent); background: var(--tint); }
button.auto:enabled:hover { background: var(--color-teal-100); }
@container (width < 420px) {
  button { padding-inline: 0.375rem; }
  .actions button { flex: auto; white-space: nowrap; }
}
</style>
