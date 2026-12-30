import { readFileSync } from 'node:fs'
import { Resvg } from '@resvg/resvg-js'
import tailwindcss from '@tailwindcss/vite'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [vue(), tailwindcss(), {
    name: 'ucm-desktop-icon',
    generateBundle() {
      const svg = readFileSync(new URL('./public/ucm.svg', import.meta.url))
      const source = new Resvg(svg, { font: { loadSystemFonts: false } }).render().asPng()
      this.emitFile({ type: 'asset', fileName: 'ucm.png', source })
      const tray = readFileSync(new URL('./tray.svg', import.meta.url), 'utf8')
      for (const [fileName, color] of [['tray.png', 'black'], ['tray-dark.png', 'white']]) {
        const image = new Resvg(tray.replace('currentColor', color), { font: { loadSystemFonts: false } })
        this.emitFile({ type: 'asset', fileName, source: image.render().asPng() })
      }
    },
  }],
})
