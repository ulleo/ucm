<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { Call, remote } from './bridge'
import UiIcon from './UiIcon.vue'
import ListPager from './ListPager.vue'
import { listPageSize } from './listView'
import { retry } from './remote'
import EHSyncCover from './EHSyncCover.vue'

const states = { waiting: '等待接收确认', ready: '正在同步', paused: '已暂停', done: '同步结束', stopped: '本批已终止' }
const kinds = { new: '待同步', restore: '补回原件', register: '仅建档' }
interface Progress {
  batch: string; state: keyof typeof states; device: string; database: string; download: string
  exportName: string; exportSize: number; exportBytes: number; exportReady: boolean
  exportPath: string; previousExport: string; warning: string
  historyPending: boolean; historyKey: string; historyUnknown: boolean
  empty: boolean; reason: string; total: number; new: number; restore: number; register: number
  original: number; unknown: number; received: number; succeeded: number; failed: number
  cleaned: number; staged: number; current: string; busy: boolean; dirty: boolean
  phoneClean: boolean; phoneRevoked: boolean; offline: boolean
  books?: { gid: string; title: string; kind: keyof typeof kinds; result: string; reason: string }[]
}
const emit = defineEmits<{ received: []; exported: []; dialog: [open: boolean] }>()
const progress = shallowRef<Progress>()
const dialog = ref<HTMLDialogElement>()
const opened = ref(false)
const saving = ref(false)
const problem = ref('')
const stopping = ref(false)
const hidden = ref('')
const filter = ref(false)
const query = ref('')
const page = ref(1)
const loadFailed = ref(false)
const ended = computed(() => ['done', 'stopped'].includes(progress.value?.state ?? ''))
const countWarning = computed(() => progress.value?.state === 'done' ? progress.value.warning : '')
const canApprove = computed(() => {
  const p = progress.value
  return p?.state === 'waiting' && p.exportName && p.exportSize > 0 &&
    (p.total === 0 || p.books?.length === p.total)
})
const books = computed(() => {
  const term = query.value.trim().toLowerCase()
  return progress.value?.books?.filter(book => (!filter.value || book.result === '失败') &&
    (!term || book.title.toLowerCase().includes(term) || ('ehv:' + book.gid).includes(term))) ?? []
})
const pages = computed(() => Math.max(1, Math.ceil(books.value.length / listPageSize)))
const rows = computed(() => books.value.slice((page.value - 1) * listPageSize, page.value * listPageSize)
  .map(book => ({ ...book, local: book.kind === 'register' || book.result === '成功' })))
const list = ref<HTMLElement>()
const phoneBatch = computed(() => progress.value?.state === 'waiting' && progress.value.books?.length ? progress.value.batch : '')
const phoneCovers = ref<Record<string, string>>({})
const documentHidden = ref(document.hidden)
function visibilityChanged() { documentHidden.value = document.hidden }

// 每页共用一个观察器，向手机提交完整的可见待取集合。空串表示已确认缺图。
watch([list, phoneBatch, documentHidden], ([element, batch, hidden], [oldList, oldBatch], onCleanup) => {
  if (element !== oldList || batch !== oldBatch) phoneCovers.value = {}
  if (hidden || !element || !batch || !window.IntersectionObserver) return
  const pending = new Set<string>()
  let timer: ReturnType<typeof setTimeout>
  let version = 0
  let active = true
  async function refresh() {
    clearTimeout(timer)
    const request = ++version
    const ready = await Call.ByName(remote + '.EHPhoneCovers', batch, [...pending]).catch(() => ({}))
    if (!active || request !== version || !pending.size) return
    for (const gid of pending) {
      if (typeof ready?.[gid] !== 'string') continue
      phoneCovers.value[gid] = ready[gid]
      pending.delete(gid)
    }
    if (pending.size) timer = setTimeout(refresh, 700)
    else void refresh()
  }
  const observer = new IntersectionObserver(entries => {
    if (!active) return
    let changed = false
    for (const entry of entries) {
      const gid = (entry.target as HTMLElement).dataset.phoneGid!
      if (gid in phoneCovers.value || pending.has(gid) === entry.isIntersecting) continue
      if (entry.isIntersecting) pending.add(gid)
      else pending.delete(gid)
      changed = true
    }
    if (changed) void refresh()
  })
  element.querySelectorAll('[data-phone-gid]').forEach(row => observer.observe(row))
  onCleanup(() => {
    active = false
    observer.disconnect()
    clearTimeout(timer)
    if (pending.size) void Call.ByName(remote + '.EHPhoneCovers', batch, []).catch(() => {})
  })
}, { flush: 'post' })

const label = computed(() => {
  const p = progress.value
  if (!p) return ''
  if (p.busy && p.state === 'stopped') return '正在核对提交结果'
  if (p.dirty && !p.busy) return '电脑暂存待清理'
  if (p.state === 'ready' && !p.exportReady && p.busy) {
    return p.exportBytes < p.exportSize ? '正在接收导出库' : '正在核验导出库'
  }
  return states[p.state]
})
const exportStatus = computed(() => {
  const p = progress.value
  if (!p) return ''
  if (p.exportReady) return '导出库已更新'
  if (p.dirty && !p.busy || p.busy && ended.value) return '导出库更新结果待核对'
  if (ended.value) return '本批未更新导出库'
  if (p.state === 'paused') return '继续时将核对结果，未更新的导出库会从头传输'
  if (p.exportBytes >= p.exportSize) return '正在核验导出库'
  return p.exportBytes || p.busy ? '正在接收导出库' : '等待手机发送导出库'
})

function bytes(n: number) {
  if (!Number.isFinite(n) || n < 0) return '大小未知'
  if (n < 1024) return n + ' B'
  const index = Math.min(3, Math.floor(Math.log2(n) / 10))
  return (n / Math.pow(1024, index)).toFixed(1) + ' ' + ['B', 'KiB', 'MiB', 'GiB'][index]
}

let revision = 0
let timer: ReturnType<typeof setTimeout>
let lastRefresh = 0
async function update(action = '') {
  if (saving.value || action === 'allow' && !canApprove.value) return
  clearTimeout(timer)
  const id = ++revision
  saving.value = !!action
  if (action) problem.value = ''
  try {
    if (action === 'retry') {
      await retry()
      if (id !== revision) return
      action = ''
    }
    const previous = progress.value
    const next: Progress = await Call.ByName(remote + '.EHSync', previous?.batch ?? '', action, opened.value)
    if (id !== revision) return
    if (loadFailed.value) {
      problem.value = ''
      loadFailed.value = false
    }
    if (next.batch !== previous?.batch) {
      stopping.value = filter.value = false
      query.value = ''
      page.value = 1
      problem.value = ''
    }
    progress.value = next.batch ? next : undefined
    if (next.batch && next.exportReady && (!previous?.exportReady || previous.batch !== next.batch)) {
      emit('exported')
    }
    if (next.succeeded && previous && (next.succeeded !== previous.succeeded || next.state !== previous.state) &&
        (next.state !== 'ready' || Date.now() - lastRefresh >= 8000)) {
      lastRefresh = Date.now()
      emit('received')
    }
    page.value = Math.min(page.value, pages.value)
    if (action === 'stop' || ended.value) stopping.value = false
    if (action === 'allow' && next.state === 'ready') close()
  } catch (e) {
    if (id === revision && opened.value) {
      loadFailed.value = !action || action === 'retry'
      problem.value = e instanceof Error ? e.message : '暂时无法读取同步进度，请稍后重试'
    }
  } finally {
    if (id === revision) {
      saving.value = false
      timer = setTimeout(update, opened.value || (progress.value && !ended.value) ? 1200 : 2500)
    }
  }
}
function open() {
  if (opened.value) return
  problem.value = ''
  stopping.value = filter.value = false
  query.value = ''
  page.value = 1
  opened.value = true
  void nextTick(() => dialog.value?.showModal())
  emit('dialog', true)
  void update()
}
function close() {
  opened.value = false
  dialog.value?.close()
  emit('dialog', false)
}
onMounted(() => {
  window.addEventListener('ucm:eh-sync', open)
  document.addEventListener('visibilitychange', visibilityChanged)
  void update()
})
onUnmounted(() => {
  revision++
  clearTimeout(timer)
  window.removeEventListener('ucm:eh-sync', open)
  document.removeEventListener('visibilitychange', visibilityChanged)
})
</script>

<template>
  <aside v-if="progress && !opened && hidden !== progress.batch + progress.state" class="sync-notice" aria-label="手机同步">
    <button aria-haspopup="dialog" @click="open">
      <UiIcon name="device" />
      <strong v-if="progress.state === 'waiting'">{{ progress.device }} 请求{{ progress.total ? '同步完整导出库和 ' + progress.total + ' 本漫画' : '仅更新导出库' }}</strong>
      <strong v-else-if="!progress.total">{{ label }} · {{ progress.exportReady ? '导出库已更新' : '仅更新导出库' }}</strong>
      <strong v-else>{{ label }} · {{ progress.succeeded }}/{{ progress.total }} 本</strong>
      <span>{{ progress.state === 'waiting' ? '核对清单' : countWarning || progress.historyPending ? '查看提醒' : '查看进度' }}</span>
      <UiIcon name="next" />
    </button>
    <button v-if="progress.state !== 'waiting'" aria-label="隐藏同步提示" title="可从设置 → 远程阅读找回" @click="hidden = progress.batch + progress.state"><UiIcon name="close"/></button>
  </aside>
  <dialog v-if="opened" ref="dialog" aria-labelledby="eh-sync-title" @cancel.prevent="close" @keydown.stop>
    <header>
      <UiIcon name="device" class="size-6" />
      <h2 id="eh-sync-title">{{ stopping ? '终止本批同步？' : 'EhViewer 同步' }}</h2>
      <span role="status">{{ label }}</span>
      <button aria-label="关闭同步详情" @click="close"><UiIcon name="close" /></button>
    </header>
    <section v-if="loadFailed" class="details">暂时无法加载同步记录。检查设置目录后可以重新加载，已接收的漫画会保留。</section>
    <section v-else-if="progress" class="details">
      <p v-if="stopping">两端停止读写后各自清理暂存。已切换的导出库和已提交的漫画会保留，尚未切换则继续使用原配置。</p>
      <template v-else>
        <dl>
          <dt>手机</dt><dd>{{ progress.device }}</dd>
          <dt>工作库</dt><dd>{{ progress.database }}</dd>
          <dt>下载目录</dt><dd>{{ progress.download }}</dd>
        </dl>
      </template>
      <section class="export" aria-label="整份 EhViewer 导出库">
        <div><b>整份 EhViewer 导出库</b><span>{{ bytes(progress.exportSize) }}</span></div>
        <p class="filename">{{ progress.exportName }}</p>
        <template v-if="progress.state === 'waiting'">
          <p>包含未勾选作品的记录。确认后将先接收并核验整份文件，切换当前工作库的导出库，保留上一份供回退。</p>
          <p class="explain">不会覆盖原文件、替换 UCM 工作库、自动扫描或改写已有漫画资料。</p>
          <p v-if="!progress.exportName || !(progress.exportSize > 0)" class="failure">缺少导出库信息，请拒绝本批后在手机上重新检查增量。</p>
        </template>
        <template v-else>
          <progress v-if="progress.exportSize > 0" :value="progress.exportReady ? progress.exportSize : progress.exportBytes"
                    :max="progress.exportSize" aria-label="导出库接收进度"></progress>
          <p>{{ exportStatus }} · 已接收 {{ bytes(progress.exportBytes) }}</p>
          <p v-if="progress.exportPath" class="filename">本批保存位置 · {{ progress.exportPath }}</p>
          <template v-if="progress.previousExport">
            <p class="filename">上一份导出库 · {{ progress.previousExport }}</p>
            <p class="explain">需要回退时，在「漫画来源 → 编辑 EhViewer」中选择「改用上一份」并保存。</p>
          </template>
        </template>
      </section>
      <p v-if="countWarning" class="warning">{{ countWarning }}</p>
      <div v-if="progress.historyPending" class="warning">
        <p v-if="!progress.historyKey">暂时无法核实旧导出库。请检查磁盘连接，稍后会自动重新检查。</p>
        <template v-else>
          <p v-if="progress.historyUnknown">暂时无法核实旧导出库，相关文件会保留。</p>
          <p v-else>更早的导出库副本待清理。</p>
          <p v-if="!progress.previousExport">可在「漫画来源 → 编辑 EhViewer」中查看可用的回退版本。</p>
          <p>请检查磁盘连接和文件占用。重试只清理已核实的更早副本，会保留当前和上一份导出库。</p>
          <button v-if="!stopping" class="secondary mt-2" :disabled="saving || progress.busy"
                  @click="update('history:' + progress.historyKey)">重试清理旧导出库</button>
        </template>
      </div>
      <p v-if="progress.total === 0" class="summary">本批仅更新导出库，不传漫画原件，也不建档。</p>
      <template v-else-if="!stopping">
        <div class="counts">
          <span>待同步 <b>{{ progress.new }}</b></span>
          <span>仅建档 <b>{{ progress.register }}</b></span>
          <span>补回原件 <b>{{ progress.restore }}</b></span>
        </div>
        <p>预计传输原件 {{ bytes(progress.original) }}<span v-if="progress.unknown">，另有 {{ progress.unknown }} 本大小未知</span>。实际传输量以 ZIP 为准。</p>
      </template>
      <template v-if="progress.state === 'waiting'">
        <p v-if="progress.empty && progress.total" class="warning">当前工作库还没有记录。若已有 CBZ，请先拒绝本批，在电脑上用「从 CBZ 恢复」补录，避免重复接收。</p>
        <p v-if="progress.total">漫画只处理勾选项。新原件整本追加到上述下载目录，已有目录不会被改写。仅建档不传图片。</p>
      </template>
      <template v-else>
        <template v-if="progress.total">
          <progress :value="progress.succeeded + progress.failed" :max="progress.total" aria-label="本批已处理"></progress>
          <p class="summary">成功 {{ progress.succeeded }} 本　失败 {{ progress.failed }} 本　未处理 {{ progress.total - progress.succeeded - progress.failed }} 本</p>
          <p v-if="progress.busy && progress.current">正在处理 GID {{ progress.current }}，以最终提交结果为准。</p>
          <p v-if="!stopping">累计接收 ZIP {{ bytes(progress.received) }} · 电脑暂存 {{ progress.staged }} 本 · 已清理 {{ progress.cleaned }} 本</p>
        </template>
        <p v-if="progress.dirty && !progress.busy" class="warning">电脑暂存待清理。请检查暂存磁盘和文件占用。</p>
        <p v-if="ended && !progress.phoneClean" class="warning">
          <template v-if="progress.phoneRevoked">原授权已失效，请在原手机上核实暂存是否已清理。</template>
          <template v-else>等待手机确认清理。原手机使用原授权重新连接后可核对结果。</template>
        </p>
        <p v-else-if="ended && !progress.dirty && !progress.busy">两端暂存均已清理。</p>
      </template>
      <p v-if="progress.reason" class="explain">{{ progress.reason }}</p>
      <p v-if="progress.offline && !ended" class="explain">等待手机连接。请在原手机的 Viewer 中继续。</p>
      <template v-if="!stopping && progress.total">
        <div class="controls">
          <b>逐本清单 · {{ books.length }}</b>
          <label v-if="progress.failed || filter"><input v-model="filter" type="checkbox" @change="page = 1"> 只看失败</label>
        </div>
        <input v-model="query" type="search" aria-label="搜索标题或 GID" placeholder="搜索标题或 GID" @input="page = 1">
        <ListPager v-if="pages > 1" label="逐本清单" :page="page" :pages="pages" @change="page = $event" />
        <p v-if="progress.state === 'waiting'" class="explain">手机按需发送当前可见的「待同步」和「补回原件」作品的缩略图。仅建档从电脑取图。确认后才传输原件。</p>
        <ul ref="list" :key="JSON.stringify([page, query, filter])">
          <li v-for="book in rows" :key="book.gid" :data-phone-gid="!book.local && phoneBatch ? book.gid : undefined">
            <EHSyncCover :key="progress.batch + book.gid + book.result" :batch="progress.batch" :gid="book.gid"
                         :local="book.local" :phone="!!phoneBatch" :preview="phoneCovers[book.gid]"/>
            <span>{{ book.title || '未命名' }}<small>GID {{ book.gid }} · {{ kinds[book.kind] }}</small></span>
            <b v-if="progress.state !== 'waiting'" :class="{ failure: book.result === '失败' }">{{ book.result }}</b>
            <small v-if="book.reason" class="failure">{{ book.reason }}</small>
          </li>
        </ul>
        <p v-if="!books.length && progress.books" class="explain">没有匹配的漫画。</p>
      </template>
    </section>
    <section v-else class="details">暂无同步批次。请在电脑上配置 EhViewer 下载目录，并在同一局域网内用手机 Viewer 发起同步。</section>
    <p v-if="problem" role="alert" class="failure px-6 py-2">{{ problem }}</p>
    <footer>
      <template v-if="loadFailed">
        <button class="secondary" @click="close">关闭</button>
        <button class="primary" :disabled="saving" @click="update('retry')">重试加载</button>
      </template>
      <template v-else-if="progress?.state === 'waiting'">
        <button class="secondary" :disabled="saving" @click="update('stop')">拒绝</button>
        <button class="primary" :disabled="saving || !canApprove" @click="update('allow')">
          {{ progress.total ? '同意接收 ' + progress.total + ' 本及完整导出库' : '同意仅更新导出库' }}
        </button>
      </template>
      <template v-else-if="stopping">
        <button class="secondary" :disabled="saving" @click="stopping = false">取消</button>
        <button class="terminate" :disabled="saving" @click="update('stop')">确认终止</button>
      </template>
      <template v-else>
        <button v-if="progress && !ended" class="failure mr-auto" :disabled="saving" @click="stopping = true">终止本批</button>
        <button v-if="progress?.dirty && !progress.busy" class="secondary" :disabled="saving" @click="update('cleanup')">重试清理</button>
        <button class="primary" @click="close">{{ progress && !ended ? '收起' : '关闭' }}</button>
      </template>
    </footer>
  </dialog>
</template>

<style scoped>
.sync-notice, dialog { color:var(--ink); background:var(--surface); border:1px solid var(--line); box-shadow:var(--shadow); font-size:14px; }
.sync-notice { position:fixed; left:50%; top:calc(var(--toolbar-height) + 12px); transform:translateX(-50%); display:flex; align-items:center; border-radius:12px; z-index:65; padding:4px; }
.sync-notice button { white-space:nowrap; color:var(--accent); }
.sync-notice button:hover, header button:hover { background:var(--soft); }
.sync-notice strong { max-width:40vw; text-overflow:ellipsis; overflow:hidden; color:var(--ink); }
dialog { margin:0 0 0 auto; width:min(500px,100vw); max-width:100vw; height:100vh; max-height:100vh; border-radius:0; }
dialog[open] { display:flex; flex-direction:column; }
dialog::backdrop { background:#14243366; }
header, footer, .controls, .counts { display:flex; align-items:center; gap:10px; flex:none; }
header, footer { padding:14px 22px; }
header { color:var(--accent); border-bottom:1px solid var(--line); }
h2 { font-size:17px; font-weight:650; color:var(--ink); }
header button { margin-left:auto; }
.details { padding:18px 22px; overflow:auto; line-height:1.6; overflow-wrap:anywhere; display:flex; flex-direction:column; flex:1; }
.details > :not(ul) { flex-shrink:0; }
.explain { font-size:13px; margin-top:6px; }
input[type=search] { width:100%; font-size:14px; margin:4px 0; }
dl { display:grid; grid-template-columns:5em 1fr; row-gap:5px; }
dt, small, .explain { color:var(--muted); }
dd { user-select:text; }
.export { margin:12px 0 8px; padding:12px 14px; background:var(--soft); border-radius:10px; }
.export > div { display:flex; justify-content:space-between; gap:12px; color:var(--accent); }
.export progress { margin:8px 0; }
.filename { user-select:text; font-size:13px; }
.counts { border-radius:10px; background:var(--tint); color:var(--accent); margin:14px 0 10px; padding:8px 16px; justify-content:space-between; }
.counts b { font-size:18px; padding-left:4px; }
p + p, .summary { margin-top:6px; }
.warning { margin-top:8px; padding:9px 12px; border-radius:8px; background:#fff4de; color:#804f15; }
progress { margin-top:14px; display:block; width:100%; height:8px; accent-color:var(--accent); }
.controls { margin-top:12px; height:38px; font-size:13px; }
.controls b { margin-right:auto; }
.list-pager { margin-top:6px; }
ul { min-height:140px; flex:1; overflow:auto; margin-top:10px; }
li { display:grid; grid-template-columns:38px 1fr auto; align-items:center; padding:8px 0; border-top:1px solid var(--line); column-gap:12px; }
li small { display:block; font-size:12px; grid-column:2/-1; }
.failure { color:var(--danger); }
.terminate { background:#b43036; color:white; }
footer { border-top:1px solid var(--line); justify-content:end; }
</style>
