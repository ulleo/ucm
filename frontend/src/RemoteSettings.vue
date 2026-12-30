<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import {
  allowNetwork, checkViewerUpdate, exportAPK, remoteState, removeDevice, retry, reuse,
  setBackground, setEnabled, setPassword, setViewerProxy, setViewerTrials, type RemoteNetwork, type RemoteState,
} from './remote'
import UiIcon from './UiIcon.vue'

defineProps<{ remoteOnly: boolean; running?: boolean; library?: { database: string; target: string } }>()
defineEmits<{ back: [] }>()
const state = shallowRef<RemoteState>()
const password = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')
const previous = ref('')
watch(state, next => {
  if (!next?.bindings.some(b => b.id === previous.value)) previous.value = ''
})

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
  apply(() => save(enabled))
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
  <section class="flex max-h-[calc(100dvh-3rem)] flex-col overflow-hidden text-sm">
    <h2 id="settings-heading" tabindex="-1" class="flex shrink-0 items-center gap-2 border-b border-slate-200 px-6 py-3 text-lg font-semibold">
      <UiIcon name="read" class="size-5 text-teal-700" />远程阅读
    </h2>
    <div v-if="state" class="min-h-0 space-y-4 overflow-auto px-6 py-5 wrap-anywhere">
      <div class="flex items-center gap-3">
        <div class="grow">
          <h3 class="font-semibold">{{ state.computerName }}</h3>
          <p role="status" :class="state.running ? 'text-teal-700' : 'text-slate-600'">{{ state.status }}</p>
        </div>
        <label class="flex shrink-0 items-center gap-2">
          <input type="checkbox" role="switch" :checked="state.enabled" class="size-4 accent-teal-700"
                 :disabled="busy || !state.hasPassword" @change="changeSwitch($event, setEnabled)">
          开启服务
        </label>
      </div>
      <div v-if="state.code" class="rounded-lg bg-teal-50 px-3 py-2 text-teal-950">
        校验码 <code class="ml-2 select-text font-semibold">{{ state.code }}</code>
        <p class="mt-1 text-xs">首次连接时，请先核对两端校验码，一致后再在 Viewer 输入密码。</p>
      </div>
      <div>
        <div class="flex items-center gap-2">
          <label for="viewer-password">访问密码</label>
          <input id="viewer-password" v-model="password" type="password" autocomplete="new-password"
                 :disabled="busy" :placeholder="state.hasPassword ? '已设置，输入新密码可更改' : '请先设置固定密码'"
                 class="min-w-0 grow rounded-lg border border-slate-300 px-3 py-1.5 outline-teal-700">
          <button class="secondary" :disabled="busy || !password.trim()" @click="savePassword">{{ state.hasPassword ? '更改密码' : '设置密码' }}</button>
        </div>
        <p v-if="state.hasPassword" class="mt-1 text-xs text-amber-900">更改密码会让所有设备退出登录。</p>
      </div>
      <section class="space-y-2 border-t border-slate-200 pt-3">
        <h3 class="font-semibold">网络与连接地址</h3>
        <p class="text-xs leading-5 text-slate-600">
          只允许可信网络。无法识别的网络仅本次有效，断开或退出后需重新允许。
        </p>
        <p v-if="!state.networks.length" class="text-slate-600">未检测到网络，请检查网络连接。</p>
        <div v-for="network in state.networks" :key="network.id" class="flex items-center gap-3">
          <div class="grow">
            {{ network.name }}
            <code class="ml-2 select-text" :class="network.address ? 'text-teal-800' : 'text-slate-500'">{{ network.address || network.ip }}</code>
            <span v-if="!network.address" class="ml-2 text-xs text-slate-500">未监听</span>
            <p v-if="network.issue" class="text-xs text-amber-900">{{ network.issue }}</p>
          </div>
          <select :aria-label="network.name + ' ' + network.ip" :value="network.mode" :disabled="busy"
                  class="shrink-0 rounded-lg border border-slate-300 px-2 py-1.5" @change="changeNetwork(network, $event)">
            <option value="deny">不允许</option>
            <option value="once">仅本次允许</option>
            <option v-if="network.rememberable" value="remember">允许并记住</option>
          </select>
        </div>
      </section>
      <section class="space-y-2 border-t border-slate-200 pt-3">
        <h3 class="font-semibold">后台运行</h3>
        <div class="flex flex-wrap gap-x-6 gap-y-2">
          <label class="flex items-center gap-2">
            <input type="checkbox" role="switch" :checked="state.background" class="size-4 accent-teal-700"
                   :disabled="busy" @change="changeSwitch($event, value => setBackground(value, false))">
            关闭主窗口后在后台运行
          </label>
          <label class="flex items-center gap-2" :class="{ 'text-slate-500': !state.background }">
            <input type="checkbox" role="switch" :checked="state.loginStart" class="size-4 accent-teal-700"
                   :disabled="busy || !state.background" @change="changeSwitch($event, value => setBackground(true, value))">
            登录电脑后在后台启动
          </label>
        </div>
        <p class="text-xs leading-5 text-slate-600">
          后台运行时，可从 macOS 菜单栏或 Windows 系统托盘打开主窗口、启停服务或退出 UCM。<br>
          登录启动时不显示主窗口。关闭后台运行会同时取消登录启动。
        </p>
      </section>
      <section class="space-y-2 border-t border-slate-200 pt-3">
        <h3 class="font-semibold">已登录设备 · {{ state.devices.length }}</h3>
        <p v-if="state.devices.length" class="text-xs text-slate-600">移除后，知道当前密码的设备仍可重新登录。</p>
        <div v-for="device in state.devices" :key="device.id" class="flex items-center gap-3">
          <span class="grow">{{ device.name }}</span>
          <time :datetime="device.createdAt" class="shrink-0 text-xs text-slate-500">{{ new Date(device.createdAt).toLocaleString() }}</time>
          <button class="secondary shrink-0" :aria-label="'移除 ' + device.name" :disabled="busy"
                  @click="apply(() => removeDevice(device.id))">移除</button>
        </div>
      </section>
      <section class="space-y-2 border-t border-slate-200 pt-3">
        <div class="flex flex-wrap items-center gap-2">
          <h3 class="grow font-semibold">ucm Viewer
            <span v-if="state.apk" class="ml-1 font-normal">
              {{ state.apk.versionName }}
              <span v-if="state.apk.versionName.includes('-dev+')" class="text-xs">（试用版）</span>
              <span v-else-if="state.apk.preview">（预览版）</span>
            </span>
          </h3>
          <div class="flex gap-2">
            <button v-if="state.canCheckUpdate" class="secondary" :disabled="busy || state.checkingUpdate"
                    @click="checkUpdate(state)">检查更新</button>
            <button v-if="state.apk" class="secondary" :disabled="busy" @click="exportViewer">导出 APK</button>
          </div>
        </div>
        <p v-if="state.updateStatus" role="status" class="text-slate-700">{{ state.updateStatus }}</p>
        <p class="text-xs leading-5 text-slate-600">{{ state.apk ? state.apk.notes : '此版本未内置可用的安装包。' }}</p>
        <template v-if="state.canCheckUpdate">
          <p class="text-xs leading-5 text-slate-600">服务开启时，电脑每天自动到 GitHub 检查一次更新，下载兼容的新版供手机和电视安装。</p>
          <div>
            <label class="flex w-fit items-center gap-2">
              <input type="checkbox" role="switch" :checked="state.useViewerProxy" class="size-4 accent-teal-700"
                     :disabled="busy" aria-describedby="viewer-proxy-hint" @change="changeSwitch($event, setViewerProxy)">
              更新时使用 ExHentai 代理
            </label>
            <p id="viewer-proxy-hint" class="mt-1 pl-6 text-xs leading-5 text-slate-600">
              检查和下载 GitHub 更新时使用「ExHentai 网络设置」保存的代理（支持 HTTP 和 SOCKS5 等），不发送 Cookie。
              <span v-if="state.checkingUpdate" class="text-amber-900">切换会停止本次检查或下载。</span>
            </p>
          </div>
          <div>
            <label class="flex w-fit items-center gap-2">
              <input type="checkbox" role="switch" :checked="state.viewerTrials" class="size-4 accent-teal-700"
                     :disabled="busy" aria-describedby="viewer-trial-hint" @change="changeSwitch($event, setViewerTrials)">
              提供本机试用版
            </label>
            <p id="viewer-trial-hint" class="mt-1 pl-6 text-xs leading-5 text-slate-600">
              手机和电视可从本机获取试用版。关闭后已安装的试用版不会降级，仍可更新到构建号更高的兼容版本。
            </p>
            <p v-if="state.trialStatus" role="status" class="mt-1 pl-6 text-slate-700">{{ state.trialStatus }}</p>
          </div>
        </template>
      </section>
      <details v-if="!running && library?.target && state.bindings.length" class="rounded-lg border border-slate-200 px-3 py-2">
        <summary class="cursor-pointer font-medium">沿用原书库的阅读记录</summary>
        <div class="mt-3 space-y-2 text-xs leading-5">
          <p>当前工作库 · {{ library.database }}<br>当前书库 · {{ library.target }}</p>
          <p class="text-amber-900">仅用于整库搬迁或恢复备份。请选择原书库，核验通过后按未变的相对路径沿用记录，旧位置不再沿用。</p>
          <label v-for="item in state.bindings" :key="item.id" class="flex items-center gap-2">
            <input v-model="previous" type="radio" name="previous" :value="item.id" :disabled="busy" class="accent-teal-700">
            <span>原工作库 · {{ item.database }}<br>原书库 · {{ item.target }}</span>
          </label>
          <button class="primary" :disabled="busy || !previous" @click="usePrevious">确认沿用</button>
        </div>
      </details>
    </div>
    <p v-else-if="!error" role="status" class="px-6 py-5 text-slate-600">正在读取远程阅读设置…</p>
    <p v-if="error || notice" :role="error ? 'alert' : 'status'" :class="error ? 'text-rose-700' : 'text-teal-800'"
       class="max-h-24 shrink-0 overflow-auto px-6 pb-3 wrap-anywhere">{{ error || notice }}</p>
    <footer class="flex shrink-0 justify-end border-t border-slate-200 bg-slate-50 px-6 py-3">
      <button v-if="error || state && ((!state.running && state.status !== '已关闭') || state.networks.some(n => n.issue))"
              class="secondary mr-auto" :disabled="busy" @click="apply(retry)">重试</button>
      <span v-if="running" class="mr-auto self-center text-xs text-slate-600">任务进行中，工作库设置暂不可用。</span>
      <button class="secondary" @click="$emit('back')">{{ remoteOnly ? '关闭' : '返回设置' }}</button>
    </footer>
  </section>
</template>
