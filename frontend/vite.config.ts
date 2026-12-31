import { readdirSync, readFileSync } from 'node:fs'
import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

// Copies the fonts, character maps and image decoders pdf.js loads on demand
// to /pdfjs. In development they are read from node_modules (PdfViewer.vue).
function pdfjsAssets(): Plugin {
  const root = new URL('./node_modules/pdfjs-dist/', import.meta.url)
  return {
    name: 'pdfjs-assets',
    apply: 'build',
    generateBundle() {
      for (const dir of ['cmaps', 'standard_fonts', 'wasm']) {
        for (const file of readdirSync(new URL(dir, root))) {
          this.emitFile({ type: 'asset', fileName: `pdfjs/${dir}/${file}`, source: readFileSync(new URL(`${dir}/${file}`, root)) })
        }
      }
    },
  }
}

export default defineConfig({
  plugins: [vue(), tailwindcss(), pdfjsAssets()],
  worker: { format: 'es' },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
        timeout: 300000,
      },
      '/health': {
        target: 'http://localhost:8080',
        changeOrigin: true,
        timeout: 300000,
      },
    },
  },
})
