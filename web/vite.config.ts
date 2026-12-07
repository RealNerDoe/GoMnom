// SPDX-License-Identifier: MPL-2.0
import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import { VitePWA } from 'vite-plugin-pwa'

// The Go server serves the build output (internal/webui). In development the
// Vite server proxies API calls to a running gomnom instance.
const apiTarget = process.env.GOMNOM_DEV_API ?? 'http://localhost:8080'

export default defineConfig({
  plugins: [
    vue(),
    VitePWA({
      registerType: 'autoUpdate',
      // Writes an external registerSW.js, so the CSP needs no inline script.
      injectRegister: 'script',
      includeAssets: ['favicon.png', 'robots.txt', 'icons/apple-touch-icon-180.png', 'push-sw.js'],
      manifest: {
        name: 'GoMnom',
        short_name: 'GoMnom',
        description: 'Self-hosted, collaborative meal planning',
        lang: 'en',
        start_url: '/',
        scope: '/',
        display: 'standalone',
        background_color: '#fbf6ef',
        theme_color: '#a8470c',
        icons: [
          { src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png' },
          { src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png' },
          { src: '/icons/maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
        ],
      },
      workbox: {
        // App shell only. API responses are private and must never be
        // cached by the service worker.
        globPatterns: ['**/*.{js,css,html,svg,png,webmanifest}'],
        navigateFallback: '/index.html',
        navigateFallbackDenylist: [/^\/api\//, /^\/healthz$/, /^\/readyz$/, /^\/oauth\//, /^\/mcp$/, /^\/\.well-known\//],
        runtimeCaching: [],
        // Push and notification clicks (public/push-sw.js).
        importScripts: ['/push-sw.js'],
        cleanupOutdatedCaches: true,
        // A new release must replace the old app shell on the next
        // navigation instead of waiting until every tab is closed.
        skipWaiting: true,
        clientsClaim: true,
      },
    }),
  ],
  define: {
    __VUE_I18N_FULL_INSTALL__: true,
    __VUE_I18N_LEGACY_API__: false,
    __INTLIFY_PROD_DEVTOOLS__: false,
  },
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  server: {
    proxy: {
      '/api': { target: apiTarget, changeOrigin: false },
      '/healthz': { target: apiTarget },
      '/readyz': { target: apiTarget },
    },
  },
  build: {
    outDir: 'dist',
    // Keep the build free of inline scripts/styles for the strict CSP.
    assetsInlineLimit: 0,
    sourcemap: false,
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
  },
})
