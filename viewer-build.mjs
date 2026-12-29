import { execFileSync, spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { appendFileSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { resolveVersion } from './version.mjs'
import { certificates, digest, protocol, applicationId, verifyAndroid, verifyManifest, verifyViewer, viewerChecksum, viewerVersion } from './viewer-package.mjs'

const dir = 'build/viewer'
const apkName = 'ucm-viewer.apk'
const manifestName = 'ucm-viewer.json'
const apkFile = join(dir, apkName)
const manifestFile = join(dir, manifestName)
const sdk = process.env.ANDROID_HOME || process.env.ANDROID_SDK_ROOT
const tools = join(sdk ?? '', 'build-tools', '37.0.0')
const windows = process.platform === 'win32'
const notes = '手机和电视均可连接桌面 UCM、浏览书架、阅读已入库漫画。新版桌面与 Viewer 确定排版后即可开读，后续图片尺寸按需获取。确认换包后立即清除旧正文和预取，保留阅读位置。修复内存回收后 GIF 和动态 WebP 停播、条漫短末页已读完仍从前页续读、同屏跨多章时无法滚动、换包重开跳到下一章或跳过坏页时漏读前页末尾的问题。手机刚显示条漫时也能立即滑动，滑动或用音量键滚到底可进入下一普通章。'
const development = process.env.UCM_RELEASE_TAG === undefined

function sourceDigest() {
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

function inspect(file, info) {
  const signature = signer('verify', '--print-certs', file)
  const badging = execFileSync(join(tools, 'aapt2'), ['dump', 'badging', file], { encoding: 'utf8' })
  const certificate = development ? certificates(signature).values().next().value : releaseCertificate()
  verifyAndroid({ ...info, certificateSha256: certificate }, signature, badging, development)
  return certificate
}

function readPackage(folder, expected) {
  const file = join(folder, apkName)
  const apk = readFileSync(file)
  const manifest = readFileSync(join(folder, manifestName))
  const info = verifyManifest(manifest, expected)
  verifyViewer(apk, info, inspect(file, info), development)
  return { apk, manifest, info }
}

function previousPackage() {
  if (development) {
    if (!existsSync(manifestFile) || !existsSync(apkFile)) return
    const manifest = readFileSync(manifestFile)
    if (JSON.parse(manifest).versionName.startsWith('dev')) return readPackage(dir, digest(manifest)).info
    return
  }
  releaseCertificate()
  // 只有明确确认尚未发布过 Viewer 的首版，才允许没有上一包。
  if (process.env.UCM_VIEWER_FIRST === 'true') return
  const sums = readFileSync('build/previous/SHA256SUMS.txt', 'utf8')
  const { info } = readPackage('build/previous', viewerChecksum(sums))
  if (viewerChecksum(sums, apkName) !== info.sha256) throw new Error('上一版 Viewer APK 校验记录不符')
  return info
}

function finish(file, info) {
  const apk = readFileSync(file)
  const certificate = inspect(file, info)
  info.certificateSha256 = certificate
  info.size = apk.length
  info.sha256 = digest(apk)
  verifyViewer(apk, info, certificate, development)
  writeFileSync(apkFile, apk)
  writeFileSync(manifestFile, JSON.stringify(info, null, 2) + '\n')
}

function prepare(version) {
  mkdirSync(dir, { recursive: true })
  const previous = previousPackage()
  const sourceSha256 = sourceDigest()
  const day = new Date().toLocaleDateString('sv-SE', { timeZone: 'Asia/Shanghai' }).replaceAll('-', '')
  const next = viewerVersion(version, day, sourceSha256, previous)
  if (next === previous) {
    console.log('复用已验证的 Viewer', next.versionName)
    if (!development) {
      for (const name of [apkName, manifestName]) copyFileSync(join('build/previous', name), join(dir, name))
    }
    return
  }
  const info = { applicationId, ...next, notes, ...protocol, sourceSha256 }
  const args = ['-p', 'viewer', development ? ':app:assembleDebug' : ':app:assembleRelease',
    '-PviewerVersionName=' + next.versionName, '-PviewerVersionCode=' + next.versionCode]
  if (windows) execFileSync('cmd.exe', ['/d', '/c', 'gradle', ...args], { stdio: 'inherit' })
  else execFileSync('gradle', args, { stdio: 'inherit' })
  if (development) {
    finish('viewer/app/build/outputs/apk/debug/app-debug.apk', info)
  } else {
    writeFileSync('build/viewer-plan.json', JSON.stringify(info))
    if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, 'sign=true\n')
  }
}

// 发布密钥只进入独立的签名步骤，不交给 Gradle、桌面构建或发布任务。
function sign(version) {
  if (development) throw new Error('开发版不使用发布签名')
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
    finish(signed, info)
  } finally {
    rmSync(temp, { recursive: true, force: true })
  }
}

export function desktopViewer(version) {
  const expected = process.env.UCM_VIEWER_MANIFEST_SHA256
  if (expected !== undefined || !development) {
    if (!expected) throw new Error('缺少已核验的 Viewer 清单摘要 UCM_VIEWER_MANIFEST_SHA256')
    return readPackage(dir, expected)
  }
  if (!sdk || !existsSync(join(tools, 'lib', 'apksigner.jar')) ||
      spawnSync(windows ? 'where.exe' : 'which', ['gradle']).status !== 0) {
    console.log('未配置 Android SDK 或 Gradle，本地开发包不含 Viewer')
    return
  }
  prepare(version)
  return readPackage(dir, digest(readFileSync(manifestFile)))
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const { version } = resolveVersion(process.env.UCM_RELEASE_TAG)
  if (process.argv[2] === 'prepare') prepare(version)
  else if (process.argv[2] === 'sign') sign(version)
  else throw new Error('请指定 Viewer 构建步骤')
}
