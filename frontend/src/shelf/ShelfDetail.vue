<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { states } from '../status'
import { coverUrl, type Card, type Member, type Tag } from './api'
import type { useHistory } from './history'
import { chapterNumber, metadata, pageCounts, tagKey, tagLabel, tagType } from './display'
import Cover from './ShelfCover.vue'
import Icon from './ShelfIcon.vue'

const props = defineProps<{
  sourceKey: string
  epoch: string
  card: Card
  chapter: string
  history: ReturnType<typeof useHistory>
}>()
const emit = defineEmits<{
  back: []
  chapter: [bookId: string]
  read: [card: Card, member: Member, page: number, offset?: number, imageId?: string]
  tag: [tag: Tag]
}>()

const selected = computed(() => props.card.members.find(m => m.bookId === props.chapter))
const series = computed(() => !!props.card.seriesId && !props.chapter)
const members = computed(() => selected.value ? [selected.value] : props.card.members)
const info = computed(() => metadata(members.value))
const status = computed(() => states[members.value[0]?.status as keyof typeof states]?.label || '未入库')
const readable = computed(() => members.value.filter(m => m.readable))
const state = computed(() => props.history(selected.value ? { ...props.card, members: members.value } : props.card))
const progress = computed(() => state.value.progress)
const finished = computed(() => state.value.complete)
const percent = computed(() => finished.value ? 100 : Math.min(99, Math.round(progress.value * 100)))
const current = computed(() => state.value.updated && !state.value.complete
  ? state.value.resume?.member.bookId || state.value.last?.member.bookId
  : '')
const showInfo = ref(false)
const list = ref<HTMLElement>()

function chapterPages(member: Member) {
  if (!member.pageCount) return '页数未知'
  const visit = state.value.visitFor(member)
  const position = visit && !visit.completed && visit.page <= member.pageCount ? visit.page + ' / ' : ''
  return position + member.pageCount + ' 页'
}

function locate(bookId: string, smooth = false) {
  const grid = list.value
  const item = grid?.children[props.card.members.findIndex(m => m.bookId === bookId)] as HTMLElement | undefined
  if (grid && item) {
    const top = item.offsetTop - (grid.clientHeight - item.offsetHeight) / 2
    grid.scrollTo({ top, behavior: smooth ? 'smooth' : 'auto' })
  }
}

onMounted(() => { if (current.value) locate(current.value) })
watch(() => props.chapter, (chapter, previous) => {
  const grid = list.value
  if (chapter || !grid) return
  const item = grid.children[props.card.members.findIndex(m => m.bookId === previous)] as HTMLElement | undefined
  if (item && (item.offsetTop + item.offsetHeight <= grid.scrollTop || item.offsetTop >= grid.scrollTop + grid.clientHeight)) {
    locate(previous)
  }
}, { flush: 'post' })
</script>

<template>
  <section class="detail">
    <div class="spread">
      <nav class="trail">
        <button @click="emit('back')">
          <Icon name="back" />{{ chapter ? '返回系列' : '返回书架' }}
        </button>
        <span v-if="chapter">{{ card.title }}</span>
      </nav>
      <p v-if="chapter && !selected">该章节已移出系列，请返回系列详情。</p>
      <template v-else>
        <aside>
          <div class="jacket">
            <Cover :src="coverUrl(sourceKey, epoch, selected?.bookId || card.cover)" />
          </div>
          <div v-if="progress > 0" class="progress">
            <span v-if="finished"><Icon name="check" :size="15" /> 已读完</span>
            <span v-else-if="series || selected">阅读进度</span>
            <span v-else-if="state.last">已读至第 {{ state.last.page }} 页</span>
            <b>{{ percent }}%</b>
            <div><i :style="{ width: percent + '%' }" /></div>
          </div>
        </aside>
        <div class="content">
          <header>
            <h1 v-if="selected">{{ chapterNumber(selected) }} {{ selected.title }}</h1>
            <h1 v-else>{{ card.title }}</h1>
            <div class="byline">
              <span v-for="row in info.authors" :key="row.namespace">{{ tagType(row.namespace) }}
                <button v-for="{ tag, label } in row.items" :key="tagKey(tag)" :title="tagLabel(tag, true)"
                        @click="emit('tag', tag)">{{ label }}</button>
              </span>
              <span v-if="series">
                共 {{ members.length }} 章
                <template v-if="readable.length < members.length"> · {{ readable.length }} 章可读</template>
                · {{ pageCounts(members) }}
              </span>
              <span v-else>{{ status }} · {{ pageCounts(members) }}</span>
              <span v-if="info.groups"><Icon name="folder" :size="15" />{{ info.groups }}</span>
            </div>
          </header>
          <div class="actions">
            <span v-if="!readable.length" class="notice">
              <Icon name="clock" :size="17" />{{ members[0]?.reason || '暂时无法阅读' }}
            </span>
            <button v-else-if="!state.updated || finished" class="start" @click="emit('read', card, readable[0], 1)">
              <Icon name="book" />{{ progress ? '从头阅读' : '开始阅读' }}
            </button>
            <template v-else>
              <button v-if="state.resume" class="start" @click="emit('read', card, state.resume.member, state.resume.page, state.resume.offset, state.resume.imageId)">
                <Icon name="book" />继续阅读
                <small>
                  <template v-if="series && chapterNumber(state.resume.member)">{{ chapterNumber(state.resume.member) }} · </template>
                  第 {{ state.resume.page }} 页
                </small>
              </button>
              <span v-else class="notice"><Icon name="clock" :size="17" />等待更新</span>
              <button class="restart" @click="emit('read', card, readable[0], 1)">
                <Icon name="rotate" :size="16" />从头阅读
              </button>
            </template>
          </div>
          <div class="section-header">
            <template v-if="series">
              <button :aria-pressed="!showInfo" @click="showInfo = false">章节</button>
              <button :aria-pressed="showInfo" @click="showInfo = true">作品资料</button>
              <div v-if="!showInfo" class="jump">
                <button @click="list?.scrollTo({ top: 0, behavior: 'smooth' })">
                  <Icon name="up" :size="15" />回到开头
                </button>
                <button v-if="current" @click="locate(current, true)">
                  <Icon name="locate" :size="15" />定位当前章节
                </button>
              </div>
            </template>
            <h2 v-else>作品资料</h2>
          </div>
          <div v-if="card.seriesId" v-show="series && !showInfo" ref="list" class="chapters">
            <article v-for="m in card.members" :key="m.bookId"
                     :class="{ active: current === m.bookId, done: state.visitFor(m)?.completed }">
              <button class="thumb" :title="'查看详情 · ' + m.title" :aria-label="'查看详情 · ' + m.title"
                      @click="emit('chapter', m.bookId)">
                <Cover :src="coverUrl(sourceKey, epoch, m.cover || m.bookId)" />
                <span><Icon name="info" /></span>
              </button>
              <button class="read-chapter" :disabled="!m.readable"
                      :title="!m.readable ? m.reason : '从首页阅读 · ' + m.title"
                      @click="emit('read', card, m, 1)">
                <strong>
                  {{ chapterNumber(m) || m.title }}
                  <Icon v-if="current === m.bookId" name="book" :size="15" />
                  <Icon v-else-if="state.visitFor(m)?.completed" name="check" :size="15" />
                </strong>
                <span>{{ m.subtitle || (chapterNumber(m) ? m.title : '') }}</span>
                <small v-if="!m.readable">{{ m.status === 'packed' ? '暂不可读' : '未入库' }}</small>
                <small v-else>{{ chapterPages(m) }}</small>
              </button>
            </article>
          </div>
          <dl v-show="!series || showInfo" :key="chapter" class="info">
            <template v-if="!series && members[0]?.subtitle">
              <dt>子标题</dt><dd>{{ members[0].subtitle }}</dd>
            </template>
            <template v-if="!series && members[0]?.series?.length">
              <dt>系列</dt><dd>{{ members[0].series.join('、') }}</dd>
            </template>
            <template v-if="info.languages"><dt>语言</dt><dd>{{ info.languages }}</dd></template>
            <template v-if="info.categories"><dt>分类</dt><dd>{{ info.categories }}</dd></template>
            <template v-for="row in info.tags" :key="row.namespace">
              <dt>{{ tagType(row.namespace) }}</dt>
              <dd class="tags">
                <button v-for="{ tag, label } in row.items" :key="tagKey(tag)" :title="tagLabel(tag, true)"
                        @click="emit('tag', tag)">{{ label }}</button>
              </dd>
            </template>
            <template v-if="!info.tags.length"><dt>标签</dt><dd>暂无标签</dd></template>
            <dt>备注</dt><dd>{{ info.notes || '暂无备注' }}</dd>
          </dl>
        </div>
      </template>
    </div>
  </section>
</template>

<style scoped>
.detail {
  container-type: size;
  flex: 1;
  height: 100%;
  min-height: 0;
  min-width: 0;
  background: var(--surface);
  color: var(--ink);
  font-size: 14px;
  font-variant-numeric: tabular-nums;
}
.spread {
  display: grid;
  grid-template-columns: min(clamp(176px, 20cqw, 226px), 44cqh) minmax(0, 1fr);
  grid-template-rows: 30px minmax(0, 1fr);
  gap: clamp(12px, 2.8cqh, 26px) clamp(24px, 3.5cqw, 50px);
  height: 100%;
  max-width: 1410px;
  margin: auto;
  padding: clamp(10px, 2.6cqh, 24px) clamp(20px, 3.8cqw, 52px) 0;
}
.trail, .trail button, .progress span, .byline, .byline span, .actions, .actions > *,
.section-header, .jump, .jump button, .read-chapter strong {
  display: flex;
  align-items: center;
  gap: 7px;
}
.trail { grid-column: 1 / -1; color: var(--muted); }
.trail button { height: 100%; white-space: nowrap; }
.trail span { margin-left: 9px; padding-left: 16px; border-left: 1px solid var(--line); }
.trail button:hover, .jump button:hover, .byline button { color: var(--accent); }
.byline button:hover { text-decoration: underline; text-underline-offset: 3px; }
.jacket {
  overflow: hidden;
  border-radius: 10px;
  box-shadow: 0 3px 6px #102e3314, 0 12px 30px #102e3326;
}
.progress {
  margin-top: 20px;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  color: var(--muted);
  font-size: 13px;
}
.progress b { margin-left: auto; color: var(--accent); }
.progress div { width: 100%; background: var(--line); border-radius: 5px; }
.progress i { display: block; height: 4px; background: var(--accent); border-radius: inherit; }
.content { min-height: 0; display: flex; flex-direction: column; }
h1, h2, dl, dd { margin: 0; }
h1 {
  font-size: clamp(24px, 2.4cqw, 32px);
  font-weight: 650;
  line-height: 1.35;
  overflow-wrap: anywhere;
}
.byline { flex-wrap: wrap; gap: 5px 20px; color: var(--muted); margin-top: 11px; }
.actions { margin: clamp(14px, 3cqh, 26px) 0; gap: 12px; }
.actions > * { height: 41px; padding: 0 18px; border-radius: 8px; font-weight: 550; }
.start { color: white; background: var(--primary); }
.start:hover { filter: brightness(1.08); }
.start small {
  margin-left: 6px;
  border-left: 1px solid #ffffff66;
  padding-left: 13px;
  font-size: 13px;
  font-weight: 400;
}
.restart { border: 1px solid var(--line); }
.restart:hover { color: var(--accent); background: var(--soft); }
.notice { background: var(--soft); color: var(--muted); }
.section-header {
  gap: 25px;
  height: 45px;
  flex-shrink: 0;
  color: var(--muted);
  border-bottom: 1px solid var(--line);
}
h2, .section-header > button { font-size: 16px; font-weight: 600; }
h2 { color: var(--ink); }
.section-header > button { height: 100%; position: relative; }
.section-header > button:hover, .section-header > button[aria-pressed=true] { color: var(--accent); }
.section-header > button[aria-pressed=true]::after {
  content: '';
  position: absolute;
  inset: auto 0 -1px;
  height: 3px;
  border-radius: 4px;
  background: currentColor;
}
.jump { margin-left: auto; gap: 18px; font-size: 13px; }
.jump button { height: 32px; gap: 4px; }
.chapters, .info {
  min-height: 0;
  overflow: auto;
  padding: 18px 5px 72px 0;
  margin-right: -5px;
  display: grid;
  align-content: start;
}
.chapters {
  position: relative;
  grid-template-columns: repeat(auto-fill, minmax(208px, 1fr));
  gap: 12px;
}
article {
  display: flex;
  align-items: center;
  min-width: 0;
  padding-left: 10px;
  border-radius: 10px;
  border: 1px solid var(--line);
}
article:hover { background: var(--soft); }
article.done { color: var(--muted); }
article.done .thumb:not(:hover) { opacity: .65; }
article.active { background: var(--tint); border-color: var(--accent); }
article.active strong, .read-chapter:enabled:hover strong { color: var(--accent); }
.thumb { flex: 0 0 46px; position: relative; border-radius: 4px; overflow: hidden; }
.thumb span {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  background: #102e3366;
  color: white;
  opacity: 0;
}
.thumb:hover span, .thumb:focus-visible span { opacity: 1; }
.read-chapter {
  display: grid;
  flex: 1;
  min-width: 0;
  text-align: left;
  gap: 4px;
  padding: 10px 13px;
  line-height: 20px;
}
.read-chapter:disabled { color: var(--muted); cursor: default; }
.read-chapter strong { justify-content: space-between; font-weight: 600; }
.read-chapter span, .trail span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.read-chapter span { font-size: 13px; }
.read-chapter small { font-size: 12px; color: var(--muted); }
.info {
  grid-template-columns: 90px minmax(0, 1fr);
  gap: 18px;
  line-height: 28px;
  overflow-wrap: anywhere;
}
dt { color: var(--muted); }
dd { white-space: pre-line; max-width: 48em; }
.tags { display: flex; flex-wrap: wrap; gap: 8px; }
.tags button {
  background: var(--tint);
  color: var(--accent);
  padding: 0 11px;
  font-size: 13px;
  border-radius: 6px;
}
.tags button:hover { box-shadow: inset 0 0 0 1px var(--accent); }
@container (height < 540px) {
  .byline { margin-top: 6px; }
  .actions { margin: 12px 0 8px; }
  .actions > * { height: 36px; }
  .section-header { height: 39px; }
  .chapters, .info { padding-top: 12px; gap: 9px; }
}
header { max-height: 38%; overflow-y: auto; flex-shrink: 0; }
.byline span { flex-wrap: wrap; overflow-wrap: anywhere; }
.actions { flex-shrink: 0; }
.actions > .notice { height: auto; min-height: 41px; }
.read-chapter strong { overflow: hidden; white-space: nowrap; }
.read-chapter span { min-height: 20px; }
.chapters, .info { flex: 1; }
.tags button { max-width: 100%; overflow-wrap: anywhere; }
</style>
