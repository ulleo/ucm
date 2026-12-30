import { createHash, verify, X509Certificate } from 'node:crypto'
import { releaseVersion } from './version.mjs'

function checkVersion({ versionName, versionCode, preview }, trial = false) {
  const fields = /^([^+]+)\+(\d{8})\.([1-9]\d*)$/.exec(versionName)
  if (!fields || !Number.isInteger(versionCode) || versionCode < 1 || versionCode > 2100000000) {
    throw new Error('Viewer 版本或构建号无效')
  }
  const [, version, day, sequence] = fields
  const date = day.replace(/^(\d{4})(\d\d)(\d\d)$/, '$1-$2-$3')
  if (!Number.isFinite(Date.parse(date)) || new Date(date).toISOString().slice(0, 10) !== date ||
      Number(sequence) > (trial ? 2100000000 : versionCode) || preview !== version.includes('-preview.')) {
    throw new Error('Viewer 日期、日序号或预览标记无效')
  }
  if (trial) {
    if (preview || versionCode % 1000 === 0 || !version.endsWith('-dev')) throw new Error('Viewer 试用版本无效')
    releaseVersion('v' + version.slice(0, -4))
  } else releaseVersion('v' + version)
  return { day, sequence: Number(sequence) }
}

// 旧版构建号 1、2 仍可复用。此后公开新包占用整千号，两次发布之间的号码留给本机试用。
export function nextReleaseCode(previous) {
  const next = (Math.floor(previous / 1000) + 1) * 1000
  if (next > 2100000000) throw new Error('Viewer 构建号已用尽')
  return next
}

function newestViewer(stable, prerelease) {
  return !stable || prerelease?.versionCode > stable.versionCode ? prerelease : stable
}

// 桌面单发只看已发布的签名包，不能将当前分支尚未发布的 Android 改动带出去。
export function publishedViewer(version, stable, prerelease) {
  releaseVersion('v' + version)
  const preview = version.includes('-preview.')
  const latest = preview ? newestViewer(stable, prerelease) : stable
  if (!latest || (!preview && latest.preview) || !currentProtocol(latest)) {
    throw new Error('缺少兼容的已发布 Viewer，请先独立发布或使用 with-viewer 联合发布')
  }
  return latest
}

// 两个渠道共用构建号。独立发布时用源码指纹拒绝重复发布。
export function viewerVersion(version, date, source, stable, prerelease, { joint = false } = {}) {
  const preview = version.includes('-preview.')
  releaseVersion('v' + version)
  const previous = newestViewer(stable, prerelease)
  const last = previous && checkVersion(previous)
  if (last?.day > date) throw new Error('Viewer 打包日期早于上个版本')
  const reusable = preview ? previous : stable
  if (!joint && reusable && reusable.sourceSha256 === source && (!reusable.preview || preview) && currentProtocol(reusable)) return reusable
  const sequence = last?.day === date ? last.sequence + 1 : 1
  const versionCode = previous ? nextReleaseCode(previous.versionCode) : 1
  const next = { versionName: `${version}+${date}.${sequence}`, versionCode, preview }
  checkVersion(next)
  return next
}

export const applicationId = 'com.ulleo.ucm.viewer'
export const protocol = { connectionMin: 1, connectionMax: 1, readingMin: 1, readingMax: 1 }
export const digest = bytes => createHash('sha256').update(bytes).digest('hex')
const hex = /^[0-9a-f]{64}$/

// 与桌面核验共用的签名原文。固定字段不含换行，允许自由文本的更新说明放在最后。
export function viewerPayload(info) {
  return Buffer.from(['ucm-viewer-v1', info.applicationId, info.versionName, info.versionCode, info.preview,
    info.size, info.sha256, info.certificateSha256, info.sourceSha256, info.connectionMin, info.connectionMax,
    info.readingMin, info.readingMax, info.notes].join('\n'))
}

function currentProtocol(info) {
  return Object.entries(protocol).every(([key, value]) => info[key] === value)
}

function validRange(min, max) {
  return Number.isSafeInteger(min) && Number.isSafeInteger(max) && min >= 1 && max >= min
}

function verifySignature(info) {
  if (!info.certificate || !info.signature) throw new Error('缺少 Viewer 清单签名')
  const certificate = Buffer.from(info.certificate, 'base64')
  const signature = Buffer.from(info.signature, 'base64')
  if (certificate.toString('base64') !== info.certificate || signature.toString('base64') !== info.signature ||
      digest(certificate) !== info.certificateSha256 ||
      !verify('sha256', viewerPayload(info), new X509Certificate(certificate).publicKey, signature)) {
    throw new Error('Viewer 更新清单签名不符')
  }
}

// 本地试用包只需核对已发布的版本和证书，不下载整份 APK。
export function verifyReleaseVersion(info, pin, { trial = false } = {}) {
  if (info?.applicationId !== applicationId || !hex.test(pin) || info.certificateSha256 !== pin) {
    throw new Error('Viewer 发布包标识或证书不符')
  }
  const version = checkVersion(info, trial)
  verifySignature(info)
  return version
}

export function verifyViewer(bytes, info, certificate, { history = false, trial = false } = {}) {
  checkVersion(info, trial)
  if (info.applicationId !== applicationId || !hex.test(info.sourceSha256) || !info.notes?.trim() ||
      !validRange(info.connectionMin, info.connectionMax) || !validRange(info.readingMin, info.readingMax) ||
      (!history && !currentProtocol(info))) throw new Error('Viewer 清单无效')
  if (!hex.test(certificate) || certificate !== info.certificateSha256) throw new Error('Viewer 签名证书不符')
  if (!bytes.length || bytes.length > 256 * 1024 * 1024 || bytes.length !== info.size) throw new Error('Viewer APK 长度不符')
  if (digest(bytes) !== info.sha256) throw new Error('Viewer APK 摘要不符')
  verifySignature(info)
}

export function certificates(output) {
  return new Set(Array.from(output.matchAll(/^.*Signer[^\n]*?certificate SHA-256 digest: ([a-f0-9]{64})\r?$/gmi), m => m[1].toLowerCase()))
}

export function verifyAndroid(info, signature, badging) {
  const signers = certificates(signature)
  if (signers.size !== 1 || !signers.has(info.certificateSha256)) throw new Error('Viewer APK 签名不符')
  if (/CN=Android Debug/i.test(signature)) {
    throw new Error('Viewer 调试包不能用于发布')
  }
  verifyAndroidPackage(info, badging)
}

export function verifyAndroidPackage(info, badging) {
  if (/^application-debuggable\s*$/m.test(badging)) throw new Error('Viewer 调试包不能用于发布')
  const fields = /^package: name='([^']*)' versionCode='(\d+)' versionName='([^']*)'/m.exec(badging)
  if (fields?.[1] !== applicationId) throw new Error('Viewer APK 应用标识不符')
  if (Number(fields[2]) !== info.versionCode || fields[3] !== info.versionName) throw new Error('Viewer APK 版本不符')
}

export function verifyManifest(bytes, sha256) {
  if (digest(bytes) !== sha256) throw new Error('Viewer 清单摘要不符')
  return JSON.parse(bytes)
}

export function verifyEmbedded(executable, { apk, manifest }) {
  if (!executable.includes(apk) || !executable.includes(manifest)) throw new Error('未正确嵌入 Viewer APK 和更新清单')
}

export function viewerChecksum(sums, filename = 'ucm-viewer.json') {
  const matches = sums.split(/\r?\n/).filter(line => line.slice(64) === '  ' + filename)
  if (matches.length !== 1 || !hex.test(matches[0].slice(0, 64))) throw new Error(filename + ' 校验记录缺失或重复')
  return matches[0].slice(0, 64)
}
