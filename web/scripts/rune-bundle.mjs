import { resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { build } from "vite"

export async function bundleRune() {
  const scorer = fileURLToPath(new URL("./command-score.mjs", import.meta.resolve("cmdk")))
  const [bundle] = await build({
    configFile: false,
    logLevel: "error",
    resolve: { alias: { "@": resolve("src") } },
    build: {
      rolldownOptions: { transform: { inject: { commandScore: [scorer, "commandScore"] } } },
      lib: { entry: resolve("src/native/rune.ts"), name: "Blabbrr", formats: ["iife"] },
      target: "esnext",
      write: false,
    },
  })
  return bundle
}
