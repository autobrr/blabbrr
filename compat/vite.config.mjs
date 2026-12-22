import { resolve } from "node:path"

export default {
  configFile: false,
  logLevel: "error",
  publicDir: false,
  resolve: { alias: { "@": resolve("src") } },
  define: { "process.env.BLABBRR__VERSION": JSON.stringify(process.env.BLABBRR__VERSION) },
  ssr: { noExternal: true },
  build: {
    outDir: process.env.BLABBRR__COMPAT_OUT,
    emptyOutDir: false,
    minify: false,
    target: "esnext",
    ssr: resolve("../compat/script.mjs"),
    rolldownOptions: { output: { entryFileNames: "script.mjs" } },
  },
}
