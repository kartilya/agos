/// <reference types="vitest/config" />
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
  // Every address in the build is relative, so one build serves under any
  // base. The server (internal/api/static.go) makes the ones in index.html
  // absolute under its base; the ones inside CSS and JS resolve against the
  // file that holds them.
  base: './',
  plugins: [react()],
  server: { proxy: { '/api': 'http://127.0.0.1:8177' } },
  test: { environment: 'jsdom', setupFiles: ['./src/test/setup.ts'] },
})
