import { execFileSync } from 'node:child_process'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { Resvg } from '@resvg/resvg-js'
import { Data, NtExecutable, NtExecutableResource, Resource } from 'resedit'

process.chdir(import.meta.dirname)
const name = 'ucm'
const { version } = JSON.parse(readFileSync('package.json', 'utf8'))
const [shortVersion, buildNumber = '1'] = version.split('-preview.')
const svg = readFileSync('frontend/dist/ucm.svg')
const png = size => new Resvg(svg, {
  font: { loadSystemFonts: false },
  fitTo: { mode: 'width', value: size },
}).render().asPng()
const platform = execFileSync('go', ['env', 'GOOS'], { encoding: 'utf8' }).trim()
const build = (output, flags) => {
  execFileSync('go', ['build', '-tags', 'production', '-ldflags', flags, '-o', output, '.'], { stdio: 'inherit' })
}

if (platform === 'windows') {
  const output = join('build', name + '.exe')
  // resedit requires a PE without a COFF symbol table.
  build(output, '-H windowsgui -s')
  const exe = NtExecutable.from(readFileSync(output))
  const resources = NtExecutableResource.from(exe)
  const icons = [16, 24, 32, 48, 64, 128, 256].map(size => new Data.RawIconItem(png(size), size, size, 32))
  // Wails looks for icon group 3 when creating the main window.
  Resource.IconGroupEntry.replaceIconsForResource(resources.entries, 3, 0, icons)
  const info = Resource.VersionInfo.createEmpty()
  info.setFileVersion(`${shortVersion}.${buildNumber}`)
  info.setProductVersion(`${shortVersion}.${buildNumber}`)
  info.setStringValues({ lang: 0, codepage: 1200 }, {
    FileDescription: name, ProductName: name, ProductVersion: version, OriginalFilename: 'ucm.exe',
  })
  info.outputToResourceEntries(resources.entries)
  resources.outputResource(exe)
  writeFileSync(output, Buffer.from(exe.generate()))
} else if (platform === 'darwin') {
  const app = join('build', name + '.app')
  const contents = join(app, 'Contents')
  const minimum = '13.0'
  process.env.MACOSX_DEPLOYMENT_TARGET = minimum
  // Also include the deployment target in the CGO build cache key.
  process.env.CGO_CFLAGS = (process.env.CGO_CFLAGS ?? '-O2 -g') + ' -mmacosx-version-min=' + minimum
  mkdirSync(join(contents, 'MacOS'), { recursive: true })
  build(join(contents, 'MacOS', name), '-extldflags=-mmacosx-version-min=' + minimum)
  const iconset = join('build', name + '.iconset')
  mkdirSync(iconset, { recursive: true })
  for (const size of [16, 32, 128, 256, 512]) {
    const base = join(iconset, `icon_${size}x${size}`)
    writeFileSync(base + '.png', png(size))
    writeFileSync(base + '@2x.png', png(size * 2))
  }
  mkdirSync(join(contents, 'Resources'), { recursive: true })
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
</dict></plist>
`)
  execFileSync('codesign', ['--force', '--sign', '-', app], { stdio: 'inherit' })
} else {
  throw new Error('请在 macOS 或 Windows 上构建桌面版')
}
