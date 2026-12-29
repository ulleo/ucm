import { spawnSync } from 'node:child_process'
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { viewerVersion, verifyViewer, verifyAndroid, verifyManifest, verifyEmbedded, viewerChecksum } from './viewer-package.mjs'

const preview = { versionName: '0.2.0-preview.1+20261228.1', versionCode: 1, preview: true }
test('Viewer 初次发布显示完整 UCM 版本和打包日期，当天序号和独立构建号从 1 起', () => {
  assert.deepEqual(viewerVersion('0.2.0-preview.1', '20261228'), preview)
})

test('只有桌面更新时复用原 APK，保留版本、签名和日期', () => {
  const previous = { ...preview, sourceSha256: 'same', sha256: 'signed' }
  assert.deepEqual(viewerVersion('0.2.0-preview.2', '20261229', 'same', previous), previous)
})

test('同日预览包转正式必须重签，日序号不随桌面版本重置', () => {
  assert.deepEqual(viewerVersion('0.2.0', '20261228', 'same', { ...preview, sourceSha256: 'same' }),
    { versionName: '0.2.0+20261228.2', versionCode: 2, preview: false })
})

test('次日从正式版发新版预览包，日序号归一，构建号继续递增', () => {
  const previous = { versionName: '0.2.0+20261228.3', versionCode: 42, preview: false, sourceSha256: 'old' }
  assert.deepEqual(viewerVersion('0.2.1-preview.1', '20261229', 'new', previous),
    { versionName: '0.2.1-preview.1+20261229.1', versionCode: 43, preview: true })
})

test('拒绝日期倒退、非法日期、预览标记不符或构建号溢出，不能从头计数', () => {
  for (const previous of [
    { ...preview, versionName: '0.2.0-preview.1+20261230.1' },
    { ...preview, versionName: '0.2.0-preview.1+20261131.1' },
    { ...preview, versionName: '0.2.0-preview.1+20261228.0' },
    { ...preview, preview: false },
    { ...preview, versionCode: 2100000000 },
  ]) assert.throws(() => viewerVersion('0.2.0', '20261229', 'new', previous), /Viewer/)
})

const signer = 'a'.repeat(64)
const info = {
  ...preview, applicationId: 'com.ulleo.ucm.viewer', notes: '手机和电视', size: 3,
  sha256: 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad',
  certificateSha256: signer, sourceSha256: 'b'.repeat(64),
  connectionMin: 1, connectionMax: 1, readingMin: 1, readingMax: 1,
}

test('APK 与已核验的构建清单和发布证书一致方可封装，等长篡改也会拒绝', () => {
  const bytes = Buffer.from('abc')
  const check = (apk, manifest = info, certificate = signer) => verifyViewer(apk, manifest, certificate)
  check(bytes)
  assert.throws(() => check(Buffer.from('abd')), /摘要/)
  assert.throws(() => check(bytes, { ...info, size: 2 }), /长度/)
  assert.throws(() => check(bytes, { ...info, applicationId: 'com.ulleo.other' }), /清单/)
  assert.throws(() => check(bytes, info, ''), /证书/)
  assert.throws(() => check(bytes, info, 'b'.repeat(64)), /证书/)
})

test('核验 Android SDK 查出的签名人、应用标识、版本和调试标记，拒绝错误签名或调试包冒充发布包', () => {
  const signature = 'V2 Signer: certificate SHA-256 digest: ' + signer
  const badging = "package: name='com.ulleo.ucm.viewer' versionCode='1' versionName='0.2.0-preview.1+20261228.1'"
  const check = (certs, manifest = badging) => verifyAndroid(info, certs, manifest, false)
  check(signature)
  assert.throws(() => check(''), /签名/)
  assert.throws(() => check('Signer #1 certificate SHA-256 digest: ' + 'f'.repeat(64)), /签名/)
  assert.throws(() => check(signature + '\nV2 Signer: certificate SHA-256 digest: ' + 'b'.repeat(64)), /签名/)
  assert.throws(() => check(signature, badging + '\napplication-debuggable'), /调试/)
  assert.throws(() => check(signature, badging.replace('viewer', 'other')), /标识/)
  assert.throws(() => check(signature, badging.replace("Code='1'", "Code='2'")), /版本/)
  assert.throws(() => check(signature, badging.replace('preview.1', 'preview.2')), /版本/)
})

test('发布封装不接受缺少上游清单摘要的本地包或下载后被修改的清单', () => {
  const manifest = Buffer.from(JSON.stringify(info))
  assert.throws(() => verifyManifest(manifest, ''), /清单摘要/)
  assert.throws(() => verifyManifest(manifest, info.sha256), /清单摘要/)
})

test('封装后必须能在每个桌面程序中找到逐字节一致的 APK 和更新清单', () => {
  const apk = Buffer.from('apk-contents')
  const manifest = Buffer.from('{"versionCode":1}')
  const check = exe => verifyEmbedded(exe, { apk, manifest })
  check(Buffer.concat([Buffer.from('exe'), manifest, apk]))
  assert.throws(() => check(apk), /嵌入/)
  assert.throws(() => check(manifest), /嵌入/)
})

test('只读取同版校验清单中唯一的 Viewer 记录，缺失或重复时停止复用', () => {
  const sums = info.sha256 + '  ucm-viewer.json\n'
  assert.equal(viewerChecksum('ignored  ucm-viewer.apk\n' + sums), info.sha256)
  assert.throws(() => viewerChecksum(''), /校验/)
  assert.throws(() => viewerChecksum(sums + sums), /校验/)
})

test('打包入口在没有上游校验时拒绝发布并允许开发版独立构建', () => {
  const run = extra => {
    const env = { ...process.env }
    for (const key of Object.keys(env)) {
      if (key.startsWith('UCM_VIEWER_') || ['ANDROID_HOME', 'ANDROID_SDK_ROOT', 'UCM_RELEASE_TAG'].includes(key)) delete env[key]
    }
    return spawnSync(process.execPath, ['--input-type=module', '-e',
      "import { desktopViewer } from './viewer-build.mjs'; desktopViewer(process.env.UCM_RELEASE_TAG?.slice(1) ?? 'dev')"],
      { cwd: import.meta.dirname, env: { ...env, ...extra }, encoding: 'utf8' })
  }
  assert.equal(run({}).status, 0)
  const release = run({ UCM_RELEASE_TAG: 'v0.2.0' })
  assert.notEqual(release.status, 0)
  assert.match(release.stderr, /UCM_VIEWER_MANIFEST_SHA256/)
})
