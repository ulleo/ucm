import { execFileSync } from 'node:child_process'
import { mkdirSync, readdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

// Match the codec embedded in gen2brain/webp. Go caches the pinned sources
// and builds the C files for the same architecture and deployment target.
export function nativeWebP() {
  const module = 'github.com/webmproject/libwebp@v1.6.0'
  const { Dir, Sum } = JSON.parse(execFileSync('go', ['mod', 'download', '-json', module], { encoding: 'utf8' }))
  if (Sum !== 'h1:ZeWtVmsBuBhEyYWgVg9FqbmLdsivHGkvMmR3hND2bBQ=') throw new Error(module + ' 校验失败')

  const Replace = {}
  for (const dir of ['sharpyuv', 'src/enc', 'src/dec', 'src/dsp', 'src/utils']) {
    for (const name of readdirSync(join(Dir, dir))) {
      if (!name.endsWith('.c')) continue
      Replace[join('internal/pagecodec', dir.replace('/', '_') + '_' + name)] = join(Dir, dir, name)
    }
  }
  mkdirSync('build', { recursive: true })
  const overlay = join('build', 'libwebp.json')
  writeFileSync(overlay, JSON.stringify({ Replace }))
  process.env.CGO_ENABLED = '1'
  process.env.CGO_CPPFLAGS = ((process.env.CGO_CPPFLAGS ?? '') + ' "-I' + Dir.replaceAll('\\', '/') + '"').trim()
  return { overlay: '-overlay=' + overlay, license: join(Dir, 'COPYING') }
}
