import { globSync, readFileSync } from "node:fs"
import { relative, resolve, sep } from "node:path"
import { build } from "vite"
import { bundleRune } from "../rune-bundle.mjs"

const root = resolve("src/core/presentation")
function presentation(bundle) {
  const symbols = new Set()
  for (const chunk of bundle.output) {
    if (chunk.type !== "chunk") continue
    for (const [id, module] of Object.entries(chunk.modules)) {
      if (!id.startsWith(root + sep) || !module.renderedLength) continue
      const path = relative(process.cwd(), id)
      symbols.add(path)
      for (const name of module.renderedExports) symbols.add(path + "#" + name)
    }
  }
  if (symbols.size === 0) throw new Error("No presentation code in the build. Check the client entry point and Vite module paths.")
  return symbols
}

const options = { configFile: false, logLevel: "error", resolve: { alias: { "@": resolve("src") } } }
const web = presentation(await build({
  ...options,
  build: { write: false, rolldownOptions: { input: "src/app/main.tsx", external: ["virtual:pwa-register"] } },
}))
const rune = presentation(await bundleRune())
const bindings = presentation(await build({ ...options, build: { write: false, ssr: "scripts/rune.mjs" } }))

const nativeOnly = ["src/core/presentation/outdated.ts", "src/core/presentation/directMove.ts"]
const isNativeOnly = (name) => nativeOnly.includes(name.split("#")[0])

const problems = [
  ...Array.from(web).filter(isNativeOnly).map((name) => name + " belongs to the native clients. The server serves the web client, so the two always match"),
  ...Array.from(web.difference(rune).difference(bindings), (name) => name + " needs a consumer in src/native or the Rust bindings"),
  ...Array.from(rune.difference(web)).filter((name) => !isNativeOnly(name)).map((name) => name + " needs a consumer in the web client"),
]
const desktop = resolve("../native/desktop/src")
for (const file of globSync("**/*.rs", { cwd: desktop })) {
  const code = readFileSync(resolve(desktop, file), "utf8")
  if (file !== "theme.rs" && /\.selectable\s*\(/.test(code)) {
    problems.push(file + " must use selectable_text for the theme’s selection color")
  }
  if (file !== "theme.rs" && /\brune\s*::\s*(?:\{[^}]*\b)?text_input\b/.test(code)) {
    problems.push(file + " must use the themed text_input for editable selections")
  }
  if (file !== "picker.rs" && file !== "composer.rs" && /\.role\s*\(\s*"combobox"/.test(code)) {
    problems.push(file + " must use Form::picker_filter for the same keyboard navigation as web command lists")
  }
  if (file !== "confirmation.rs" && /\.role\s*\(\s*"alertdialog"/.test(code)) {
    problems.push(file + " must use Window::alert_dialog to keep the actions and focused field visible in short windows")
  }
  if (file !== "chrome.rs" && /\.role\s*\(\s*"radio(group)?"/.test(code)) {
    problems.push(file + " must use chrome::radios and chrome::radio so arrow keys move focus without changing the selection")
  }
}
if (problems.length) throw new Error("Connect shared presentation code to both clients. Keep platform details in the renderer.\n" + problems.join("\n"))
