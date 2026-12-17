import { defineConfig } from 'vite'
import preact from '@preact/preset-vite'
import { flexGapFallback } from './flexgap.ts'

// Built into dist/ and served by KinoGo's web module at the site root. The dev server (npm run dev) sends API
// calls to a running KinoGo: KINO_SERVER=https://your-kinogo, default http://localhost:9118.
const server = process.env.KINO_SERVER || 'http://localhost:9118'

export default defineConfig({
  plugins: [preact()],
  css: { postcss: { plugins: [flexGapFallback()] } }, // margins for engines without flex gap (a Samsung of 2020)
  worker: { format: 'es' }, // the browser's own remux (src/mse/worker.ts): a module worker, its wasm decoders loaded by import()
  build: {
    target: 'es2019', // TV WebViews (Zidoo, Shield) lag behind desktop browsers
    cssTarget: 'chrome70',
    assetsInlineLimit: 2048,
  },
  server: {
    proxy: {
      '/m': server,
      '/img': server,
      '/api': server,
      '/dl': server,
    },
  },
})
