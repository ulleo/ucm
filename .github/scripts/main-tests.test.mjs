import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { mainTests } from './main-tests.mjs'

const repo = 'owner/project'
const sha = 'a'.repeat(40)
const options = { repo, sha, mode: 'joint' }

function fixture(mac = 'macos-26-intel', windows = 'windows-2025-vs2026') {
  const records = {}
  function workflow(name, id, labels) {
    const path = '.github/workflows/' + name + '.yml'
    const run = { id, path, repository: { full_name: repo }, head_repository: { full_name: repo },
      head_branch: 'main', head_sha: sha, event: 'push', status: 'completed', conclusion: 'success',
      updated_at: '2027-01-01T12:02:00Z' }
    const file = name === 'viewer' ? '.github/workflows/viewer-build.yml' : path
    const steps = [...readFileSync(file, 'utf8').matchAll(/^      - (name|run): (.*)$/gm)]
      .map(([, key, value]) => ({ name: (key === 'run' ? 'Run ' : '') + value, conclusion: 'success' }))
    const jobs = labels.map(label => ({ run_id: id, run_attempt: 1, head_sha: sha,
      started_at: '2027-01-01T12:00:00Z', completed_at: run.updated_at,
      labels: [label], steps: structuredClone(steps), conclusion: 'success' }))
    const artifacts = labels.map((label, i) => ({
      name: 'tests-' + name + '-' + label + '-1-' + String(id + i).repeat(64), expired: false, created_at: '2027-01-01T12:01:00Z',
    }))
    const runs = [run]
    records['workflows/' + name + '.yml/runs'] = { workflow_runs: runs }
    records['runs/' + id + '/jobs'] = { jobs }
    records['runs/' + id + '/artifacts'] = { artifacts }
    return { run, runs, jobs, artifacts }
  }
  const checks = workflow('checks', 1, ['ubuntu-latest'])
  const desktop = workflow('desktop', 2, [windows, mac])
  const viewer = workflow('viewer', 4, ['ubuntu-latest'])
  return { checks, desktop, viewer, api: path => records[path.split('?')[0]] }
}

test('按发布范围核对主分支，手动补跑有效，试验不能代替原生全测', () => {
  const { api, desktop } = fixture()
  desktop.run.event = 'workflow_dispatch'
  desktop.runs.push({ ...desktop.run, id: 5, display_title: 'Mac 集中打包试验' })
  const hashes = ['2', '3', '4'].map(n => n.repeat(64))
  assert.deepEqual(mainTests(options, api), hashes)
  assert.deepEqual(mainTests({ ...options, mode: 'published' }, api), hashes.slice(0, 2))
  assert.deepEqual(mainTests({ ...options, mode: 'standalone' }, api), hashes.slice(2))
  desktop.runs.shift()
  assert.throws(() => mainTests(options, api), /desktop.yml/)
})

test('默认只复用 Intel 和指定 Windows 镜像，显式切换 ARM64 时重新核对', () => {
  const arm = fixture('macos-latest')
  assert.throws(() => mainTests(options, arm.api), /macos-26-intel/)
  assert.throws(() => mainTests({ ...options, intel: false }, fixture().api), /macos-latest/)
  assert.equal(mainTests({ ...options, intel: false }, arm.api).length, 3)
  assert.throws(() => mainTests(options, fixture('macos-26-intel', 'windows-latest').api), /windows-2025-vs2026/)
})

test('不借用其他仓库、分支、提交或旧的成功结果，不遗漏取消和跳过的步骤', () => {
  for (const change of [{ head_sha: 'b'.repeat(40) }, { head_branch: 'feature' },
    { head_repository: { full_name: 'fork/project' } }, { event: 'pull_request' }, { status: 'queued' }]) {
    const { api, checks } = fixture()
    Object.assign(checks.run, change)
    assert.throws(() => mainTests(options, api), /checks.yml/)
  }
  const { api, desktop, viewer } = fixture()
  desktop.runs.push({ ...desktop.run, id: 1, updated_at: '2027-01-02T12:02:00Z', conclusion: 'failure' })
  assert.throws(() => mainTests(options, api), /desktop.yml/)
  desktop.runs.pop()
  desktop.jobs[0].steps.find(s => s.name === '验证其余桌面功能').conclusion = 'skipped'
  assert.throws(() => mainTests(options, api), /windows-2025-vs2026/)
  viewer.jobs[0].conclusion = 'cancelled'
  assert.throws(() => mainTests({ ...options, mode: 'standalone' }, api), /viewer.yml/)
})

test('部分重跑只认该作业通过的轮次，环境记录过期时补测', () => {
  const { api, desktop, viewer } = fixture()
  desktop.jobs[0].run_attempt = 2
  desktop.jobs[1].run_attempt = 2
  desktop.jobs[0].started_at = '2027-01-01T12:01:30Z'
  viewer.artifacts[0].expired = true
  assert.deepEqual(mainTests(options, api), ['3'.repeat(64)])
})

test('仅标签推送可以复用与当前环境完全匹配的测试', t => {
  const cwd = mkdtempSync(join(tmpdir(), 'ucm-ci-'))
  t.after(() => rmSync(cwd, { recursive: true, force: true }))
  const output = join(cwd, 'output')
  const script = fileURLToPath(new URL('test-environment.mjs', import.meta.url))
  const run = env => execFileSync(process.execPath, [script, 'desktop', 'macos-26-intel'], {
    cwd, env: { ...process.env, GITHUB_OUTPUT: output, GITHUB_EVENT_NAME: 'push', GITHUB_REF_TYPE: 'tag',
      GITHUB_SHA: sha, ImageOS: 'os', ImageVersion: '1', GITHUB_RUN_ATTEMPT: '1', ...env },
  })
  run({ TESTED: '' })
  const TESTED = readFileSync(output, 'utf8').match(/-([a-f0-9]{64})\n/)[1]
  run({ TESTED })
  run({ TESTED, GITHUB_EVENT_NAME: 'workflow_dispatch' })
  run({ TESTED, GITHUB_REF_TYPE: 'branch' })
  run({ TESTED, ImageVersion: '2' })
  run({ TESTED, GITHUB_SHA: 'b'.repeat(40) })
  assert.deepEqual(readFileSync(output, 'utf8').match(/reuse=\w+/g),
    ['reuse=false', 'reuse=true', 'reuse=false', 'reuse=false', 'reuse=false', 'reuse=false'])
})
