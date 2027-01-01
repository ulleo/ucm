import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { appendFileSync, mkdirSync, writeFileSync } from 'node:fs'

const [kind, label] = process.argv.slice(2)
const env = process.env
const version = (cmd, ...args) => execFileSync(cmd, args, { encoding: 'utf8' }).split(/\r?\n/)[0]
// 同一 SHA 已固定工作流、源码和依赖锁文件。再对照本次实际分配的环境。
const record = {
  kind, label, sha: env.GITHUB_SHA, arch: process.arch,
  image: env.ImageOS, revision: env.ImageVersion, node: process.version,
  java: version('java', '--version'),
}
if (kind === 'desktop') {
  record.go = version('go', 'version')
  record.cc = version(version('go', 'env', 'CC'), '--version')
}
const content = JSON.stringify(record, null, 2)
const hash = createHash('sha256').update(content).digest('hex')
const reuse = env.GITHUB_EVENT_NAME === 'push' && env.GITHUB_REF_TYPE === 'tag' &&
  !!record.image && !!record.revision && (env.TESTED ?? '').split(',').includes(hash)
console.log(content, reuse ? '复用主分支测试' : '执行源码测试')
mkdirSync('build', { recursive: true })
writeFileSync('build/test-environment.json', content)
appendFileSync(env.GITHUB_OUTPUT, `name=tests-${kind}-${label}-${env.GITHUB_RUN_ATTEMPT}-${hash}\nreuse=${reuse}\n`)
