import { execFileSync } from 'node:child_process'
import { appendFileSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { releaseVersion } from './version.mjs'

export function parseTag(tag) {
  const android = /^android-(.+)-[1-9]\d*$/.exec(tag)
  const desktop = android ? 'v' + android[1] : tag
  releaseVersion(desktop)
  return { tag, desktop, standalone: !!android, preview: desktop.includes('-preview.') }
}

export function viewerMode(tag, cwd = process.cwd()) {
  if (parseTag(tag).standalone) return 'standalone'
  // 轻量标签的 contents 是提交说明，只有带附注的标签才能请求联发。
  const ref = execFileSync('git', ['for-each-ref', '--format=%(objecttype) %(contents)', 'refs/tags/' + tag],
    { cwd, encoding: 'utf8' })
  if (!ref) throw new Error('找不到发布标签 ' + tag)
  return ref.split(/\r?\n/, 1)[0] === 'tag with-viewer' ? 'joint' : 'published'
}

// 调用方按发布时间、Release ID 倒序提供已发布记录。每渠道只取最近的
// 一份 Viewer，桌面版历史则单独过滤，避免 Android 标签改变版本前缀。
export function releasePlan(tag, releases, hasViewer) {
  const target = parseTag(tag)
  const plan = { desktop: target.desktop, standalone: target.standalone, stable: '', preview: '', previousDesktop: '' }
  for (const release of releases) {
    let item
    try {
      item = parseTag(release.tag_name)
    } catch {
      continue
    }
    if (item.tag === tag) throw new Error('该标签已发布')
    const channel = item.preview ? 'preview' : 'stable'
    const desktop = !plan.previousDesktop && !item.standalone && item.preview === target.preview
    const viewer = !plan[channel] && (item.standalone || hasViewer(item.tag))
    if (!desktop && !viewer) continue
    if (item.preview !== release.prerelease) throw new Error('发布渠道与标签不一致 ' + item.tag)
    if (desktop) plan.previousDesktop = item.tag
    if (viewer) plan[channel] = item.tag
  }
  if (target.standalone && (target.desktop !== plan.previousDesktop || !hasViewer(plan.previousDesktop))) {
    throw new Error('独立 Viewer 标签需使用同渠道最近发布的桌面版本，且该版本须已包含 Viewer')
  }
  return plan
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const releases = JSON.parse(readFileSync('build/releases.json'))
  const plan = releasePlan(process.env.GITHUB_REF_NAME, releases, tag =>
    execFileSync('git', ['ls-tree', 'refs/tags/' + tag, '--', 'viewer']).length !== 0)
  const mode = viewerMode(process.env.GITHUB_REF_NAME)
  // 只发正式桌面版时不分配新构建号，也不依赖预览版的下载。
  if (mode === 'published' && !plan.desktop.includes('-preview.')) plan.preview = ''
  console.log('Viewer 发布方式', mode)
  for (const channel of ['stable', 'preview']) {
    const tag = plan[channel]
    if (!tag) continue
    execFileSync('gh', ['release', 'download', tag, '--repo', process.env.GITHUB_REPOSITORY,
      '--dir', 'build/previous/' + channel, '--pattern', 'ucm-viewer.apk', '--pattern', 'ucm-viewer.json',
      '--pattern', 'SHA256SUMS.txt'], { stdio: 'inherit' })
  }
  appendFileSync(process.env.GITHUB_ENV, [
    'UCM_RELEASE_TAG=' + plan.desktop,
    'UCM_VIEWER_MODE=' + mode,
    'UCM_VIEWER_STABLE=' + plan.stable,
    'UCM_VIEWER_PREVIEW=' + plan.preview,
    'UCM_VIEWER_FIRST=' + (!plan.stable && !plan.preview),
  ].join('\n') + '\n')
  appendFileSync(process.env.GITHUB_OUTPUT, 'desktop=' + plan.previousDesktop + '\nlatest=' + (releases[0]?.id ?? '') + '\n')
}
