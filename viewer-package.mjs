import { createHash } from 'node:crypto'
import { releaseVersion } from './version.mjs'

function checkVersion({ versionName, versionCode, preview }, development) {
  const fields = /^([^+]+)\+(\d{8})\.([1-9]\d*)$/.exec(versionName)
  if (!fields || !Number.isInteger(versionCode) || versionCode < 1 || versionCode > 2100000000) {
    throw new Error('Viewer 版本或构建号无效')
  }
  const [, version, day, sequence] = fields
  const date = day.replace(/^(\d{4})(\d\d)(\d\d)$/, '$1-$2-$3')
  if (!Number.isFinite(Date.parse(date)) || new Date(date).toISOString().slice(0, 10) !== date ||
      Number(sequence) > versionCode || preview !== version.includes('-preview.')) {
    throw new Error('Viewer 日期、日序号或预览标记无效')
  }
  if (!development) releaseVersion('v' + version)
  else if (!/^dev(?:-[0-9a-f]{7}(?:-dirty)?)?$/.test(version)) throw new Error('Viewer 开发版本无效')
  return { day, sequence: Number(sequence) }
}

export function viewerVersion(version, date, source, previous) {
  const preview = version.includes('-preview.')
  const development = version.startsWith('dev')
  const last = previous && checkVersion(previous, development)
  if (last?.day > date) throw new Error('Viewer 打包日期早于上个版本')
  if (previous && previous.sourceSha256 === source && (!previous.preview || preview)) return previous
  const sequence = last?.day === date ? last.sequence + 1 : 1
  const next = { versionName: `${version}+${date}.${sequence}`, versionCode: (previous?.versionCode ?? 0) + 1, preview }
  checkVersion(next, development)
  return next
}

export const applicationId = 'com.ulleo.ucm.viewer'
export const protocol = { connectionMin: 1, connectionMax: 1, readingMin: 1, readingMax: 1 }
export const digest = bytes => createHash('sha256').update(bytes).digest('hex')
const hex = /^[0-9a-f]{64}$/

export function verifyViewer(bytes, info, certificate, development = false) {
  checkVersion(info, development)
  if (info.applicationId !== applicationId || !hex.test(info.sourceSha256) || !info.notes?.trim() ||
      Object.entries(protocol).some(([key, value]) => info[key] !== value)) throw new Error('Viewer 清单无效')
  if (!hex.test(certificate) || certificate !== info.certificateSha256) throw new Error('Viewer 签名证书不符')
  if (!bytes.length || bytes.length > 256 * 1024 * 1024 || bytes.length !== info.size) throw new Error('Viewer APK 长度不符')
  if (digest(bytes) !== info.sha256) throw new Error('Viewer APK 摘要不符')
}

export function certificates(output) {
  return new Set(Array.from(output.matchAll(/^.*Signer[^\n]*?certificate SHA-256 digest: ([a-f0-9]{64})\r?$/gmi), m => m[1].toLowerCase()))
}

export function verifyAndroid(info, signature, badging, development) {
  const signers = certificates(signature)
  if (signers.size !== 1 || !signers.has(info.certificateSha256)) throw new Error('Viewer APK 签名不符')
  if (!development && (/^application-debuggable\s*$/m.test(badging) || /CN=Android Debug/i.test(signature))) {
    throw new Error('Viewer 调试包不能用于发布')
  }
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
