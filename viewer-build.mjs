import { execFileSync, spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { appendFileSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { homedir, tmpdir } from 'node:os'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { resolveVersion } from './version.mjs'
import { digest, protocol, applicationId, publishedViewer, verifyAndroid, verifyManifest, verifyReleaseVersion, verifyViewer, viewerChecksum, viewerPayload, viewerVersion } from './viewer-package.mjs'

const dir = 'build/viewer'
const apkName = 'ucm-viewer.apk'
const manifestName = 'ucm-viewer.json'
const apkFile = join(dir, apkName)
const manifestFile = join(dir, manifestName)
const sdk = process.env.ANDROID_HOME || process.env.ANDROID_SDK_ROOT
const tools = join(sdk ?? '', 'build-tools', '37.0.0')
const windows = process.platform === 'win32'
export const notes = [
  '电脑核对 EhViewer 同步清单时，可查看手机按需发送的已选漫画缩略图。小图仅在内存中临时显示，读好的图可先显示。',
  '手机同步预览按 EhViewer 下载时间从新到旧排列，能读到下载日期时会显示在 GID 下方。',
  '手机可在局域网按 GID 预览和选择 EhViewer 下载。电脑确认后先接收整份导出库（含未勾选记录），再逐本接收，也可只更新导出库。',
  '同步期间可继续阅读，在通知中暂停或继续。重开后从书架找回进度，已接收的书无需重传。',
  '手机和电视设置新增「版本更新」分区，下载和安装按钮放在分条显示的更新说明上方。',
  '电视详情页以封面作为半透明背景。首次阅读后返回详情，有进度可续读时会选中「继续阅读」。',
  '手机和电视可从设置或连接电脑页打开「关于」，查看版本、操作手册和项目链接。',
  '书架右上角可选每行漫画数量，封面显示章数和阅读进度，读完标记随封面大小调整。',
  '手机选章可定位续读章。',
  '电视用左右键切换章节和作品资料，每章只占一个焦点，按确认从章首读，长按确认看详情。',
  '手机和电视会跨章预加载，可以连续滚动和回看。',
  '跨章时沿用第一本或最后一次手选的阅读模式。',
  '手选只记在当前册，选「自动识别」可清除该册偏好。',
  '上下连读时电视长按上下键匀速滚动，松手即停。',
  '手机开启音量键翻页后可选择长按平滑滚动。',
  '手机默认在滑动、缩放和长按音量键平滑滚动时请求高刷，可在阅读设置里改为跟随系统。',
  '两端可在阅读设置中调整背景、时间、页码、进度条和预加载数量。',
  '手机和电视直接跳页时保留当前画面，等新图就绪再切换。',
  '手机点按工具栏、跳页和换章后可继续操作，点栏外收起。',
  '全面屏侧滑一次即可返回，在阅读设置中侧滑只关闭设置。',
  '手机竖屏在进度条下方换章，横屏和电视在左侧换章。',
  '电视按确认选页，按下优先选择下一章，菜单键直达设置。',
  '坏页可原地重试或直接翻页。',
  '配合新版 UCM 可播放 APNG，动图无法播放时会尝试显示首帧。',
].map(item => '• ' + item).join('\n')
const development = process.env.UCM_RELEASE_TAG === undefined

export function sourceDigest() {
  // 指纹只包括安装包的输入，忽略测试、文档、构建缓存和本机 SDK 配置。
  const files = ['settings.gradle.kts', 'gradle.properties', 'app/build.gradle.kts']
  for (const file of readdirSync('viewer/app/src/main', { recursive: true, withFileTypes: true })) {
    if (file.isFile() && file.name !== '.DS_Store') files.push(relative('viewer', join(file.parentPath, file.name)).replaceAll('\\', '/'))
  }
  const hash = createHash('sha256').update(JSON.stringify({ notes, protocol }))
  for (const file of files.sort()) hash.update(JSON.stringify([file, digest(readFileSync(join('viewer', file)))]))
  return hash.digest('hex')
}

function signer(...args) {
  return execFileSync('java', ['-jar', join(tools, 'lib', 'apksigner.jar'), ...args], { encoding: 'utf8' })
}

function releaseCertificate() {
  const certificate = process.env.UCM_VIEWER_CERT_SHA256?.replaceAll(':', '').toLowerCase()
  if (!/^[0-9a-f]{64}$/.test(certificate)) throw new Error('缺少 Viewer 发布证书指纹 UCM_VIEWER_CERT_SHA256')
  return certificate
}

function inspect(file, info, certificate = releaseCertificate()) {
  const signature = signer('verify', '--print-certs', file)
  const badging = execFileSync(join(tools, 'aapt2'), ['dump', 'badging', file], { encoding: 'utf8' })
  verifyAndroid({ ...info, certificateSha256: certificate }, signature, badging)
  return certificate
}

function readPackage(folder, expected, history = false) {
  const file = join(folder, apkName)
  const apk = readFileSync(file)
  const manifest = readFileSync(join(folder, manifestName))
  const info = verifyManifest(manifest, expected)
  verifyViewer(apk, info, inspect(file, info), { history })
  return { apk, manifest, info }
}

function previousPackage(channel) {
  releaseCertificate()
  // 只有明确确认尚未发布过 Viewer 的首版，才允许没有上一包。
  if (process.env.UCM_VIEWER_FIRST === 'true') return
  const tag = process.env['UCM_VIEWER_' + channel.toUpperCase()]
  if (tag === '') return
  if (!tag) throw new Error('缺少 Viewer 版本历史')
  const folder = join('build/previous', channel)
  const sums = readFileSync(join(folder, 'SHA256SUMS.txt'), 'utf8')
  const { info } = readPackage(folder, viewerChecksum(sums), true)
  if (viewerChecksum(sums, apkName) !== info.sha256) throw new Error('上一版 Viewer APK 校验记录不符')
  if (channel === 'stable' && info.preview) throw new Error('正式版不能提供预览 APK')
  if (tag.startsWith('android-') && tag.slice(8, tag.lastIndexOf('-')) !== info.versionName.split('+')[0]) {
    throw new Error('独立发布的 Viewer 必须有匹配的签名清单')
  }
  return info
}

// 本机试用从标准输入首行读口令，公开发布仍从签名步骤的环境读取。
export function signManifest(info, key, local) {
  const payload = viewerPayload(info)
  const newline = local?.password.at(-1) === 10 ? '' : '\n'
  const input = local ? Buffer.concat([local.password, Buffer.from(newline), payload]) : payload
  const args = ['viewer-sign.java', key]
  if (local) args.push(local.alias)
  try {
    const output = execFileSync('java', args, { input, encoding: 'utf8' })
    const [certificate, signature] = output.trim().split(/\r?\n/)
    return { ...info, certificate, signature }
  } finally {
    input.fill(0)
  }
}

function finish(file, info, key) {
  const apk = readFileSync(file)
  const certificate = inspect(file, info)
  info.certificateSha256 = certificate
  info.size = apk.length
  info.sha256 = digest(apk)
  info = signManifest(info, key)
  verifyViewer(apk, info, certificate)
  writeFileSync(apkFile, apk)
  writeFileSync(manifestFile, JSON.stringify(info, null, 2) + '\n')
}

function prepare(version) {
  if (development) return prepareTrial()
  const mode = process.env.UCM_VIEWER_MODE
  if (!['published', 'joint', 'standalone'].includes(mode)) throw new Error('缺少有效的 Viewer 发布方式')
  mkdirSync(dir, { recursive: true })
  const stable = previousPackage('stable')
  const preview = previousPackage('preview')
  if (!stable && !preview && process.env.UCM_VIEWER_FIRST !== 'true') throw new Error('缺少 Viewer 版本历史')
  if (mode === 'published') {
    const next = publishedViewer(version, stable, preview)
    console.log('复用已验证的 Viewer', next.versionName)
    const channel = next === stable ? 'stable' : 'preview'
    for (const name of [apkName, manifestName]) copyFileSync(join('build/previous', channel, name), join(dir, name))
    return
  }
  const sourceSha256 = sourceDigest()
  const day = new Date().toLocaleDateString('sv-SE', { timeZone: 'Asia/Shanghai' }).replaceAll('-', '')
  const next = viewerVersion(version, day, sourceSha256, stable, preview, { joint: mode === 'joint' })
  if (next === stable || next === preview) throw new Error('Viewer 未变，无需重复发布')
  const info = { applicationId, ...next, notes, ...protocol, sourceSha256 }
  const args = ['-p', 'viewer', ':app:assembleRelease',
    '-PviewerVersionName=' + next.versionName, '-PviewerVersionCode=' + next.versionCode]
  if (windows) execFileSync('cmd.exe', ['/d', '/c', 'gradle', ...args], { stdio: 'inherit' })
  else execFileSync('gradle', args, { stdio: 'inherit' })
  writeFileSync('build/viewer-plan.json', JSON.stringify(info))
  if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, 'sign=true\n')
}

// 发布密钥只进入独立的签名步骤，不交给 Gradle、桌面构建或发布任务。
function sign(version) {
  if (development) throw new Error('开发试用包请使用 viewer-trial.mjs')
  if (!['joint', 'standalone'].includes(process.env.UCM_VIEWER_MODE)) throw new Error('本次发布不允许签名新 APK')
  releaseCertificate()
  for (const key of ['UCM_VIEWER_KEYSTORE_BASE64', 'UCM_VIEWER_KEY_ALIAS', 'UCM_VIEWER_STORE_PASSWORD', 'UCM_VIEWER_KEY_PASSWORD']) {
    if (!process.env[key]) throw new Error('缺少 Viewer 签名配置 ' + key)
  }
  const info = JSON.parse(readFileSync('build/viewer-plan.json'))
  if (!info.versionName.startsWith(version + '+') || info.sourceSha256 !== sourceDigest()) throw new Error('Viewer 构建与本次发布不符')
  const temp = mkdtempSync(join(tmpdir(), 'ucm-sign-'))
  try {
    const key = join(temp, 'viewer.keystore')
    const signed = join(temp, apkName)
    writeFileSync(key, Buffer.from(process.env.UCM_VIEWER_KEYSTORE_BASE64, 'base64'), { mode: 0o600 })
    signer('sign', '--ks', key, '--ks-key-alias', process.env.UCM_VIEWER_KEY_ALIAS,
      '--ks-pass', 'env:UCM_VIEWER_STORE_PASSWORD', '--key-pass', 'env:UCM_VIEWER_KEY_PASSWORD',
      '--out', signed, 'viewer/app/build/outputs/apk/release/app-release-unsigned.apk')
    finish(signed, info, key)
  } finally {
    rmSync(temp, { recursive: true, force: true })
  }
}

// 开发版只封装本机正式签名的试用包。签名仍由原试用入口独占完成。
function prepareTrial() {
  if (process.platform !== 'darwin' || process.env.CI) throw new Error('仅支持在维护者的 Mac 上打包 Viewer 试用版')
  const pin = execFileSync('gh', ['variable', 'get', 'UCM_VIEWER_CERT_SHA256', '-R', 'ulleo/ucm'],
    { encoding: 'utf8' }).trim().replaceAll(':', '').toLowerCase()
  const current = join(homedir(), '.config/ucm/viewer-trial/current.json')
  const source = sourceDigest()
  function load() {
    if (!existsSync(current)) return
    const manifest = readFileSync(current)
    const info = JSON.parse(manifest)
    verifyReleaseVersion(info, pin, { trial: true })
    if (info.sourceSha256 !== source) return
    const file = join('build/viewer-trial', 'ucm-viewer-' + info.versionName + '.apk')
    if (!existsSync(file)) return
    const apk = readFileSync(file)
    verifyViewer(apk, info, pin, { trial: true })
    inspect(file, info, pin)
    return { apk, manifest, info }
  }
  let trial = load()
  if (!trial) {
    execFileSync(process.execPath, ['viewer-trial.mjs'], { stdio: 'inherit' })
    trial = load()
  }
  if (!trial || sourceDigest() !== source) throw new Error('没有与当前源码一致的 Viewer 试用包')
  mkdirSync(dir, { recursive: true })
  writeFileSync(apkFile, trial.apk)
  writeFileSync(manifestFile, trial.manifest)
  console.log('封装正式签名试用版', trial.info.versionName)
  return trial
}

export function desktopViewer() {
  const expected = process.env.UCM_VIEWER_MANIFEST_SHA256
  if (!development) {
    if (!expected) throw new Error('缺少已核验的 Viewer 清单摘要 UCM_VIEWER_MANIFEST_SHA256')
    return readPackage(dir, expected)
  }
  if (process.env.CI || process.platform !== 'darwin' || !sdk || !existsSync(join(tools, 'lib', 'apksigner.jar')) ||
      !existsSync(join(homedir(), '.config/ucm/release/ucm-viewer.p12')) || spawnSync('which', ['gradle']).status !== 0) {
    console.log('未配置本机试用签名环境，桌面开发包不含 Viewer')
    return
  }
  return prepareTrial()
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const { version } = resolveVersion(process.env.UCM_RELEASE_TAG)
  if (process.argv[2] === 'prepare') prepare(version)
  else if (process.argv[2] === 'sign') sign(version)
  else throw new Error('请指定 Viewer 构建步骤')
}
