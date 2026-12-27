import path from "node:path"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { VitePWA } from "vite-plugin-pwa"
import type { Plugin } from "vite"
import { defineConfig } from "vitest/config"

import { textScript } from "./src/ui/settings/textBoot.ts"
import { bootScript, savedScript } from "./src/ui/theme/boot.ts"

function themeBoot(): Plugin {
  return {
    name: "blabbrr-theme-boot",
    transformIndexHtml: () => [
      { tag: "script", injectTo: "head", children: bootScript() },
      { tag: "script", injectTo: "head", children: textScript(savedScript("choices.size")) },
    ],
  }
}

export default defineConfig({
  base: "./",
  assetsInclude: ["**/*.heic"],
  worker: { format: "es" },
  plugins: [
    react(),
    tailwindcss(),
    themeBoot(),
    VitePWA({
      registerType: "autoUpdate",
      injectRegister: null,
      devOptions: { enabled: false },
      workbox: {
        globPatterns: ["*.{js,html,svg,png}", "assets/*.{js,css}", "assets/{inter,recursive}-*.woff2"],
        runtimeCaching: [
          {
            urlPattern: ({ url }) => {
              const base = new URL(".", self.location.href)
              if (url.origin !== base.origin || !url.pathname.startsWith(base.pathname)) return false
              try {
                return /^uploads(\/|$)/.test(decodeURIComponent(url.pathname.slice(base.pathname.length)))
              } catch {
                return true
              }
            },
            handler: "NetworkOnly",
          },
          {
            urlPattern: ({ request, url }) => request.mode === "navigate" && !/\/api(\/|$)/.test(url.pathname),
            handler: "NetworkFirst",
            options: { cacheName: "pages", networkTimeoutSeconds: 2, precacheFallback: { fallbackURL: "index.html" } },
          },
          { urlPattern: /\/themes\/[a-z0-9-]+\.css$/, handler: "StaleWhileRevalidate", options: { cacheName: "themes-v2" } },
          { urlPattern: /\/assets\/[^/]+\.woff2$/, handler: "CacheFirst", options: { cacheName: "theme-fonts", expiration: { maxEntries: 60 } } },
        ],
        importScripts: ["push.js"],
        directoryIndex: "",
        navigateFallback: null,
      },
      manifest: {
        name: "blabbrr",
        short_name: "blabbrr",
        description: "An always-on IRC client",
        display: "standalone",
        scope: "./",
        start_url: "./",
        background_color: "#10211c",
        theme_color: "#10211c",
        icons: [
          { src: "icon-192.png", sizes: "192x192", type: "image/png", purpose: "any" },
          { src: "icon-512.png", sizes: "512x512", type: "image/png", purpose: "any" },
          { src: "icon-maskable-512.png", sizes: "512x512", type: "image/png", purpose: "maskable" },
          { src: "icon.svg", sizes: "any", type: "image/svg+xml", purpose: "any" },
        ],
      },
    }),
  ],
  resolve: { alias: { "@": path.resolve(import.meta.dirname, "src") } },
  server: { host: "127.0.0.1", port: 5178, proxy: { "/api": { target: "http://127.0.0.1:7478", changeOrigin: false } } },
  build: { outDir: "dist", emptyOutDir: true, target: "es2023" },
  test: { environment: "jsdom" },
})
