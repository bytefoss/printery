/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'

export default defineConfig({
  plugins: [svelte()],
  // keep dist/.gitkeep; the build script removes stale output first
  build: { outDir: 'dist', emptyOutDir: false },
  server: { proxy: { '/api': 'http://localhost:8080' } },
  // 'browser' makes Svelte resolve its client build so mount() works under jsdom
  resolve: process.env.VITEST ? { conditions: ['browser'] } : undefined,
  // css.include: tokens.test.ts reads app.css?raw, which Vitest otherwise returns empty
  test: { environment: 'jsdom', setupFiles: ['src/test-setup.ts'], css: { include: [/app\.css/] } },
})
