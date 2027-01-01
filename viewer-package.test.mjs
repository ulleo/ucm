import { execFileSync, spawnSync } from 'node:child_process'
import assert from 'node:assert/strict'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { digest, protocol, publishedViewer, viewerVersion, verifyViewer, verifyAndroid, verifyManifest, verifyEmbedded, viewerChecksum, viewerPayload } from './viewer-package.mjs'
import { releasePlan, viewerMode } from './viewer-release.mjs'
import { deliverTrial, trialHistory, trialVersion } from './viewer-trial.mjs'
import { notes, signManifest } from './viewer-build.mjs'

const history = [
  'unrelated-tag', 'android-0.2.0-preview.1-2', 'android-0.1.0-4', 'v0.2.0-preview.1', 'v0.1.0', 'v0.0.9',
].map(tag_name => ({ tag_name, prerelease: tag_name.includes('-preview.') }))

test('试用包只读取发布流程认可的两渠道最新清单，拒绝错误标签、渠道或独立版本', () => {
  const stable = { versionName: '0.1.0+20261230.1', preview: false }
  const beta = { versionName: '0.2.0-preview.1+20261230.2', preview: true }
  const invalid = ['android-0.1.0', 'v0.1.0-1'].map(tag_name => ({ tag_name, prerelease: false }))
  const tags = []
  assert.deepEqual(trialHistory([...invalid, ...history], tag => {
    tags.push(tag)
    return tag.includes('-preview.') ? beta : stable
  }), [beta, stable])
  assert.deepEqual(tags, ['android-0.2.0-preview.1-2', 'android-0.1.0-4'])
  assert.throws(() => trialHistory([{ ...history[1], prerelease: false }], () => beta), /渠道/)
  assert.throws(() => trialHistory(history, () => stable), /清单/)
  assert.throws(() => trialHistory(history.slice(4), () => beta), /清单/)
  assert.deepEqual(trialHistory(history.slice(3), () => stable), [stable, stable])
})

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
  const two = { ...protocol, versionName: '0.1.0+20261230.2', versionCode: 2, preview: false, sourceSha256: 'b' }
  releases.unshift({ tag_name: 'android-0.1.0-1', prerelease: false })
  const desktop = plan('v0.1.1')
  assert.equal(desktop.stable, 'android-0.1.0-1')
  assert.equal(desktop.previousDesktop, 'v0.1.0')
  assert.equal(viewerVersion(desktop.desktop.slice(1), '20261231', 'b', two), two)
  assert.deepEqual(viewerVersion('0.1.0', '20261230', 'c', two),
    { versionName: '0.1.0+20261230.3', versionCode: 1000, preview: false })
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

test('只有桌面附注标签首行为 with-viewer 才联发，轻量标签不读取提交说明', t => {
  const cwd = mkdtempSync(join(tmpdir(), 'ucm-release-'))
  t.after(() => rmSync(cwd, { recursive: true, force: true }))
  // 不继承外部仓库、暂存区、签名或钩子配置。
  const saved = process.env
  process.env = Object.fromEntries(Object.entries(saved).filter(([key]) => !/^GIT_/i.test(key)))
  t.after(() => { process.env = saved })
  process.env.GIT_CONFIG_NOSYSTEM = '1'
  process.env.GIT_CONFIG_GLOBAL = join(cwd, 'no-global-config')
  const git = (...args) => execFileSync('git', args, { cwd })
  git('init', '--template=', '-q')
  git('config', 'user.name', 'test')
  git('config', 'user.email', 'test@example.org')
  git('commit', '--allow-empty', '-qm', 'with-viewer')
  git('tag', 'v0.2.0')
  git('tag', '-a', 'v0.2.1', '-m', 'desktop\nwith-viewer')
  git('tag', '-a', 'v0.2.2-preview.1', '-m', 'with-viewer\nrelease')
  assert.equal(viewerMode('v0.2.0', cwd), 'published')
  assert.equal(viewerMode('v0.2.1', cwd), 'published')
  assert.equal(viewerMode('v0.2.2-preview.1', cwd), 'joint')
  assert.equal(viewerMode('android-0.2.0-1', cwd), 'standalone')
  assert.throws(() => viewerMode('v0.2.3', cwd), /找不到发布标签/)
})

test('桌面单发保留已发布包，渠道或协议不符时不打新包也不回退，联发才分配新号', () => {
  const stable = { ...protocol, versionName: '0.1.0+20261228.1', versionCode: 2, preview: false, sourceSha256: 'old' }
  const beta = { ...protocol, ...preview, versionCode: 1000, sourceSha256: 'new' }
  assert.equal(publishedViewer('0.2.0', stable, beta), stable)
  assert.equal(publishedViewer('0.2.0-preview.2', stable, beta), beta)
  assert.equal(publishedViewer('0.2.0-preview.2', stable), stable)
  assert.throws(() => publishedViewer('0.2.0', undefined, beta), /with-viewer/)
  assert.throws(() => publishedViewer('0.2.0', { ...stable, connectionMin: 2, connectionMax: 2 }), /with-viewer/)
  assert.throws(() => publishedViewer('0.2.0-preview.2', stable, { ...beta, readingMax: 2 }), /with-viewer/)
  assert.deepEqual(viewerVersion('0.2.0', '20261229', 'old', stable, beta, { joint: true }),
    { versionName: '0.2.0+20261229.1', versionCode: 2000, preview: false })
})

test('预览包发布后正式桌面仍可复用原正式包，新包按全局最高构建号和当天序号递增', () => {
  const stable = { ...protocol, versionName: '0.1.0+20261228.1', versionCode: 42, preview: false, sourceSha256: 'a' }
  const beta = { ...protocol, versionName: '0.2.0-preview.1+20261228.2', versionCode: 43, preview: true, sourceSha256: 'b' }
  const next = (version, source) => viewerVersion(version, '20261228', source, stable, beta)
  assert.equal(next('0.1.1', 'a'), stable)
  assert.equal(next('0.2.0-preview.2', 'b'), beta)
  const promoted = next('0.2.0', 'b')
  assert.deepEqual(promoted, { versionName: '0.2.0+20261228.3', versionCode: 1000, preview: false })
  const newest = { ...protocol, ...promoted, sourceSha256: 'b' }
  assert.equal(viewerVersion('0.2.1-preview.1', '20261229', 'b', newest, beta), newest)
  assert.equal(viewerVersion('0.2.1-preview.1', '20261229', 'a', newest, beta).versionCode, 2000)
})

test('同日预览包转正式必须重签，日序号不随桌面版本重置', () => {
  assert.deepEqual(viewerVersion('0.2.0', '20261228', 'same', { ...preview, sourceSha256: 'same' }),
    { versionName: '0.2.0+20261228.2', versionCode: 1000, preview: false })
})

test('次日从正式版发新版预览包，日序号归一，构建号继续递增', () => {
  const previous = { versionName: '0.2.0+20261228.3', versionCode: 42, preview: false, sourceSha256: 'old' }
  assert.deepEqual(viewerVersion('0.2.1-preview.1', '20261229', 'new', previous),
    { versionName: '0.2.1-preview.1+20261229.1', versionCode: 1000, preview: true })
})

test('发布流程不为旧调试包分配或复用版本', () => {
  assert.throws(() => viewerVersion('dev', '20261229', 'a'), /发布标签/)
  const old = { ...protocol, versionName: 'dev-422533a-dirty+20261230.11', versionCode: 11, preview: false, sourceSha256: 'a' }
  assert.throws(() => viewerVersion('0.1.0', '20261230', 'a', old), /发布标签/)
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

test('Viewer 清单保留逐项换行的更新说明', () => {
  const lines = notes.split('\n')
  assert.ok(lines.length > 1)
  assert.ok(lines.every(line => line.startsWith('• ') && line === line.trim()))
  assert.ok(viewerPayload({ ...info, notes }).toString().endsWith('\n' + notes))
})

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

function testSigner(t) {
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
  return { sign, signed, key, dir }
}

test('用临时证书验证清单签名覆盖版本、更新说明和源码指纹', { skip: !process.env.JAVA_HOME }, t => {
  const { sign, signed } = testSigner(t)
  const original = sign(signed)
  const stable = sign({ ...signed, versionName: '0.1.0+20261228.1', preview: false })
  const beta = sign({ ...signed, versionCode: 2 })
  const trial = (...items) => trialVersion(items, signed.certificateSha256, '20261230', 3)
  assert.deepEqual(trial(stable), { versionName: '0.1.0-dev+20261230.3', versionCode: 2 })
  assert.equal(trial(beta, stable).versionCode, 3)
  assert.equal(trial(stable, beta).versionCode, 3)
  assert.ok(viewerVersion('0.2.0', '20261230', 'new', stable, beta).versionCode > trial(beta, stable).versionCode)
  assert.throws(() => trial(), /发布/)
  assert.throws(() => trial(stable, { ...beta, versionCode: 900 }), /签名/)
  assert.throws(() => trialVersion([stable], signer, '20261230', 1), /证书/)
  const check = edits => verifyViewer(Buffer.from('abc'), { ...original, ...edits }, signed.certificateSha256)
  const previous = sign({ ...signed, readingMax: 2 })
  const verify = history => verifyViewer(Buffer.from('abc'), previous, signed.certificateSha256, { history })
  verify(true)
  assert.throws(() => verify(false), /清单无效/)
  assert.equal(viewerVersion('0.2.0-preview.2', '20261230', previous.sourceSha256, null, previous).versionCode, 1000)
  check()
  for (const edits of [{ versionCode: 2 }, { notes: '变更' }, { sourceSha256: signer }, { certificate: '' }, { signature: '' }]) {
    assert.throws(() => check(edits), /清单签名/)
  }
})

test('试用构建在两次发布之间递增，独占投放并验证清单，失败仍可用旧包', { skip: !process.env.JAVA_HOME }, t => {
  const { sign, signed, key, dir } = testSigner(t)
  const pin = signed.certificateSha256
  const stable = sign({ ...signed, versionName: '0.1.0+20261228.2', versionCode: 2, preview: false })
  const ctx = { project: dir, home: dir, pin, history: [stable], date: '20261230' }
  const store = join(dir, '.config/ucm/viewer-trial')
  const current = join(store, 'current.json')
  const local = { password: Buffer.from('test-only\n'), alias: 'test' }
  const build = version => {
    const apk = Buffer.from('包 ' + version.versionCode)
    const manifest = signManifest({ ...signed, ...version, preview: false, notes: '本机试用版\n手机和电视',
      size: apk.length, sha256: digest(apk) }, key, local)
    return { apk, manifest }
  }
  const first = deliverTrial(ctx, version => {
    assert.deepEqual(version, { versionName: '0.1.0-dev+20261230.1', versionCode: 3 })
    assert.throws(() => deliverTrial(ctx, build), { code: 'EEXIST' })
    assert.equal(existsSync(current), false)
    return build(version)
  })
  const previous = JSON.parse(readFileSync(current))
  const bytes = readFileSync(join(dir, first))
  assert.deepEqual(readFileSync(join(store, previous.sha256 + '.apk')), bytes)
  verifyViewer(bytes, previous, pin, { trial: true })
  assert.throws(() => verifyViewer(bytes, previous, pin), /发布标签/)
  assert.throws(() => deliverTrial(ctx, () => ({ apk: bytes, manifest: { ...previous, versionCode: 4 } })), /签名/)
  assert.deepEqual(JSON.parse(readFileSync(current)), previous)
  rmSync(join(dir, first))
  deliverTrial(ctx, version => {
    assert.deepEqual(version, { versionName: '0.1.0-dev+20261230.2', versionCode: 4 })
    assert.deepEqual(JSON.parse(readFileSync(current)), previous)
    return build(version)
  })
  const latest = JSON.parse(readFileSync(current))
  assert.equal(latest.versionCode, 4)
  assert.throws(() => deliverTrial(ctx, version => {
    writeFileSync(join(dir, 'build/viewer-trial/ucm-viewer-' + version.versionName + '.apk'), '已有文件')
    return build(version)
  }), { code: 'EEXIST' })
  assert.deepEqual(JSON.parse(readFileSync(current)), latest)
  const last = sign({ ...latest, versionCode: 999 })
  assert.throws(() => trialVersion([stable], pin, '20261231', 1, last), /用尽/)
  const published = sign({ ...stable, versionCode: 1000 })
  assert.deepEqual(trialVersion([published], pin, '20261231', 1, last),
    { versionName: '0.1.0-dev+20261231.1', versionCode: 1001 })
  assert.throws(() => trialVersion([published], pin, '20261231', 1, published), /试用版本/)
  assert.throws(() => trialVersion([stable], pin, '20261231', 1, { ...latest, versionCode: 3 }), /签名/)
})

test('试用投放拒绝链接、无关清单和构建期间替换的目录', { skip: process.platform === 'win32' || !process.env.JAVA_HOME }, t => {
  const { sign, signed, dir } = testSigner(t)
  const history = [sign(signed)]
  const ctx = { project: dir, home: dir, pin: signed.certificateSha256, history, date: '20261230' }
  const other = join(dir, 'other')
  const store = join(dir, '.config/ucm/viewer-trial')
  const current = join(store, 'current.json')
  mkdirSync(other)
  symlinkSync(other, join(dir, '.config'))
  assert.throws(() => deliverTrial(ctx, assert.fail), /链接/)
  assert.equal(existsSync(join(other, 'ucm')), false)
  rmSync(join(dir, '.config'))
  mkdirSync(store, { recursive: true })
  symlinkSync(join(other, 'no-file'), current)
  assert.throws(() => deliverTrial(ctx, assert.fail), /清单/)
  rmSync(current)
  writeFileSync(current, 'null')
  assert.throws(() => deliverTrial(ctx, assert.fail), /证书/)
  assert.equal(readFileSync(current, 'utf8'), 'null')
  rmSync(current)
  assert.throws(() => deliverTrial(ctx, () => {
    renameSync(store, store + '.saved')
    symlinkSync(other, store)
  }), /链接/)
  assert.equal(existsSync(join(other, 'current.json')), false)
})

test('核验 Android SDK 查出的签名人、应用标识、版本和调试标记，拒绝错误签名或调试包冒充发布包', () => {
  const signature = 'V2 Signer: certificate SHA-256 digest: ' + signer
  const badging = "package: name='com.ulleo.ucm.viewer' versionCode='1' versionName='0.2.0-preview.1+20261228.1'"
  const check = (certs, manifest = badging) => verifyAndroid(info, certs, manifest)
  check(signature)
  assert.throws(() => check(''), /签名/)
  assert.throws(() => check('Signer #1 certificate SHA-256 digest: ' + 'f'.repeat(64)), /签名/)
  assert.throws(() => check(signature + '\nV2 Signer: certificate SHA-256 digest: ' + 'b'.repeat(64)), /签名/)
  assert.throws(() => check(signature, badging + '\napplication-debuggable'), /调试/)
  assert.throws(() => check(signature + '\nSigner #1 certificate DN: CN=Android Debug'), /调试/)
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
      "import { desktopViewer } from './viewer-build.mjs'; if (desktopViewer()) throw Error('不应内置 APK')"],
      { cwd: import.meta.dirname, env: { ...env, ...extra }, encoding: 'utf8' })
  }
  assert.equal(run({}).status, 0)
  assert.equal(run({ CI: 'true', ANDROID_HOME: process.env.ANDROID_HOME || 'sdk', UCM_VIEWER_MANIFEST_SHA256: 'old' }).status, 0)
  const release = run({ UCM_RELEASE_TAG: 'v0.2.0' })
  assert.notEqual(release.status, 0)
  assert.match(release.stderr, /UCM_VIEWER_MANIFEST_SHA256/)
})
