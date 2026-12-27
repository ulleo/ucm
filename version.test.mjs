import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { releaseVersion, resolveVersion } from './version.mjs'

test('发布标签保留完整展示版本，正式版构建号高于所有预览版', () => {
  assert.deepEqual(releaseVersion('v0.1.0-preview.1'), {
    version: '0.1.0-preview.1', shortVersion: '0.1.0', buildNumber: '1',
  })
  assert.deepEqual(resolveVersion('v65535.0.20-preview.9998'), {
    version: '65535.0.20-preview.9998', shortVersion: '65535.0.20', buildNumber: '9998',
  })
  assert.deepEqual(resolveVersion('v65535.0.20'), {
    version: '65535.0.20', shortVersion: '65535.0.20', buildNumber: '9999',
  })
})

test('显式指定的非法标签必须报错，不回退为开发版', () => {
  for (const tag of [
    '', '1.2.3', 'V1.2.3', 'v1.2', 'v1.2.a', 'v1.2.3.4', 'v1.2.3-rc.1', 'v1.2.3+build',
    'v01.2.3', 'v1.00.3', 'v1.2.03', 'v65536.2.3', 'v1.65536.3', 'v1.2.65536',
    'v1.2.3-preview.', 'v1.2.3-preview.0', 'v1.2.3-preview.01', 'v1.2.3-preview.9999',
    'v1.2.3-preview.1e2', 'v1.2.3\n', 'v1.2.3 -X main.foo=bar', 'v1.2.3</string>',
  ]) {
    assert.throws(() => resolveVersion(tag), /无效发布标签/, JSON.stringify(tag))
  }
})

test('开发版按当前提交和工作区状态生成，忽略 HEAD 上的发布标签', t => {
  const cwd = mkdtempSync(join(tmpdir(), 'ucm-version-'))
  t.after(() => rmSync(cwd, { recursive: true, force: true }))
  // node --test 为此文件单独启动进程。避免继承外部仓库、索引、签名或钩子设置。
  for (const key of Object.keys(process.env)) {
    if (/^GIT_/i.test(key)) delete process.env[key]
  }
  process.env.GIT_CONFIG_NOSYSTEM = '1'
  process.env.GIT_CONFIG_GLOBAL = join(cwd, 'no-global-config')
  const git = (...args) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
  const dev = () => resolveVersion(undefined, cwd)

  assert.deepEqual(dev(), { version: 'dev', shortVersion: '0.0.0', buildNumber: '1' })
  git('init', '--quiet', '--template=')
  writeFileSync(join(cwd, 'source'), 'original')
  git('add', 'source')
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', 'commit', '--no-gpg-sign', '-m', 'test')
  git('tag', '--no-sign', 'v1.2.3')
  const clean = 'dev-' + git('rev-parse', 'HEAD').slice(0, 7)
  assert.deepEqual(dev(), { version: clean, shortVersion: '0.0.0', buildNumber: '1' })
  const unpacked = join(cwd, 'unpacked')
  mkdirSync(unpacked)
  assert.equal(resolveVersion(undefined, unpacked).version, 'dev')

  git('config', 'status.showUntrackedFiles', 'no')
  writeFileSync(join(cwd, 'untracked'), 'new')
  assert.equal(dev().version, clean + '-dirty')
  rmSync(join(cwd, 'untracked'))
  writeFileSync(join(cwd, 'source'), 'modified')
  assert.equal(dev().version, clean + '-dirty')
  assert.equal(resolveVersion('v2.0.0', cwd).version, '2.0.0')
})
