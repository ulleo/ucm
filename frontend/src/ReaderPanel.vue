<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import ReaderIcon from './ReaderIcon.vue'
import { actions, defaults, distances, fixed, shortcut, type Action, type Bindings, type Mode, type Preferences } from './readerPreferences'

const props = defineProps<{ help: boolean; strip: boolean; mode: Mode }>()
const prefs = defineModel<Preferences>('prefs', { required: true })
const emit = defineEmits<{ close: []; selectMode: [mode: Mode] }>()
const modes = { auto: '自动识别', page: '左右翻页', strip: '上下连读' } as const
const labels = { page: '页码位置', progress: '进度条位置' } as const
const sheet = ref<HTMLElement>()
const draft = ref<Bindings>()
const editing = ref<Action>()
const message = ref('')
const prompt = '点按键位后，按下新快捷键'

const helpRows = computed(() => {
  const keys = prefs.value.keys
  const paired = props.strip || prefs.value.sizing === 'full'
  return actions.filter(([id]) => !paired || (id !== 'scrollUp' && id !== 'scrollDown'))
    .map(([id, label]) => {
      if (paired && id === 'prevPage') return { id, label: props.strip ? '向上滚动' : label, key: keys.prevPage + ' / ' + keys.scrollUp }
      if (paired && id === 'nextPage') return { id, label: props.strip ? '向下滚动' : label, key: keys.nextPage + ' / ' + keys.scrollDown }
      return { id, label, key: keys[id] }
    })
})

watch([() => props.help, () => !!draft.value], () => nextTick(() => {
  sheet.value?.focus({ preventScroll: true })
  if (sheet.value) sheet.value.scrollTop = 0
}), { immediate: true })

function editKeys() {
  draft.value = { ...prefs.value.keys }
  message.value = prompt
}

function leaveEditor(save = false) {
  if (save && draft.value) prefs.value.keys = draft.value
  editing.value = draft.value = undefined
}

function choose(id: Action) {
  editing.value = id === editing.value ? undefined : id
  message.value = editing.value ? '按下新快捷键，Esc 取消' : prompt
}

function reset() {
  draft.value = { ...defaults }
  editing.value = undefined
  message.value = '已还原，点完成保存'
}

function handleEditor(event: KeyboardEvent) {
  if (!draft.value) return false
  const key = shortcut(event)
  if (key === 'Esc') {
    event.preventDefault()
    if (!event.repeat) {
      if (editing.value) {
        editing.value = undefined
        message.value = '已取消按键修改'
      } else leaveEditor()
    }
  } else if (editing.value) {
    event.preventDefault()
    if (event.repeat || ['Shift', 'Control', 'Meta', 'Alt'].includes(event.key)) return true
    const conflict = actions.find(([id]) => id !== editing.value && draft.value![id] === key)
    if (!key || key.length > 17) message.value = '请使用单键或 Shift 组合键'
    else if (key === defaults.help) message.value = 'H 固定用于快捷键帮助，请换一个键'
    else if (conflict) message.value = '该键已用于「' + conflict[1] + '」'
    else {
      draft.value[editing.value] = key
      editing.value = undefined
      message.value = '已修改，点完成保存'
    }
  }
  return true
}
defineExpose({ handleEditor })
</script>

<template>
  <div class="mask" :class="{ centered: help || draft }" @click.self="emit('close')">
    <section ref="sheet" tabindex="-1" class="sheet" role="dialog" aria-modal="true" :class="{ help }"
             :aria-label="help ? '快捷键速查' : draft ? '键盘快捷键' : '阅读设置'">
      <div class="caption">
        <button v-if="draft" class="icon" aria-label="返回阅读设置" @click="leaveEditor()"><ReaderIcon name="back" /></button>
        <h2>{{ help ? '快捷键速查' : draft ? '键盘快捷键' : '阅读设置' }}</h2>
        <button class="icon" :aria-label="help ? '关闭帮助' : '关闭设置'" @click="emit('close')">
          <ReaderIcon name="close" />
        </button>
      </div>
      <div v-if="help" class="grid-keys">
        <template v-for="{ id, label, key } in helpRows" :key="id">
          <div class="row"><span>{{ label }}</span><kbd>{{ key }}</kbd></div>
          <div v-if="id === 'zoomReset'" class="row"><span>滚轮缩放</span><kbd>Ctrl / ⌘ + 滚轮</kbd></div>
        </template>
        <div v-if="strip" class="row"><span>匀速滚动</span><kbd>长按 ↑ / ↓</kbd></div>
      </div>
      <div v-else-if="draft">
        <div class="grid-keys">
          <div v-for="[id, label] in actions" :key="id" class="row">
            <span>{{ label }}<small v-if="fixed(id)">固定</small></span>
            <button :disabled="fixed(id)" :class="{ wait: editing === id }"
                    :aria-label="label + '的快捷键' + (fixed(id) ? '，固定为 ' + defaults[id] + '，不可修改' : '')"
                    @click="choose(id)">{{ editing === id ? '请按键' : draft[id] }}</button>
          </div>
        </div>
        <div class="foot">
          <span role="status">{{ message }}</span>
          <button @click="reset">恢复默认</button>
          <button class="ok" @click="leaveEditor(true)">完成</button>
        </div>
      </div>
      <div v-else class="columns">
        <div class="column">
          <div>
            <h3>阅读模式</h3>
            <div class="choices modes" role="group" aria-label="阅读模式">
              <button v-for="(label, value) in modes" :key="value" :aria-pressed="mode === value" @click="emit('selectMode', value)">{{ label }}</button>
            </div>
          </div>
          <div v-if="!strip" class="pair">普通页显示
            <div class="choices" role="group" aria-label="普通页显示">
              <button :aria-pressed="prefs.sizing === 'full'" @click="prefs.sizing = 'full'">整页</button>
              <button :aria-pressed="prefs.sizing === 'wide'" @click="prefs.sizing = 'wide'">适宽</button>
            </div>
          </div>
          <div>
            <h3>预加载数量<small aria-live="polite">{{ prefs.ahead ? (prefs.ahead === 3 ? '默认 · ' : '') + '后续 ' + prefs.ahead + ' 页，之前 1 页' : '只加载可见内容' }}</small></h3>
            <div class="choices ahead" role="group" aria-label="预加载数量">
              <button v-for="value in distances" :key="value" :aria-pressed="prefs.ahead === value"
                      @click="prefs.ahead = value">{{ value ? value + ' + 1' : '关闭' }}</button>
            </div>
          </div>
          <button class="entry" @click="editKeys">
            <ReaderIcon name="keyboard" />键盘快捷键<ReaderIcon name="right" class="ml-auto" />
          </button>
        </div>
        <div class="column">
          <div class="pair">背景颜色
            <div class="choices paint" role="group" aria-label="背景颜色">
              <button :aria-pressed="prefs.background === 'night'" @click="prefs.background = 'night'">夜间</button>
              <button :aria-pressed="prefs.background === 'black'" @click="prefs.background = 'black'">纯黑</button>
            </div>
          </div>
          <div class="pair">页码常显
            <button class="switch" role="switch" aria-label="页码常显" :aria-checked="prefs.pin" @click="prefs.pin = !prefs.pin"><i /></button>
          </div>
          <div v-for="(label, item) in labels" :key="item" class="pair">
            {{ label }}
            <div class="choices" role="group" :aria-label="label">
              <button :aria-pressed="prefs[item] === 'top'" @click="prefs[item] = 'top'">上方</button>
              <button :aria-pressed="prefs[item] === 'bottom'" @click="prefs[item] = 'bottom'">下方</button>
            </div>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.mask {
  position: absolute; inset: 0; display: flex; align-items: end; justify-content: center;
  background: #0001; padding: 10px var(--side) 16px; z-index: 3;
}
.centered { align-items: center; }
.sheet {
  width: 100%; max-width: 574px; max-height: 100%; overflow: auto; outline: none; border: 1px solid #ffffff26;
  padding: 5px 13px 13px; border-radius: 20px; box-shadow: 0 4px 28px #0004;
  background: rgb(13 27 32 / .82); backdrop-filter: blur(7px); -webkit-backdrop-filter: blur(7px);
}
.sheet.help { max-width: 514px; padding: 7px 15px 12px; background: rgb(10 24 30 / .79); }
.caption, .pair, .row, h3, .foot { display: flex; align-items: center; justify-content: space-between; gap: 6px; }
.caption { padding: 0 0 4px 3px; font-size: 16px; font-weight: 600; }
.columns, .grid-keys { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); column-gap: 18px; }
.column { display: grid; gap: 2px; align-content: start; }
.column + .column { border-left: 1px solid #ffffff1c; padding-left: 13px; }
h3 { color: var(--sub); margin: 4px 0 6px; font-size: 13px; }
small, .foot span { font-size: 12px; color: var(--sub); }
.pair { min-height: 40px; }
.pair + .pair, .row { border-top: 1px solid #ffffff18; }
.choices { display: flex; gap: 3px; padding: 3px; border-radius: 12px; background: rgb(3 14 18 / .38); }
.choices button { flex: 1; font-size: 13px; min-width: 52px; padding: 0 8px; }
.modes button, .ahead button { min-width: 0; padding: 0 1px; }
.choices button[aria-pressed="true"], .foot .ok, .row .wait { background: var(--mint); color: #0e3430; font-weight: 600; }
.paint button::before { content: ''; width: 12px; height: 12px; border: 1px solid #91a3a7; border-radius: 50%; background: #000; }
.paint button:first-child::before { background: #18282d; }
.sheet .switch { padding: 0 4px; min-width: 50px; }
.switch i { width: 42px; height: 24px; border-radius: 14px; background: #627478; padding: 3px; display: flex; }
.switch i:before { content: ''; border-radius: 50%; background: #f0f7f6; width: 18px; height: 18px; }
.switch[aria-checked="true"] i { justify-content: end; background: var(--mint); }
.switch[aria-checked="true"] i:before { background: #164540; }
.sheet .entry { color: var(--mint); background: var(--soft); gap: 9px; justify-content: start; margin-top: 6px; }
.row { min-height: 45px; }
.row small { margin-left: 7px; font-size: 11px; }
.row button, .foot button, kbd {
  border-radius: 8px; background: var(--soft); color: var(--mint); min-width: 64px; min-height: 33px;
  padding: 4px 9px; border: 1px solid #ffffff21; font-size: 13px; overflow-wrap: anywhere;
}
.row button:disabled { color: var(--sub); opacity: 1; }
kbd { min-width: 32px; min-height: 0; text-align: center; font-family: inherit; font-weight: 600; }
.help .row { min-height: 43px; }
.help .grid-keys { column-gap: 32px; }
.row span, .foot button { flex-shrink: 0; }
.foot { margin-top: 10px; }
.foot span { margin-right: auto; }
@media (max-width: 570px) {
  .sheet { max-width: 420px; }
  .columns, .grid-keys { grid-template-columns: 1fr; }
  .column + .column { padding: 4px 0 0; border: none; margin-top: 4px; border-top: 1px solid #ffffff1c; }
  .row, .help .row { min-height: 34px; }
  .row button { min-height: 28px; }
  .foot { flex-wrap: wrap; justify-content: end; }
  .foot span { width: 100%; }
}
</style>
