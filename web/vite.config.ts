/// <reference types="vitest/config" />
import react from '@vitejs/plugin-react'
import { writeFileSync } from 'node:fs'
import { defineConfig, type Plugin } from 'vite'

// The API listens on loopback only; in development the dev server forwards /api to it.
const apiTarget = 'http://127.0.0.1:7878'

// The Go binary embeds this folder. Vite empties it on every build, so the placeholder that keeps
// the folder in git is written back, and a fresh clone still compiles without a UI build.
const keepPlaceholder = (): Plugin => ({
  name: 'keep-placeholder',
  closeBundle() {
    writeFileSync(new URL('../internal/webui/dist/.gitkeep', import.meta.url), '')
  },
})

export default defineConfig({
  plugins: [react(), keepPlaceholder()],
  // The CSP allows no data: images, so assets must stay files.
  build: { assetsInlineLimit: 0, outDir: '../internal/webui/dist', emptyOutDir: true },
  server: { proxy: { '/api': { target: apiTarget, changeOrigin: true } } },
  test: {
    environment: 'jsdom',
    globals: true,
    maxWorkers: 2,
    pool: 'vmThreads',
    setupFiles: ['./src/test-setup.ts'],
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      // Test support files are not product code.
      exclude: ['src/**/*.test.{ts,tsx}', 'src/test-setup.ts', 'src/fake-server.ts', 'src/vite-env.d.ts'],
      thresholds: { statements: 100, branches: 100, functions: 100, lines: 100 },
    },
  },
})
