<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import {
  allowNetwork, checkViewerUpdate, exportAPK, remoteState, removeDevice, retry, reuse,
  setBackground, setColorTrayIcon, setEnabled, setPassword, setPort, setViewerProxy, setViewerTrials, type RemoteNetwork, type RemoteState,
} from './remote'
import monoIcon from '../tray.svg'

function showSync() {
  window.dispatchEvent(new Event('ucm:eh-sync'))
}

const trayStyles = [
  { color: false, name: '纯色', icon: monoIcon },
  { color: true, name: '彩色', icon: '/ucm.svg' },
]
const props = defineProps<{ panel: 'remote' | 'viewer'; running?: boolean; library?: { database: string; target: string } }>()
const emit = defineEmits<{ busy: [value: boolean] }>()
const state = shallowRef<RemoteState>()
const serviceChange = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')
const previous = ref('')
watch(busy, value => emit('busy', value), { flush: 'sync' })
watch(() => props.panel, () => {
  notice.value = ''
  if (state.value) error.value = ''
})
watch(state, next => {
  if (!next?.bindings.some(b => b.id === previous.value)) previous.value = ''
})

function listeningPort(network: RemoteNetwork) {
  if (serviceChange.value || !state.value?.enabled || !state.value.running || network.mode === 'deny') return
  const [ip, port] = network.address.split(':')
  const value = Number(port)
  if (ip === network.ip && Number.isInteger(value) && value > 0 && value <= 65535) return value
}

const networks = computed(() => state.value?.networks.map(n => ({ ...n, port: listeningPort(n) })) ?? [])
const servicePorts = computed(() => {
  const listening = networks.value.filter(n => n.port)
  // In automatic mode an occupied port can move just one interface to another port.
  return listening.every(n => n.port === listening[0].port) ? listening.slice(0, 1) : listening
})

const portMode = ref('auto')
const portText = ref('')
// A failed status poll temporarily clears state. Keep the draft until the saved port changes.
const fixedPort = computed<number>(last => state.value?.fixedPort ?? last ?? 0)
watch(fixedPort, fixed => {
  portMode.value = fixed ? 'manual' : 'auto'
  portText.value = fixed ? String(fixed) : ''
})

function selectPortMode() {
  if (portMode.value === 'manual') {
    const current = servicePorts.value.length === 1 ? servicePorts.value[0].port : undefined
    portText.value = String(fixedPort.value || current || '')
  }
}

const selectedPort = computed(() => {
  if (portMode.value === 'auto') return 0
  const value = Number(portText.value)
  if (/^\d+$/.test(portText.value) && value > 0 && value <= 65535) return value
})
const portToApply = computed(() => busy.value || selectedPort.value === fixedPort.value ? undefined : selectedPort.value)

async function savePort() {
  const port = portToApply.value
  if (port === undefined) return
  serviceChange.value = '正在应用端口…'
  await apply(() => setPort(port))
  serviceChange.value = ''
}

let request = 0
let timer: ReturnType<typeof setTimeout>

// Only a foreground action blocks further edits. It also supersedes a slow status read.
async function apply(action?: () => Promise<RemoteState | void>) {
  if (busy.value) return
  clearTimeout(timer)
  const id = ++request
  busy.value = !!action
  if (action) error.value = notice.value = ''
  try {
    const next = await (action ?? remoteState)()
    if (id !== request || !next) return
    if (!state.value) error.value = ''
    state.value = next
  } catch (cause) {
    if (id !== request) return
    error.value = cause instanceof Error ? cause.message : '远程阅读设置失败，请重试。'
    // A failed save can still have stopped the listener.
    state.value = action ? await remoteState().catch(() => undefined) : undefined
  } finally {
    if (id === request) {
      busy.value = false
      timer = setTimeout(apply, 4000)
    }
  }
}

function checkUpdate(current: RemoteState) {
  apply(async () => {
    // The check runs in the background. Leave the next state read to the regular poll.
    try {
      await checkViewerUpdate()
      return { ...current, checkingUpdate: true, updateStatus: '正在检查 Viewer 更新…' }
    } catch (cause) {
      return { ...current, updateStatus: cause instanceof Error ? cause.message : '无法检查 Viewer 更新，请重试。' }
    }
  })
}

function exportViewer() {
  apply(async () => {
    const path = await exportAPK()
    if (path) notice.value = '已导出到 ' + path
  })
}

function usePrevious() {
  apply(async () => {
    const next = await reuse(previous.value)
    notice.value = '已沿用原书库的阅读记录。'
    return next
  })
}

function changeSwitch(event: Event, save: (enabled: boolean) => Promise<RemoteState>) {
  const input = event.target as HTMLInputElement
  const enabled = input.checked
  input.checked = !enabled
  return apply(() => save(enabled))
}

async function changeService(event: Event) {
  serviceChange.value = state.value?.enabled ? '正在关闭…' : '正在启动…'
  await changeSwitch(event, setEnabled)
  serviceChange.value = ''
}

function savePassword() {
  if (!password.value.trim()) return
  apply(async () => {
    const next = await setPassword(password.value)
    password.value = ''
    return next
  })
}

function changeNetwork(network: RemoteNetwork, event: Event) {
  const select = event.target as HTMLSelectElement
  const mode = select.value as RemoteNetwork['mode']
  select.value = network.mode
  apply(() => allowNetwork(network.id, mode))
}

onMounted(() => apply())
onBeforeUnmount(() => {
  request++
  clearTimeout(timer)
})
</script>

<template>
  <div class="space-y-4 text-sm text-slate-800 wrap-anywhere">
    <div v-if="error || notice" :role="error ? 'alert' : 'status'"
         class="sticky top-0 z-10 flex max-h-32 items-center gap-3 overflow-auto rounded-xl border px-4 py-3 shadow-sm"
         :class="error ? 'border-rose-200 bg-rose-50 text-rose-800' : 'border-teal-200 bg-teal-50 text-teal-900'">
      <span class="min-w-0 grow">{{ error || notice }}</span>
      <button v-if="error && !state" type="button" class="secondary shrink-0" :disabled="busy" @click="apply()">重试</button>
    </div>
    <template v-if="!state">
      <p v-if="!error" role="status" class="hint">{{ panel === 'remote' ? '正在读取远程阅读设置…' : '正在读取 Viewer 设置…' }}</p>
    </template>

    <template v-else-if="panel === 'remote'">
      <section class="card">
        <div class="flex flex-wrap items-center gap-3">
          <div class="min-w-0 grow">
            <h3>{{ state.computerName }}</h3>
            <p role="status" class="mt-1 flex items-center gap-2" :class="state.running ? 'text-teal-700' : 'text-slate-600'">
              <span class="size-2 shrink-0 rounded-full" :class="state.running ? 'bg-teal-600' : 'bg-slate-400'"></span>
              {{ serviceChange || state.status }}
            </p>
          </div>
          <button v-if="(!state.running && state.status !== '已关闭') || state.networks.some(n => n.issue)"
                  type="button" class="secondary" :disabled="busy" @click="apply(retry)">重试</button>
          <label class="flex shrink-0 items-center gap-2">
            <input type="checkbox" role="switch" :checked="state.enabled" :disabled="busy || !state.hasPassword"
                   @change="changeService">
            开启服务
          </label>
        </div>
        <dl class="flex items-baseline gap-3">
          <dt class="shrink-0 font-medium">服务端口</dt>
          <dd v-if="servicePorts.length" class="flex flex-wrap items-baseline gap-x-5 gap-y-1">
            <span v-for="network in servicePorts" :key="network.id">
              <span v-if="servicePorts.length > 1" class="mr-2 text-slate-600">{{ network.name }}（{{ network.ip }}）</span>
              <code class="select-text text-base font-semibold text-teal-800">{{ network.port }}</code>
            </span>
          </dd>
          <dd v-else class="text-slate-600">
            <template v-if="serviceChange">暂不可用</template>
            <template v-else-if="!state.enabled">服务已关闭</template>
            <template v-else-if="!networks.length">暂无可用网络</template>
            <template v-else-if="networks.every(n => n.mode === 'deny')">
              请在下方为可信网络选择「仅本次允许」{{ networks.some(n => n.rememberable) ? '或「允许并记住」' : '' }}。
            </template>
            <template v-else>尚未监听</template>
          </dd>
        </dl>
        <div class="space-y-2">
          <div class="flex flex-wrap items-center gap-3">
            <label for="port-mode">端口设置</label>
            <select id="port-mode" v-model="portMode" :disabled="busy" class="rounded-lg border border-slate-300 px-2 py-1.5"
                    @change="selectPortMode">
              <option value="auto">自动分配</option>
              <option value="manual">手动指定</option>
            </select>
            <input v-if="portMode === 'manual'" v-model.trim="portText" inputmode="numeric" placeholder="1–65535"
                   aria-label="端口号" aria-describedby="port-hint" :aria-invalid="selectedPort === undefined"
                   class="w-28 rounded-lg border border-slate-300 px-3 py-1.5 outline-teal-700"
                   :disabled="busy" @keydown.enter.prevent="savePort">
            <button type="button" class="secondary" :disabled="portToApply === undefined"
                    @click="savePort">应用端口</button>
            <span v-if="selectedPort !== fixedPort" class="text-slate-600">
              {{ fixedPort ? '当前固定为 ' + fixedPort : '当前为自动分配' }}
            </span>
          </div>
          <p v-if="portMode === 'manual'" id="port-hint" :class="selectedPort === undefined ? 'text-amber-800' : 'hint'">
            <template v-if="selectedPort === undefined">请输入 1 到 65535 之间的整数。</template>
            <template v-else-if="!state.enabled || networks.every(n => n.mode === 'deny')">先保存端口，开启服务并允许网络后才会检查占用。</template>
            <template v-else>所有允许的网络使用同一端口。端口被占用时不会自动更换。</template>
          </p>
        </div>
        <div v-if="state.code" class="rounded-lg bg-teal-50 px-4 py-3 text-teal-950">
          校验码 <code class="ml-2 select-text font-semibold">{{ state.code }}</code>
          <p class="mt-1 text-teal-800">首次连接时，请先确认两端校验码一致，再在 Viewer 输入密码。</p>
        </div>
        <div class="space-y-2 border-t border-slate-100 pt-4">
          <div class="flex items-center gap-3">
            <label for="viewer-password">访问密码</label>
            <input id="viewer-password" v-model="password" type="password" autocomplete="new-password"
                   :disabled="busy" :placeholder="state.hasPassword ? '已设置，输入新密码可更改' : '请先设置密码，再开启服务'"
                   class="min-w-0 grow rounded-lg border border-slate-300 px-3 py-1.5 outline-teal-700">
            <button type="button" class="secondary" :disabled="busy || !password.trim()" @click="savePassword">
              {{ state.hasPassword ? '更改密码' : '设置密码' }}
            </button>
          </div>
          <p v-if="state.hasPassword" class="text-amber-800">更改密码会让所有设备退出登录。请在 Viewer 中用新密码重新登录。</p>
        </div>
      </section>

      <section class="card">
        <div>
          <h3>EhViewer 同步</h3>
          <p class="hint mt-1">手机仅可在局域网发起同步。先在「漫画来源」设置 EhViewer 下载目录，每批在电脑上确认后接收。</p>
        </div>
        <button class="secondary" type="button" aria-haspopup="dialog" @click="showSync">查看同步进度</button>
      </section>

      <section class="card">
        <div>
          <h3>允许的网络与连接地址</h3>
          <p class="hint mt-1">只允许可信网络。无法识别的网络仅本次有效，断开或退出后需重新允许。</p>
        </div>
        <p v-if="!state.networks.length" class="hint">未检测到网络，请检查网络连接。</p>
        <div v-for="network in networks" :key="network.id" class="flex items-center gap-3">
          <div class="min-w-0 grow">
            {{ network.name }}
            <code class="ml-2 select-text" :class="network.port ? 'text-teal-800' : 'text-slate-500'">{{ network.port ? network.address : network.ip }}</code>
            <span v-if="!network.port" class="ml-2 text-slate-500">未监听</span>
            <p v-if="network.issue" class="mt-1 text-amber-800">{{ network.issue }}</p>
          </div>
          <select :aria-label="network.name + ' ' + network.ip" :value="network.mode" :disabled="busy"
                  class="shrink-0 rounded-lg border border-slate-300 px-2 py-1.5" @change="changeNetwork(network, $event)">
            <option value="deny">不允许</option>
            <option value="once">仅本次允许</option>
            <option v-if="network.rememberable" value="remember">允许并记住</option>
          </select>
        </div>
      </section>

      <section class="card">
        <div>
          <h3>已登录设备 · {{ state.devices.length }}</h3>
          <p class="hint mt-1">{{ state.devices.length ? '移除后，知道当前密码的设备仍可重新登录。' : '暂无已登录的手机或电视。' }}</p>
        </div>
        <div v-for="device in state.devices" :key="device.id" class="flex items-center gap-3">
          <span class="min-w-0 grow">{{ device.name }}</span>
          <time :datetime="device.createdAt" class="shrink-0 text-slate-500">{{ new Date(device.createdAt).toLocaleString() }}</time>
          <button type="button" class="secondary shrink-0" :aria-label="'移除 ' + device.name" :disabled="busy"
                  @click="apply(() => removeDevice(device.id))">移除</button>
        </div>
      </section>

      <section class="card">
        <h3>后台运行</h3>
        <div class="flex flex-wrap gap-x-6 gap-y-3">
          <label class="flex items-center gap-2">
            <input type="checkbox" role="switch" :checked="state.background"
                   :disabled="busy" @change="changeSwitch($event, value => setBackground(value, false))">
            关闭主窗口后在后台运行
          </label>
          <label class="flex items-center gap-2" :class="{ 'text-slate-500': !state.background }">
            <input type="checkbox" role="switch" :checked="state.loginStart"
                   :disabled="busy || !state.background" @change="changeSwitch($event, value => setBackground(true, value))">
            登录电脑后在后台启动
          </label>
        </div>
        <div class="flex flex-wrap items-center gap-3">
          <span id="tray-style">托盘图标</span>
          <div role="group" aria-labelledby="tray-style" class="flex gap-1 rounded-xl bg-slate-100 p-1">
            <button v-for="style in trayStyles" :key="style.name" type="button" :disabled="busy"
                    :aria-pressed="state.colorTrayIcon === style.color"
                    class="gap-2! text-slate-600 aria-pressed:bg-white aria-pressed:text-teal-800 aria-pressed:shadow-sm"
                    @click="state.colorTrayIcon !== style.color && apply(() => setColorTrayIcon(style.color))">
              <img :src="style.icon" alt="" class="size-5">{{ style.name }}
            </button>
          </div>
          <span class="hint">{{ !state.background ? '开启后台运行后显示' : state.colorTrayIcon ? '使用应用图标' : '跟随系统明暗变化' }}</span>
        </div>
        <p class="hint">
          开启后台运行后，关窗仍可远程阅读，正在执行的任务会继续。点击菜单栏或系统托盘图标重新打开，右键可启停服务或退出 UCM。<br>
          登录启动时只显示托盘图标。关闭后台运行会同时取消登录启动。
        </p>
      </section>

      <details v-if="!running && library?.target && state.bindings.length" class="card">
        <summary class="cursor-pointer text-[15px] font-semibold">沿用原书库的阅读记录</summary>
        <div class="space-y-3">
          <p>当前工作库 · {{ library.database }}<br>当前书库 · {{ library.target }}</p>
          <p class="text-amber-800">仅用于整库搬迁或恢复备份。核验通过后，沿用相对路径未变的阅读记录，旧位置不再沿用。</p>
          <label v-for="item in state.bindings" :key="item.id" class="flex items-center gap-2">
            <input v-model="previous" type="radio" name="previous" :value="item.id" :disabled="busy" class="shrink-0 accent-teal-700">
            <span>原工作库 · {{ item.database }}<br>原书库 · {{ item.target }}</span>
          </label>
          <button type="button" class="primary" :disabled="busy || !previous" @click="usePrevious">确认沿用</button>
        </div>
      </details>
    </template>

    <template v-else>
      <section class="card">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h3>Android 安装包</h3>
          <button v-if="state.apk" type="button" class="primary" :disabled="busy" @click="exportViewer">导出 APK</button>
        </div>
        <div v-if="state.apk">
          <p class="font-medium text-teal-800">
            ucm Viewer {{ state.apk.versionName }}
            <span v-if="state.apk.versionName.includes('-dev+')">（试用版）</span>
            <span v-else-if="state.apk.preview">（预览版）</span>
          </p>
          <p class="hint mt-1 whitespace-pre-line">{{ state.apk.notes }}</p>
        </div>
        <p v-else class="hint">当前没有可用的安装包。</p>
        <p v-if="state.apk" class="hint">首次安装时，将导出的 APK 传到手机或电视，按系统提示安装。</p>
      </section>
      <template v-if="state.canCheckUpdate">
        <section class="card">
          <div class="flex items-center justify-between gap-3">
            <h3>从 GitHub 获取更新</h3>
            <button type="button" class="secondary" :disabled="busy || state.checkingUpdate" @click="checkUpdate(state)">检查更新</button>
          </div>
          <p v-if="state.updateStatus" role="status" class="text-slate-700">{{ state.updateStatus }}</p>
          <p class="hint">开启远程阅读后，电脑每天自动从 GitHub 检查并下载兼容的新版。服务关闭时仍可手动检查。</p>
          <div class="border-t border-slate-100 pt-4">
            <label class="flex w-fit items-center gap-2">
              <input type="checkbox" role="switch" :checked="state.useViewerProxy" :disabled="busy"
                     aria-describedby="viewer-proxy-hint" @change="changeSwitch($event, setViewerProxy)">
              检查和下载更新时使用代理
            </label>
            <p id="viewer-proxy-hint" class="hint mt-1 pl-6">
              下次检查时使用「网络与代理」中已保存的地址，不发送 Cookie。代理不可用时停止更新，不影响局域网阅读。
              <span v-if="state.checkingUpdate" class="text-amber-800">切换会停止本次检查或下载。</span>
            </p>
          </div>
        </section>
        <section class="card">
          <h3>本机试用版</h3>
          <div>
            <label class="flex w-fit items-center gap-2">
              <input type="checkbox" role="switch" :checked="state.viewerTrials" :disabled="busy"
                     aria-describedby="viewer-trial-hint" @change="changeSwitch($event, setViewerTrials)">
              提供本机试用版
            </label>
            <p id="viewer-trial-hint" class="hint mt-1 pl-6">
              手机和电视可从本机获取试用版。关闭后已安装的试用版不会降级，仍可更新到构建号更高的兼容版本。
            </p>
            <p v-if="state.trialStatus" role="status" class="mt-2 pl-6 text-slate-700">{{ state.trialStatus }}</p>
          </div>
        </section>
      </template>
    </template>
  </div>
</template>

<style scoped>
@reference "./style.css";
.card { @apply space-y-4 rounded-xl border border-slate-200 bg-white p-5; }
h3 { @apply text-[15px] font-semibold text-slate-800; }
.hint { @apply text-sm leading-6 text-slate-500; }
input[role=switch] { @apply size-4 shrink-0 accent-teal-700; }
</style>
