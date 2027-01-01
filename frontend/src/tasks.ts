import { Events } from '@wailsio/runtime'
import { computed, inject, onUnmounted, provide, reactive, ref, type InjectionKey } from 'vue'
import { taskProgress, taskSeen, type TaskProgress } from './taskApi'

const key: InjectionKey<ReturnType<typeof provideTasks>> = Symbol('tasks')

export const scanLabels: Record<string, string> = {
  scanning: 'EhViewer 快速扫描',
  deep_scanning: '深度扫描',
  target_scanning: '扫描目标书库',
  local_preview: '本地目录快速扫描',
  local_apply: '处理本地漫画',
  webp_inventory: 'WebP 盘点',
  webp_trial: 'WebP 试转',
  webp_convert: 'WebP 转换',
  webp_restore: '还原 WebP 转换备份',
}

export const taskLabels: Record<string, string> = {
  ...scanLabels,
  packing: '打包',
  organizing: '整理',
  fetching_tags: '拉取标签',
}

// Keep only the messages. Actions and counts always belong to the latest result.
function createIssues() {
  const groups = reactive(new Map<string, { errors: Set<string>; warnings: Set<string>; packHistory: Set<string> }>())
  function add(key: string, kind: 'errors' | 'warnings' | 'packHistory', messages?: string[] | null) {
    if (!messages?.length) return
    if (!groups.has(key)) groups.set(key, { errors: new Set(), warnings: new Set(), packHistory: new Set() })
    const entries = groups.get(key)![kind]
    for (const message of messages) entries.add(message)
  }
  return { groups, add }
}

export function createSinglePack() {
  return reactive({ gid: '', busy: false, message: '', issues: createIssues() })
}

function newer(next: TaskProgress, last?: TaskProgress) {
  if (!last) return true
  if (last.status !== 'running') return false
  if (last.seq !== undefined && next.seq !== undefined) return next.seq > last.seq
  return next.status !== 'running' || last.seq === undefined
}

export function provideTasks(refresh: () => void) {
  const progress = ref<TaskProgress>()
  const tracking = ref(false)
  const singlePack = createSinglePack()
  const running = computed(() => tracking.value || singlePack.busy)
  const issues = createIssues()
  const alerts = reactive(new Set<string>())
  let generation = 0
  let timer: ReturnType<typeof setTimeout>
  let receive: ((snapshot: TaskProgress) => void) | undefined
  const unsubscribe = Events.On('ehv:task-progress', event => receive?.(event.data))

  function clearIssues() {
    issues.groups.clear()
    alerts.clear()
  }

  function stop() {
    generation++
    clearTimeout(timer)
    receive = undefined
  }

  async function track(launch?: () => Promise<string>) {
    const request = ++generation
    tracking.value = true
    let id = ''
    // Events may arrive before launch returns or the restored task ID is known.
    const pending = new Map<string, TaskProgress>()
    receive = next => {
      if (!next?.task_id) return
      if (!id) {
        if (newer(next, pending.get(next.task_id))) pending.set(next.task_id, next)
      } else if (next.task_id === id && newer(next, progress.value)) {
        void update(next)
      }
    }

    function checkAfterSilence() {
      clearTimeout(timer)
      timer = setTimeout(read, 5000)
    }

    function fail(cause: unknown, fallback = '无法读取后台任务，请刷新窗口。') {
      stop()
      tracking.value = false
      progress.value = undefined
      alerts.add(cause instanceof Error ? cause.message : fallback)
    }

    function takePending(taskId: string) {
      const queued = pending.get(taskId)
      pending.clear()
      return queued
    }

    async function update(snapshot: TaskProgress) {
      if (snapshot.status === 'running') {
        progress.value = snapshot
        checkAfterSilence()
        return
      }

      // Stop both sources before awaiting the acknowledgement of this result.
      stop()
      const terminal = generation
      if (!id) tracking.value = false
      try {
        const show = snapshot.task_id && !snapshot.seen && await taskSeen(snapshot.task_id)
        if (generation !== terminal) return
        progress.value = show ? snapshot : undefined
        if (show) {
          const { phase, result } = snapshot
          if (snapshot.status === 'failed') alerts.add(`${taskLabels[phase] ?? '后台任务'}失败 · ${snapshot.message}`)
          issues.add(phase, 'errors', result?.errors)
          issues.add(phase, 'warnings', result?.warnings)
        }
        const needsRefresh = snapshot.phase === 'local_preview'
          ? snapshot.status === 'failed' || !!(snapshot.result?.library_changed || snapshot.result?.stale_packed || snapshot.result?.restored_packed)
          : !['webp_inventory', 'webp_trial'].includes(snapshot.phase)
        if ((id || show) && needsRefresh) refresh()
        tracking.value = false
      } catch (cause) {
        if (generation === terminal) fail(cause)
      }
    }

    async function read() {
      const before = progress.value
      try {
        let snapshot = await taskProgress(id)
        if (generation !== request) return
        if (!id && snapshot.status === 'running') {
          id = snapshot.task_id
          const queued = takePending(id)
          if (queued && newer(queued, snapshot)) snapshot = queued
        }
        if ((id && snapshot.task_id !== id) || !newer(snapshot, progress.value)) {
          if (progress.value === before) checkAfterSilence()
          return
        }
        await update(snapshot)
      } catch (cause) {
        if (generation === request && progress.value === before) fail(cause)
      }
    }

    if (launch) {
      try {
        id = await launch()
        if (generation !== request) return
      } catch (cause) {
        if (generation === request) fail(cause, '无法启动后台任务。')
        return
      }
    }
    const first = read()
    if (id) {
      const queued = takePending(id)
      if (queued) receive?.(queued)
    }
    await first
  }

  function start(launch: () => Promise<string>) {
    if (running.value) return
    progress.value = undefined
    return track(launch)
  }

  function restoreTasks(writable: boolean) {
    stop()
    progress.value = undefined
    clearIssues()
    Object.assign(singlePack, createSinglePack())
    tracking.value = writable
    if (writable) void track()
  }
  onUnmounted(() => {
    stop()
    unsubscribe()
  })
  const tasks = { restoreTasks, start, progress, running, singlePack, alerts, issues: issues.groups, clearIssues }
  provide(key, tasks)
  return tasks
}

export function useTasks() {
  return inject(key, undefined)
}
