<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { discover, forget, pair, probe, switchAddress, type Connection, type Host } from './api'
import Icon from './ShelfIcon.vue'

const props = defineProps<{ host?: Host }>()
const emit = defineEmits<{ close: []; connected: [value: Connection]; forgotten: [] }>()
const dialog = ref<HTMLDialogElement>()
const step = ref<'manage' | 'address' | 'verify' | 'forget'>(props.host?.id ? 'manage' : 'address')
const address = ref(props.host?.address || '')
const primary = ref(props.host?.primaryAddress || '')
const backup = ref(props.host?.backupAddress || '')
const candidate = ref<Host>()
const password = ref('')
const pending = ref(false)
const issue = ref(props.host?.issue || '')
const searching = ref(false)
const addresses = ref<string[]>([])
const hint = ref('')

onMounted(() => {
  dialog.value?.showModal()
  if (step.value === 'address') find()
})
async function find() {
  if (searching.value) return
  searching.value = true
  try {
    addresses.value = await discover() ?? []
    hint.value = addresses.value.length ? '附近的电脑' : '未发现附近的电脑，可以手动填写地址。'
  } catch {
    hint.value = '无法自动发现电脑，请手动填写地址。'
  } finally { searching.value = false }
}
async function run(action: () => Promise<void>) {
  if (pending.value) return
  issue.value = ''
  pending.value = true
  try { await action() }
  catch (e) { issue.value = e instanceof Error ? e.message : '无法连接，请检查地址和远程阅读设置。' }
  finally { pending.value = false }
}
function check(value: string) {
  address.value = value.trim()
  run(async () => {
    candidate.value = await probe(address.value)
    step.value = 'verify'
  })
}
function approve() {
  const host = candidate.value
  if (host) run(async () => {
    try { emit('connected', await pair(host, password.value)) }
    finally { password.value = '' }
  })
}
function useRoute(secondary: boolean) {
  run(async () => emit('connected', await switchAddress(secondary ? backup.value : primary.value, secondary)))
}
function back() {
  issue.value = password.value = ''
  if (step.value === 'verify') step.value = 'address'
  else if (step.value === 'manage' || !props.host?.id) emit('close')
  else step.value = 'manage'
}
</script>

<template>
  <dialog ref="dialog" class="connection" aria-labelledby="connect-title" @cancel.prevent="!pending && emit('close')">
    <header>
      <h2 id="connect-title">{{ ({ address: '连接远程书库', verify: '核对电脑身份', manage: '管理远程连接', forget: '忘记这台电脑？' })[step] }}</h2>
      <button aria-label="关闭" :disabled="pending" @click="emit('close')"><Icon name="close"/></button>
    </header>
    <fieldset :disabled="pending">
      <template v-if="step === 'address'">
        <p>在另一台 UCM 的「设置」中开启远程阅读，允许当前网络访问。</p>
        <div class="row"><small>{{ searching ? '正在查找附近的电脑…' : hint }}</small><button :disabled="searching" @click="find">重新查找</button></div>
        <div class="peers">
          <button v-for="item in addresses" :key="item" @click="check(item)"><Icon name="monitor"/>{{ item }}<Icon name="next"/></button>
        </div>
        <label>手动填写地址<input v-model.trim="address" placeholder="IPv4 地址:端口" spellcheck="false" @keydown.enter="check(address)"></label>
        <footer><button @click="back">{{ host?.id ? '返回' : '取消' }}</button><button class="primary" :disabled="!address" @click="check(address)">下一步</button></footer>
      </template>
      <template v-else-if="step === 'verify' && candidate">
        <p>请与 {{ candidate.address }} 上显示的校验码逐组核对。完全一致后，再输入访问密码。</p>
        <strong class="verification">{{ candidate.code }}</strong>
        <p v-if="host?.id && host.id !== candidate.id">连接成功后将替换「{{ host.name }}」的配对，保留这台电脑上的阅读记录和收藏。</p>
        <label>访问密码<input v-model="password" type="password" autocomplete="off" @keydown.enter="approve"></label>
        <footer><button @click="back">返回</button><button class="primary" :disabled="!password" @click="approve">校验码一致，连接</button></footer>
      </template>
      <template v-else-if="step === 'manage' && host">
        <p><b>{{ host.name }}</b> · {{ host.address }}</p><small>校验码 {{ host.code }}</small>
        <p>原地址和备用地址共用配对与进度。只在验证成功后保存所选线路。</p>
        <label>原地址<span class="row"><input v-model.trim="primary" @keydown.enter="useRoute(false)"><button class="secondary" :disabled="!primary" @click="useRoute(false)">连接</button></span></label>
        <label>备用地址<span class="row"><input v-model.trim="backup" placeholder="IPv4 地址:端口" @keydown.enter="useRoute(true)"><button class="secondary" :disabled="!backup" @click="useRoute(true)">连接</button></span></label>
        <footer>
          <button class="danger" @click="issue = ''; step = 'forget'">忘记电脑</button>
          <button class="secondary" @click="step = 'address'; issue = ''; find()">重新配对或更换电脑</button>
        </footer>
      </template>
      <template v-else>
        <p>仅移除本机保存的地址和登录凭据，保留阅读记录及收藏。再次连接需要重新配对。</p>
        <footer><button @click="back">取消</button><button class="danger" @click="run(async () => { await forget(); emit('forgotten') })">确认忘记</button></footer>
      </template>
    </fieldset>
    <p v-if="issue" role="alert" class="danger">{{ issue }}</p>
    <p v-else-if="pending" role="status">正在处理…</p>
  </dialog>
</template>

<style scoped>
.connection { margin:auto; width:min(450px,92vw); max-height:91vh; padding:24px; border:1px solid var(--line); border-radius:18px; background:var(--surface); color:var(--ink); font-size:14px; box-shadow:0 12px 54px #17273b20; }
.connection::backdrop { background:#10213355; }
h2 { font-size:19px; font-weight:650; }
header, footer, .row { display:flex; align-items:center; gap:10px; justify-content:space-between; }
.connection p { color:var(--muted); margin-top:16px; line-height:1.65; overflow-wrap:anywhere; }
small { font-size:13px; color:var(--muted); }
label { display:block; margin:16px 0 6px; font-weight:550; }
input { display:block; width:100%; min-width:0; padding:9px 12px; font-weight:400; border:1px solid color-mix(in srgb, var(--muted) 45%, var(--surface)); border-radius:8px; margin-top:6px; }
.row { margin-top:8px; }
.row input { margin:0; }
button { flex-shrink:0; }
header button { padding:6px; }
.peers { max-height:150px; overflow:auto; }
.peers button { width:100%; justify-content:flex-start; padding:10px; }
.peers button:hover, header button:hover { background:var(--soft); }
footer { margin-top:22px; justify-content:flex-end; }
.verification { display:block; padding:13px 0; margin:16px 0; border-radius:10px; color:var(--accent); background:var(--tint); text-align:center; font:600 18px ui-monospace,monospace; letter-spacing:1px; }
.connection .danger { color:var(--danger); }
footer .danger:first-child { margin-right:auto; }
</style>
