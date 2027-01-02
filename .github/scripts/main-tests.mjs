import { execFileSync } from 'node:child_process'
import { appendFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

// 只接受本仓库 main 上同一提交的日常运行或手动补跑。不能只查最近的成功记录。
export function mainTests({ repo, sha, mode, intel = true }, api) {
  if (!['joint', 'published', 'standalone'].includes(mode)) throw new Error('未知发布方式')
  const mac = intel ? 'macos-26-intel' : 'macos-latest'
  const workflows = {
    checks: { labels: ['ubuntu-latest'], steps: ['Run node --test .github/scripts/main-tests.test.mjs', 'Run npm test', 'Run npm run build',
      'Run go test ./internal/... ./acceptance', 'Run go vet ./internal/... ./acceptance'] },
  }
  if (mode !== 'standalone') workflows.desktop = {
    labels: ['windows-2025-vs2026', mac], steps: ['构建本地桌面应用', '验收应用启动与 Viewer 服务端口'],
  }
  if (mode !== 'published') workflows.viewer = {
    labels: ['ubuntu-latest'], steps: ['验证 Viewer 签名和版本规则', '运行单元测试并编译设备测试，开发构建同时验收未签名的 Release'],
  }
  const tested = []
  for (const [name, { labels, steps }] of Object.entries(workflows)) {
    const file = name + '.yml'
    const { workflow_runs } = api(`workflows/${file}/runs?branch=main&head_sha=${sha}&per_page=100`)
    const run = workflow_runs.filter(r => r.head_branch === 'main' && r.head_sha === sha &&
      r.repository.full_name === repo && r.head_repository?.full_name === repo &&
      r.path === '.github/workflows/' + file && ['push', 'workflow_dispatch'].includes(r.event) &&
      !(name === 'desktop' && r.event === 'workflow_dispatch' && r.display_title === 'Mac 集中打包试验'))
      .sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at) || b.id - a.id)[0]
    const hint = `请在 main 核对或补跑 ${file} 对应的提交 ${sha}`
    if (run?.status !== 'completed' || run.conclusion !== 'success') throw new Error(hint)
    const { jobs } = api(`runs/${run.id}/jobs?filter=latest&per_page=100`)
    for (const label of labels) {
      const job = jobs.find(j => j.run_id === run.id && j.head_sha === sha && j.labels.includes(label) &&
        j.conclusion === 'success' && steps.every(step => j.steps.some(s => s.name === step && s.conclusion === 'success')))
      if (!job) throw new Error(`${hint}，缺少 ${label} 的完整验证`)
      if (job.html_url) console.log(file, label, job.html_url)
      // 桌面每次都启动实际产物，只有 Viewer 复用源码测试。
      if (name !== 'viewer') continue
      const { artifacts } = api(`runs/${run.id}/artifacts?per_page=100`)
      // 部分重跑会更新未重跑作业的 run_attempt，但保留实际执行时间。
      const prefix = `tests-${name}-${label}-`
      const records = artifacts.filter(a => !a.expired && a.name.startsWith(prefix) &&
        Date.parse(a.created_at) >= Date.parse(job.started_at) && Date.parse(a.created_at) <= Date.parse(job.completed_at))
      if (records.length === 1) {
        const match = /^\d+-([a-f0-9]{64})$/.exec(records[0].name.slice(prefix.length))
        if (match) tested.push(match[1])
      }
    }
  }
  return tested
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const { GITHUB_REPOSITORY: repo, GITHUB_SHA: sha, UCM_VIEWER_MODE: mode, UCM_MACOS_INTEL } = process.env
  const tested = mainTests({ repo, sha, mode, intel: UCM_MACOS_INTEL?.toLowerCase() !== 'false' }, path =>
    JSON.parse(execFileSync('gh', ['api', `repos/${repo}/actions/${path}`], { encoding: 'utf8' })))
  appendFileSync(process.env.GITHUB_OUTPUT, 'tested=' + tested.join(',') + '\n')
}
