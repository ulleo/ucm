import { execFileSync } from 'node:child_process'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { Resvg } from '@resvg/resvg-js'
import { Data, NtExecutable, NtExecutableResource, Resource } from 'resedit'
import { nativeWebP } from './native-webp.mjs'
import { resolveVersion } from './version.mjs'
import { desktopViewer } from './viewer-build.mjs'
import { verifyEmbedded } from './viewer-package.mjs'

process.chdir(import.meta.dirname)
const name = 'ucm'
const dev = process.argv[2] === '--dev'
const { version, shortVersion, buildNumber } = resolveVersion(dev ? undefined : process.env.UCM_RELEASE_TAG)
const versionFlag = `-X github.com/ulleo/ucm/internal/library.appVersion=${version}`
// 源码包没有 Git 信息时，不让 Go 借用上层仓库的提交号。
const vcs = version === 'dev' ? '-buildvcs=false' : dev ? '-buildvcs=true' : '-buildvcs=auto'
const platform = execFileSync('go', ['env', 'GOOS'], { encoding: 'utf8' }).trim()
const minimum = '13.0'
const deployment = platform === 'darwin' ? '-extldflags=-mmacosx-version-min=' + minimum : ''
if (platform === 'darwin') {
  process.env.MACOSX_DEPLOYMENT_TARGET = minimum
  // Also include the deployment target in the CGO build cache key.
  process.env.CGO_CFLAGS = (process.env.CGO_CFLAGS ?? '-O2 -g') + ' -mmacosx-version-min=' + minimum
}
// 开发和发布都用内置编解码器，避免加载本机其他版本的动态库。
const { overlay, license } = nativeWebP()
const tags = 'nodynamic,nativewebp'
if (process.argv[2] === '--test') {
  execFileSync('go', ['test', overlay, '-tags', tags, '-ldflags', deployment, ...process.argv.slice(3)], { stdio: 'inherit' })
  process.exit(0)
}
if (dev) {
  execFileSync('go', ['run', vcs, overlay, '-tags', tags, '-ldflags', (deployment + ' ' + versionFlag).trim(), '.', ...process.argv.slice(3)], { stdio: 'inherit' })
  process.exit(0)
}

const viewer = desktopViewer(version)
const svg = readFileSync('frontend/dist/ucm.svg')
const png = size => new Resvg(svg, {
  font: { loadSystemFonts: false },
  fitTo: { mode: 'width', value: size },
}).render().asPng()
const build = (output, flags) => {
  const buildTags = 'production,' + tags + (viewer ? ',viewer_apk' : '')
  execFileSync('go', ['build', vcs, overlay, '-tags', buildTags, '-ldflags', `${flags} ${versionFlag}`, '-o', output, '.'], { stdio: 'inherit' })
}

if (platform === 'windows') {
  writeFileSync(join('build', 'libwebp.txt'), readFileSync(license))
  const output = join('build', name + '.exe')
  // resedit requires a PE without a COFF symbol table.
  build(output, '-H windowsgui -s')
  const exe = NtExecutable.from(readFileSync(output))
  // External C linkers can ignore Go's windowsgui flag.
  exe.newHeader.optionalHeader.subsystem = 2 // IMAGE_SUBSYSTEM_WINDOWS_GUI
  const resources = NtExecutableResource.from(exe)
  const icons = [16, 24, 32, 48, 64, 128, 256].map(size => new Data.RawIconItem(png(size), size, size, 32))
  // Wails looks for icon group 3 when creating the main window.
  Resource.IconGroupEntry.replaceIconsForResource(resources.entries, 3, 0, icons)
  const info = Resource.VersionInfo.createEmpty()
  const numericVersion = `${shortVersion}.${buildNumber}`
  info.setFileVersion(numericVersion)
  info.setProductVersion(numericVersion)
  info.setStringValues({ lang: 0, codepage: 1200 }, {
    FileDescription: name, ProductName: name, OriginalFilename: 'ucm.exe',
    FileVersion: version, ProductVersion: version,
  })
  info.outputToResourceEntries(resources.entries)
  resources.outputResource(exe)
  writeFileSync(output, Buffer.from(exe.generate()))
  if (viewer) verifyEmbedded(readFileSync(output), viewer)
} else if (platform === 'darwin') {
  const app = join('build', name + '.app')
  const contents = join(app, 'Contents')
  mkdirSync(join(contents, 'MacOS'), { recursive: true })
  build(join(contents, 'MacOS', name), deployment)
  const iconset = join('build', name + '.iconset')
  mkdirSync(iconset, { recursive: true })
  for (const size of [16, 32, 128, 256, 512]) {
    const base = join(iconset, `icon_${size}x${size}`)
    writeFileSync(base + '.png', png(size))
    writeFileSync(base + '@2x.png', png(size * 2))
  }
  mkdirSync(join(contents, 'Resources'), { recursive: true })
  writeFileSync(join(contents, 'Resources', 'libwebp.txt'), readFileSync(license))
  execFileSync('iconutil', ['-c', 'icns', iconset, '-o', join(contents, 'Resources', 'ucm.icns')])
  writeFileSync(join(contents, 'Info.plist'), `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>${name}</string>
  <key>CFBundleShortVersionString</key><string>${shortVersion}</string>
  <key>CFBundleVersion</key><string>${buildNumber}</string>
  <key>CFBundleExecutable</key><string>${name}</string>
  <key>CFBundleIdentifier</key><string>com.ulleo.ucm</string>
  <key>CFBundleIconFile</key><string>ucm.icns</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSMinimumSystemVersion</key><string>${minimum}</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSBonjourServices</key><array><string>_ucm._tcp</string></array>
  <key>NSLocalNetworkUsageDescription</key><string>允许局域网中的手机和电视发现这台电脑，并向已授权的 ucm Viewer 提供阅读服务。</string>
</dict></plist>
`)
  execFileSync('codesign', ['--force', '--sign', '-', app], { stdio: 'inherit' })
  if (viewer) verifyEmbedded(readFileSync(join(contents, 'MacOS', name)), viewer)
} else {
  throw new Error('请在 macOS 或 Windows 上构建桌面版')
}
