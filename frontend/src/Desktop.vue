<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import { Events } from '@wailsio/runtime'
import App from './App.vue'
import EHSync from './EHSync.vue'
import AboutDialog from './AboutDialog.vue'
import { startupMode } from './desktopMode'
import DesktopToolbar from './DesktopToolbar.vue'
import { useShelfPreferences } from './shelf/preferences'
import ConnectionDialog from './shelf/ConnectionDialog.vue'
import Navigation from './shelf/Navigation.vue'
import ShelfView from './shelf/ShelfView.vue'
import Icon from './shelf/ShelfIcon.vue'
import { local, reconnect, startup, type Connection, type Host } from './shelf/api'

type Mode = 'organize' | 'local' | 'remote'
const mode = ref<Mode>()
const prefs = useShelfPreferences()
const started = ref(false)
const organizerMounted = ref(false)
const organizer = ref<InstanceType<typeof App>>()
const syncOpen = ref(false)
const restored = ref(false)
let awaitingLocal = false
const hasWorkspace = ref(false)
const host = shallowRef<Host>()
const connect = ref(false)
const about = shallowRef<HTMLButtonElement>()
const busy = ref(false)
const problem = ref('')
const source = ref('')
const revision = ref(0)
const shelf = ref<InstanceType<typeof ShelfView>>()
const onShelf = computed(() => mode.value === 'local' || mode.value === 'remote')
const remote = computed(() => mode.value === 'remote')
const previous = ref<'local' | 'remote'>('local')

// A cover or a page request in the reader can be the first to learn about
// revocation. Forget only that live shelf, even when hidden under the editor.
onUnmounted(Events.On('ucm:shelf-revoked', event => {
  if (!source.value || source.value !== event.data) return
  source.value = ''
  if (remote.value) problem.value = '远程登录已失效，请重新配对。'
}))

function remember(value: Mode) {
  mode.value = value
  if (value !== 'organize') previous.value = value
  try {
    localStorage.setItem('ucm-desktop-mode', value)
    localStorage.setItem('ucm-desktop-source', previous.value)
  } catch { /* Retain this window's selection. */ }
}

async function start() {
  problem.value = ''
  try {
    const state = await startup()
    host.value = state.host
    let last: string | null = null
    try {
      last = localStorage.getItem('ucm-desktop-mode')
      if (state.host.id && localStorage.getItem('ucm-desktop-source') === 'remote') previous.value = 'remote'
    } catch { /* Prefer the existing workspace. */ }
    started.value = true
    if (!state.existing && !state.host.id) return
    const preference = startupMode()
    if (preference === 'organize') organize()
    else if (preference === 'shelf') await select(!state.existing || previous.value === 'remote')
    else if (state.host.id && (last === 'remote' || !state.existing)) await select(true)
    else if (last === 'local') await select(false)
    else organize()
  } catch (e) { report(e) }
}
onMounted(start)

function report(e: unknown) {
  problem.value = e instanceof Error ? e.message : '暂时无法打开书库，请重试。'
}

function organize() {
  problem.value = ''
  organizerMounted.value = true
  remember('organize')
}
function workspace() {
  hasWorkspace.value = true
  if (source.value.startsWith('local:')) {
    source.value = ''
    revision.value++
  }
}
function ready(opened: boolean) {
  restored.value = true
  hasWorkspace.value = opened
  if (awaitingLocal) {
    awaitingLocal = false
    busy.value = false
    select(false)
  }
}
function published() {
  if (mode.value === 'local') shelf.value?.refresh()
}
async function select(useRemote: boolean, retry = false) {
  if (busy.value) return
  problem.value = ''
  const target = useRemote ? 'remote' : 'local'
  if (!useRemote) {
    organizerMounted.value = true
    if (!restored.value) {
      busy.value = awaitingLocal = true
      if (!source.value) remember(target)
      return
    }
    if (!hasWorkspace.value) {
      if (!source.value) remember(target)
      problem.value = '本地工作库尚未打开。可以前往整理界面检查设置，或连接远程书库。'
      return
    }
  }
  if (!retry && source.value.startsWith(target + ':')) {
    remember(target)
    await nextTick()
    shelf.value?.refresh()
    return
  }
  busy.value = true
  try {
    if (!source.value) remember(target)
    if (useRemote) connected(await reconnect())
    else {
      source.value = await local()
      remember('local')
    }
  } catch (e) {
    report(e)
  } finally { busy.value = false }
}
function connected(value: Connection) {
  const same = value.key === source.value
  connect.value = false
  host.value = value.host
  source.value = value.key
  problem.value = ''
  remember('remote')
  if (same) nextTick(() => shelf.value?.refresh())
}
function forgotten() {
  connect.value = false
  host.value = undefined
  previous.value = 'local'
  problem.value = ''
  if (!remote.value) return
  source.value = ''
  if (hasWorkspace.value) organize()
  else mode.value = undefined
}
</script>

<template>
  <div v-if="organizerMounted" v-show="mode === 'organize'" class="desktop">
    <App ref="organizer" @workspace="workspace" @restored="ready" @published="published">
      <template #navigation><Navigation organizer @shelf="select(previous === 'remote')" @about="about = $event"/></template>
    </App>
  </div>
  <div class="desktop" :class="{ night: prefs.dark && mode !== 'organize' }">
    <div v-if="source" v-show="onShelf" class="shelf-container">
      <ShelfView :key="source + revision" ref="shelf" :prefs="prefs" :source-key="source" :active="onShelf && !connect && !about && !syncOpen"
                 @connect="connect = true" @organize="organize" @retry="select(remote, true)" @changed="revision++">
        <template #navigation>
          <Navigation :host="host" :remote="remote" :busy="busy" @organize="organize" @source="select" @connect="connect = true" @about="about = $event"/>
        </template>
      </ShelfView>
      <div v-if="busy || problem" class="connection-notice" role="status">
        {{ problem || '正在连接书库…' }}
        <template v-if="problem">
          <button @click="connect = true">管理远程连接</button>
          <button aria-label="关闭提示" @click="problem = ''"><Icon name="close"/></button>
        </template>
      </div>
    </div>
    <main v-else-if="mode !== 'organize'" class="start">
      <DesktopToolbar v-if="onShelf">
        <Navigation :host="host" :remote="remote" :offline="true" :busy="busy" @organize="organize" @source="select" @connect="connect = true" @about="about = $event"/>
      </DesktopToolbar>
      <section v-if="problem" class="welcome" role="alert">
        <h1>{{ remote ? '无法连接远程书库' : '无法打开书库' }}</h1>
        <p>{{ problem }}</p>
        <div class="flex flex-wrap justify-center gap-2">
          <button v-if="remote || !started" class="primary" @click="started ? select(true, true) : start()">重试</button>
          <button class="secondary" @click="connect = true">{{ host?.id ? '管理远程连接' : '连接远程书库' }}</button>
          <button @click="organize">前往整理</button>
          <button v-if="!onShelf" class="about" aria-haspopup="dialog" @click="about = $event.currentTarget as HTMLButtonElement">关于 UCM</button>
        </div>
      </section>
      <section v-else-if="started && !mode" class="welcome">
        <img src="/ucm.svg" alt="">
        <h1>欢迎使用 UCM</h1>
        <p>选择这台电脑的使用方式，稍后可以切换。</p>
        <button class="choice" @click="organize"><Icon name="folder" :size="24"/><span>管理本地漫画<small>整理、打包和阅读本机书库</small></span><Icon name="next"/></button>
        <button class="choice" @click="connect = true"><Icon name="monitor" :size="24"/><span>连接远程书库<small>浏览局域网内另一台 UCM 的书架</small></span><Icon name="next"/></button>
        <button class="about mt-4" aria-haspopup="dialog" @click="about = $event.currentTarget as HTMLButtonElement">关于 UCM</button>
      </section>
      <p v-else class="m-auto text-sm" role="status">{{ remote ? '正在连接远程书库…' : '正在打开…' }}</p>
    </main>
    <EHSync v-if="started" @received="organizer?.refreshSynced(); published()"
            @exported="organizer?.refreshExport()" @dialog="syncOpen = $event"/>
    <AboutDialog v-if="about" :opener="about" @close="about = undefined"/>
    <ConnectionDialog v-if="connect" :host="host" @close="connect = false" @connected="connected" @forgotten="forgotten"/>
  </div>
</template>

<style scoped>
.desktop {
  --bg: #f4f6f8;
  --surface: #fff;
  --soft: var(--color-slate-100);
  --line: var(--color-slate-200);
  --muted: var(--color-slate-500);
  --ink: var(--color-slate-800);
  --accent: var(--color-teal-700);
  --primary: var(--color-teal-700);
  --tint: #def3ee;
  --rail: #f7f9fb;
  --shadow: 0 8px 30px #16233a1c, 0 2px 6px #16233a0a;
  --danger: #a92f35;
  --toolbar-height: 64px;
}
.desktop.night {
  color-scheme: dark;
  --danger: #ffadb2;
  --bg: #142329;
  --surface: #19292e;
  --soft: #25383f;
  --line: #2d434a;
  --muted: #a2b6bb;
  --ink: #e0efef;
  --accent: #8adaca;
  --primary: #14786a;
  --tint: #244b49;
  --rail: #142228;
  --shadow: 0 10px 25px #0004;
}
@media (max-height: 640px) {
  .desktop { --toolbar-height: 56px; }
}
.night :deep(button.secondary) { background:var(--surface); color:var(--ink); border-color:var(--line); }
.night :deep(button.secondary:enabled:hover) { background:var(--soft); }
.night :deep(:focus-visible) { outline-color:var(--accent); }
.night .connection-notice { color:#ffe3ae; background:#433727; border-color:#745937; }
.shelf-container { height:100vh; overflow:hidden; }
.start { display:flex; flex-direction:column; height:100vh; background:var(--bg); color:var(--ink); }
.welcome { margin:auto; background:var(--surface); border:1px solid var(--line); padding:30px; width:440px; border-radius:19px; text-align:center; box-shadow:0 12px 36px #2435480d; }
.welcome img { margin:0 auto 6px; width:66px; }
.welcome h1 { font-size:22px; font-weight:680; }
.welcome p { color:var(--muted); font-size:14px; margin:7px 0 24px; line-height:1.65; overflow-wrap:anywhere; }
.welcome .choice { width:100%; padding:16px; display:flex; justify-content:start; gap:16px; border:1px solid var(--line); border-radius:12px; margin-top:12px; text-align:left; font-size:15px; }
.choice :deep(svg) { color:var(--accent); }
.choice :deep(svg:last-child) { margin-left:auto; }
.choice small { display:block; font-size:13px; color:var(--muted); font-weight:400; margin-top:3px; }
.choice:hover { background:var(--tint); border-color:var(--accent); }
.about { color:var(--muted); font-size:13px; }
.about:hover { color:var(--accent); background:var(--soft); }
.connection-notice { position:fixed; z-index:80; top:calc(var(--toolbar-height) + 8px); left:50%; transform:translateX(-50%); padding:8px 16px; background:#fff6df; border:1px solid #eddaa8; color:#80500c; border-radius:10px; font-size:14px; }
</style>
