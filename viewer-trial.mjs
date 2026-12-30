// 仅在维护者的 Mac 上显式运行。内部 Debug 和公开发布均不调用此入口。
import { execFileSync } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { closeSync, constants, copyFileSync, lstatSync, mkdirSync, mkdtempSync, openSync, readdirSync, readFileSync, renameSync, rmdirSync, rmSync, writeFileSync } from 'node:fs'
import { homedir, tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { applicationId, digest, nextReleaseCode, protocol, verifyAndroid, verifyAndroidPackage, verifyReleaseVersion, verifyViewer } from './viewer-package.mjs'
import { notes, signManifest, sourceDigest } from './viewer-build.mjs'
import { parseTag } from './viewer-release.mjs'

const repo = 'ulleo/ucm'
const output = 'build/viewer-trial'
const alias = 'ucm-viewer'

export function trialVersion(history, pin, date, sequence, previous) {
  if (!history.length) throw new Error('未取得已发布的 Viewer 版本')
  for (const info of history) verifyReleaseVersion(info, pin)
  const latest = history.reduce((a, b) => a.versionCode > b.versionCode ? a : b)
  if (previous !== undefined) {
    const last = verifyReleaseVersion(previous, pin, { trial: true })
    if (last.day > date) throw new Error('Viewer 试用日期早于上个版本')
    if (last.day === date) sequence = Math.max(sequence, last.sequence + 1)
  }
  const versionCode = Math.max(latest.versionCode, previous?.versionCode ?? 0) + 1
  if (versionCode >= nextReleaseCode(latest.versionCode)) throw new Error('Viewer 试用构建号已用尽，请先发布新版')
  if (!Number.isSafeInteger(sequence) || sequence < 1 || sequence > 2100000000) throw new Error('Viewer 试用日序号无效')
  const version = latest.versionName.split('+')[0].split('-')[0]
  return { versionName: version + '-dev+' + date + '.' + sequence, versionCode }
}

export function trialHistory(releases, readManifest) {
  const channels = new Map()
  for (const release of releases) {
    let item
    try { item = parseTag(release.tag_name) } catch { continue }
    if (channels.has(item.preview)) continue
    if (item.preview !== release.prerelease) throw new Error('发布渠道与标签不一致 ' + item.tag)
    const info = readManifest(item.tag)
    if ((!item.preview && info.preview) ||
        (item.standalone && !info.versionName.startsWith(item.desktop.slice(1) + '+'))) {
      throw new Error('Viewer 清单与发布渠道不符 ' + item.tag)
    }
    channels.set(item.preview, info)
  }
  return [...channels.values()]
}

function published() {
  const gh = (...args) => execFileSync('gh', args, { encoding: 'utf8' }).trim()
  const pin = gh('variable', 'get', 'UCM_VIEWER_CERT_SHA256', '-R', repo).replaceAll(':', '').toLowerCase()
  const rows = gh('api', 'repos/' + repo + '/releases', '--paginate', '--jq',
    '.[] | select(.draft == false and any(.assets[]; .name == "ucm-viewer.json" or .name == "ucm-viewer.apk")) | {published_at,id,tag_name,prerelease} | @json')
  const releases = rows.split('\n').filter(Boolean).map(row => JSON.parse(row))
    .sort((a, b) => b.published_at.localeCompare(a.published_at) || b.id - a.id)
  const history = trialHistory(releases, tag =>
    JSON.parse(gh('release', 'download', tag, '-R', repo, '-p', 'ucm-viewer.json', '-O', '-')))
  return { history, pin }
}

function assemble(info, tools) {
  execFileSync('gradle', ['-p', 'viewer', ':app:assembleRelease', '-PviewerVersionName=' + info.versionName,
    '-PviewerVersionCode=' + info.versionCode], { stdio: 'inherit' })

  const unsigned = 'viewer/app/build/outputs/apk/release/app-release-unsigned.apk'
  const badging = file => execFileSync(join(tools, 'aapt2'), ['dump', 'badging', file], { encoding: 'utf8' })
  const temp = mkdtempSync(join(tmpdir(), 'ucm-trial-'))
  try {
    const file = join(temp, 'unsigned.apk')
    const signed = join(temp, 'signed.apk')
    copyFileSync(unsigned, file)
    verifyAndroidPackage(info, badging(file))
    if (info.sourceSha256 !== sourceDigest()) throw new Error('Viewer 在试用构建期间发生变化')
    const key = join(homedir(), '.config/ucm/release/ucm-viewer.p12')
    const jar = join(tools, 'lib/apksigner.jar')
    // 钥匙串口令只通过标准输入送入签名工具，不传给 Gradle、命令行参数或环境变量。
    const password = execFileSync('/usr/bin/security', ['find-generic-password', '-s', 'com.ulleo.ucm.viewer.release', '-a', alias, '-w'])
    try {
      const cert = execFileSync('keytool', ['-exportcert', '-keystore', key, '-alias', alias], { input: password, stdio: ['pipe', 'pipe', 'ignore'] })
      if (digest(cert) !== info.certificateSha256) throw new Error('本地发布证书与 GitHub 配置不符')
      execFileSync('java', ['-jar', jar, 'sign', '--ks', key, '--ks-key-alias', alias, '--ks-pass', 'stdin',
        '--out', signed, file], { input: password })
      const signature = execFileSync('java', ['-jar', jar, 'verify', '--print-certs', signed], { encoding: 'utf8' })
      verifyAndroid(info, signature, badging(signed), false)
      const apk = readFileSync(signed)
      const manifest = signManifest({ ...info, size: apk.length, sha256: digest(apk) }, key, { password, alias })
      return { apk, manifest }
    } finally {
      password.fill(0)
    }
  } finally {
    rmSync(temp, { recursive: true, force: true })
  }
}

// 逐层进入真实目录，所有写入都相对当前目录完成。拒绝符号链接及构建期间被替换的目录。
function sameFile(a, b) {
  return a.dev === b.dev && a.ino === b.ino
}

function inFolder(root, path, action, create = false) {
  const cwd = process.cwd()
  try {
    for (const part of [root, ...path.split('/')]) {
      if (create && part !== root && !lstatSync(part, { throwIfNoEntry: false })) mkdirSync(part, { mode: 0o700 })
      const before = lstatSync(part)
      if (!before.isDirectory()) throw new Error('试用包目录不能是链接或文件')
      process.chdir(part)
      if (!sameFile(before, lstatSync('.'))) throw new Error('试用包目录已被替换')
    }
    return action()
  } finally {
    process.chdir(cwd)
  }
}

function currentTrial() {
  const current = lstatSync('current.json', { throwIfNoEntry: false })
  if (!current) return
  if (!current.isFile() || current.nlink !== 1 || current.size > 128 * 1024) throw new Error('本机试用清单文件无效')
  const fd = openSync('current.json', constants.O_RDONLY | constants.O_NOFOLLOW)
  try {
    return readFileSync(fd, 'utf8')
  } finally {
    closeSync(fd)
  }
}

export function deliverTrial({ home, project, history, pin, date }, build) {
  const store = (action, create) => inFolder(home, '.config/ucm/viewer-trial', action, create)
  const lock = store(() => {
    mkdirSync('.building', { mode: 0o700 })
    return lstatSync('.building')
  }, true)
  const locked = action => store(() => {
    if (!sameFile(lock, lstatSync('.building'))) throw new Error('试用包目录已被替换')
    return action()
  })
  const exclusive = { flag: 'wx', mode: 0o600, flush: true }
  try {
    const current = locked(currentTrial)
    const folder = inFolder(project, output, () => ({ stat: lstatSync('.'), files: readdirSync('.') }), true)
    const numbers = folder.files
      .map(name => /-dev\+(\d{8})\.([1-9]\d*)\.apk$/.exec(name))
      .filter(m => m?.[1] === date).map(m => Number(m[2]))
    const previous = current === undefined ? undefined : JSON.parse(current)
    const version = trialVersion(history, pin, date, Math.max(0, ...numbers) + 1, previous)
    const { apk, manifest } = build(version)
    verifyViewer(apk, manifest, pin, { trial: true })
    if (manifest.versionName !== version.versionName || manifest.versionCode !== version.versionCode) throw new Error('试用版本不符')
    const name = 'ucm-viewer-' + version.versionName + '.apk'
    inFolder(project, output, () => {
      if (!sameFile(folder.stat, lstatSync('.'))) throw new Error('试用输出目录已被替换')
      writeFileSync(name, apk, exclusive)
    })
    // 先独占写入新包。只在新包完整落盘后切换清单，旧包仍可供尚未读完的 UCM 访问。
    locked(() => {
      const temp = randomUUID() + '.tmp'
      writeFileSync(manifest.sha256 + '.apk', apk, exclusive)
      writeFileSync(temp, JSON.stringify(manifest, null, 2) + '\n', exclusive)
      if (currentTrial() !== current) throw new Error('本机试用清单已变更')
      renameSync(temp, 'current.json')
    })
    return join(output, name)
  } finally {
    locked(() => rmdirSync('.building'))
  }
}

function buildTrial() {
  if (process.platform !== 'darwin' || process.env.CI || process.env.UCM_RELEASE_TAG !== undefined) {
    throw new Error('仅支持在本机 macOS 单独构建试用 APK')
  }
  if (process.cwd() !== import.meta.dirname) throw new Error('请在试用包脚本所在的项目根目录运行')
  const sdk = process.env.ANDROID_HOME || process.env.ANDROID_SDK_ROOT
  if (!sdk) throw new Error('请设置 ANDROID_HOME')
  const { history, pin } = published()
  const date = new Date().toLocaleDateString('sv-SE', { timeZone: 'Asia/Shanghai' }).replaceAll('-', '')
  const dest = deliverTrial({ home: homedir(), project: process.cwd(), history, pin, date }, version => assemble({
    applicationId, ...version, preview: false, notes: '本机试用版\n' + notes, ...protocol,
    sourceSha256: sourceDigest(), certificateSha256: pin,
  }, join(sdk, 'build-tools', '37.0.0')))
  console.log('已投放正式签名试用包', dest)
}

if (process.argv[1] === fileURLToPath(import.meta.url)) buildTrial()
