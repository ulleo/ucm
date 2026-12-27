import { execFileSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { join } from 'node:path'

export function releaseVersion(tag) {
  const match = /^v(\d+\.\d+\.\d+)(?:-preview\.([1-9]\d*))?$/.exec(tag)
  const shortVersion = match?.[1]
  const preview = match?.[2]
  // Windows 的每段数字为 16 位。构建号 9999 留给同版本的正式版。
  if (!shortVersion || shortVersion.split('.').some(n => /^0\d/.test(n) || Number(n) > 65535)
      || Number(preview) > 9998) {
    throw new Error('无效发布标签，需为 vX.Y.Z 或 vX.Y.Z-preview.N，各段为 0..65535，N 为 1..9998，不能有前导零')
  }
  return { version: tag.slice(1), shortVersion, buildNumber: preview ?? '9999' }
}

function developmentVersion(cwd) {
  // 解压到其他仓库的源码包不能借用上级仓库的提交号。
  if (!existsSync(join(cwd, '.git'))) return 'dev'
  const git = (...args) => execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] })
  try {
    const sha = git('rev-parse', '--verify', 'HEAD').slice(0, 7)
    const dirty = git('status', '--porcelain', '--untracked-files=normal') !== ''
    return `dev-${sha}${dirty ? '-dirty' : ''}`
  } catch {
    return 'dev'
  }
}

export function resolveVersion(tag, cwd = process.cwd()) {
  if (tag !== undefined) return releaseVersion(tag)
  return { version: developmentVersion(cwd), shortVersion: '0.0.0', buildNumber: '1' }
}
