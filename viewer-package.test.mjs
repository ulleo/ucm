import { execFileSync, spawnSync } from 'node:child_process'
import assert from 'node:assert/strict'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { digest, protocol, viewerVersion, verifyViewer, verifyAndroid, verifyManifest, verifyEmbedded, viewerChecksum, viewerPayload } from './viewer-package.mjs'
import { releasePlan } from './viewer-release.mjs'

const history = [
  'unrelated-tag', 'android-0.2.0-preview.1-2', 'android-0.1.0-4', 'v0.2.0-preview.1', 'v0.1.0', 'v0.0.9',
].map(tag_name => ({ tag_name, prerelease: tag_name.includes('-preview.') }))

test('四次旧桌面预览不含 Viewer，首发、独立更新和下次桌面复用连续衔接', () => {
  const releases = [4, 3, 2, 1].map(n => ({ tag_name: 'v0.1.0-preview.' + n, prerelease: true }))
  const plan = tag => releasePlan(tag, releases, version => version === 'v0.1.0')
  assert.throws(() => plan('android-0.1.0-1'), /同渠道/)
  assert.throws(() => plan('android-0.1.0-preview.4-1'), /同渠道/)
  const first = plan('v0.1.0')
  assert.equal(first.stable, '')
  assert.equal(first.preview, '')
  const one = { ...viewerVersion(first.desktop.slice(1), '20261230', 'a'), sourceSha256: 'a' }
  assert.equal(one.versionCode, 1)
  releases.unshift({ tag_name: 'v0.1.0', prerelease: false })
  const update = plan('android-0.1.0-1')
  assert.equal(update.stable, 'v0.1.0')
  assert.equal(update.preview, '')
  const two = { ...protocol, ...viewerVersion(update.desktop.slice(1), '20261230', 'b', one), sourceSha256: 'b' }
  assert.equal(two.versionCode, 2)
  assert.equal(two.versionName, '0.1.0+20261230.2')
  releases.unshift({ tag_name: 'android-0.1.0-1', prerelease: false })
  const desktop = plan('v0.1.1')
  assert.equal(desktop.stable, 'android-0.1.0-1')
  assert.equal(desktop.previousDesktop, 'v0.1.0')
  assert.equal(viewerVersion(desktop.desktop.slice(1), '20261231', 'b', two), two)
})

test('Android 发布只借同渠道当前桌面版本，两个渠道分别保留最新 Viewer，不混入桌面版历史', () => {
  const stable = releasePlan('android-0.1.0-5', history, () => true)
  assert.equal(stable.desktop, 'v0.1.0')
  assert.equal(stable.stable, 'android-0.1.0-4')
  assert.equal(stable.preview, 'android-0.2.0-preview.1-2')
  const preview = releasePlan('android-0.2.0-preview.1-3', history, () => true)
  assert.equal(preview.desktop, 'v0.2.0-preview.1')
  const desktop = releasePlan('v0.2.0', history, () => true)
  assert.equal(desktop.previousDesktop, 'v0.1.0')
  assert.equal(desktop.stable, stable.stable)
  assert.equal(desktop.standalone, false)
  const old = releasePlan('v0.2.0', history.slice(3), tag => tag === 'v0.1.0')
  assert.equal(old.preview, '')
  assert.equal(old.stable, 'v0.1.0')
})

test('拒绝旧前缀、错误渠道、重复发布和非法标签', () => {
  for (const tag of ['android-0.0.9-5', 'android-0.2.0-1', 'android-0.1.0-4', 'android-0.1.0-0',
    'android-0.1.0-01', 'android-0.1.0', 'viewer-0.1.0-1', 'v0.1.0']) {
    assert.throws(() => releasePlan(tag, history, () => true), /标签/, tag)
  }
  assert.throws(() => releasePlan('v0.2.0', [{ tag_name: 'android-0.1.0-1', prerelease: true }], () => true), /渠道/)
})

const preview = { versionName: '0.2.0-preview.1+20261228.1', versionCode: 1, preview: true }
test('Viewer 初次发布显示完整 UCM 版本和打包日期，当天序号和独立构建号从 1 起', () => {
  assert.deepEqual(viewerVersion('0.2.0-preview.1', '20261228'), preview)
})

test('只有桌面更新时复用原 APK，保留版本、签名和日期', () => {
  const previous = { ...protocol, ...preview, sourceSha256: 'same', sha256: 'signed' }
  assert.deepEqual(viewerVersion('0.2.0-preview.2', '20261229', 'same', previous), previous)
})

test('预览包发布后正式桌面仍可复用原正式包，新包按全局最高构建号和当天序号递增', () => {
  const stable = { ...protocol, versionName: '0.1.0+20261228.1', versionCode: 42, preview: false, sourceSha256: 'a' }
  const beta = { ...protocol, versionName: '0.2.0-preview.1+20261228.2', versionCode: 43, preview: true, sourceSha256: 'b' }
  const next = (version, source) => viewerVersion(version, '20261228', source, stable, beta)
  assert.equal(next('0.1.1', 'a'), stable)
  assert.equal(next('0.2.0-preview.2', 'b'), beta)
  const promoted = next('0.2.0', 'b')
  assert.deepEqual(promoted, { versionName: '0.2.0+20261228.3', versionCode: 44, preview: false })
  const newest = { ...protocol, ...promoted, sourceSha256: 'b' }
  assert.equal(viewerVersion('0.2.1-preview.1', '20261229', 'b', newest, beta), newest)
  assert.equal(viewerVersion('0.2.1-preview.1', '20261229', 'a', newest, beta).versionCode, 45)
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
  assert.throws(() => check(bytes), /清单签名/)
  assert.throws(() => verifyViewer(bytes, info, signer, { history: true }), /清单签名/)
  assert.throws(() => check(Buffer.from('abd')), /摘要/)
  assert.throws(() => check(bytes, { ...info, size: 2 }), /长度/)
  assert.throws(() => check(bytes, { ...info, applicationId: 'com.ulleo.other' }), /清单/)
  assert.throws(() => check(bytes, info, ''), /证书/)
  assert.throws(() => check(bytes, info, 'b'.repeat(64)), /证书/)
})

test('用临时证书验证清单签名覆盖版本、更新说明和源码指纹', { skip: !process.env.JAVA_HOME }, t => {
  const dir = mkdtempSync(join(tmpdir(), 'viewer-signature-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const key = join(dir, 'test.p12')
  const env = { ...process.env, UCM_VIEWER_KEY_ALIAS: 'test', UCM_VIEWER_STORE_PASSWORD: 'test-only', UCM_VIEWER_KEY_PASSWORD: 'test-only' }
  const jdk = cmd => join(env.JAVA_HOME, 'bin', cmd)
  execFileSync(jdk('keytool'), ['-genkeypair', '-alias', 'test', '-dname', 'CN=Test', '-keyalg', 'EC',
    '-keystore', key, '-storepass:env', 'UCM_VIEWER_STORE_PASSWORD'], { env, stdio: 'pipe' })
  const certificate = execFileSync(jdk('keytool'), ['-exportcert', '-alias', 'test', '-keystore', key, '-storepass:env', 'UCM_VIEWER_STORE_PASSWORD'], { env })
  const signed = { ...info, notes: '手机\n电视', certificateSha256: digest(certificate) }
  function sign(manifest) {
    const output = execFileSync(jdk('java'), [join(import.meta.dirname, 'viewer-sign.java'), key],
      { input: viewerPayload(manifest), env, encoding: 'utf8' })
    const [certificate, signature] = output.trim().split(/\r?\n/)
    return { ...manifest, certificate, signature }
  }
  const original = sign(signed)
  const check = edits => verifyViewer(Buffer.from('abc'), { ...original, ...edits }, signed.certificateSha256)
  const previous = sign({ ...signed, readingMax: 2 })
  const verify = history => verifyViewer(Buffer.from('abc'), previous, signed.certificateSha256, { history })
  verify(true)
  assert.throws(() => verify(false), /清单无效/)
  assert.equal(viewerVersion('0.2.0-preview.2', '20261230', previous.sourceSha256, null, previous).versionCode, 2)
  check()
  for (const edits of [{ versionCode: 2 }, { notes: '变更' }, { sourceSha256: signer }, { certificate: '' }, { signature: '' }]) {
    assert.throws(() => check(edits), /清单签名/)
  }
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
