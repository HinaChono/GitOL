import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import fs from 'node:fs'
import path from 'node:path'

const rootDir = import.meta.dirname

export default defineConfig({
  base: '/ui/',
  plugins: [
    react(),
    {
      name: 'gitol-keep-dist-gitkeep',
      closeBundle() {
        // Keep the tracked placeholder so Go's //go:embed all:dist works on fresh checkouts.
        const dist = path.resolve(rootDir, 'dist')
        fs.mkdirSync(dist, { recursive: true })
        fs.writeFileSync(path.join(dist, '.gitkeep'), '')
      },
    },
  ],
  resolve: {
    alias: { '@': path.resolve(rootDir, './src') },
  },
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:7280',
      '/healthz': 'http://127.0.0.1:7280',
      '/readyz': 'http://127.0.0.1:7280',
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    chunkSizeWarningLimit: 1200,
  },
})
