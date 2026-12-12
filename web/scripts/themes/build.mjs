import { execFileSync } from "node:child_process"
import fs from "node:fs"
import path from "node:path"

import descriptions from "../../themes/descriptions.json" with { type: "json" }
import { compileTheme } from "./compile.mjs"

const quiModule = "github.com/autobrr/qui"
const quiVersion = "v1.38.0-nightly.20261210.0.20261210154328-af87e0ffb89f"
const web = path.resolve(import.meta.dirname, "..", "..")
const ownTheme = path.join(web, "themes", "blabbrr.css")
const sheets = path.join(web, "public", "themes")
const defaultSheet = path.join(web, "src", "app", "default-theme.css")
const catalogFile = path.join(web, "src", "core", "presentation", "catalog.gen.ts")

function quiThemeFiles() {
  const downloaded = JSON.parse(
    execFileSync("go", ["mod", "download", "-json", `${quiModule}@${quiVersion}`], { cwd: path.resolve(web, ".."), encoding: "utf8" }),
  )
  const assets = path.join(downloaded.Dir, "internal", "themes", "assets")
  const files = [assets, path.join(assets, "premium")].flatMap((folder) =>
    fs
      .readdirSync(folder)
      .filter((name) => name.endsWith(".css"))
      .map((name) => path.join(folder, name)),
  )
  if (files.length === 0) {
    throw new Error(`no themes under ${assets}`)
  }
  return files.map((file) => ({ file, label: `${quiModule}@${quiVersion}/${path.relative(downloaded.Dir, file)}` }))
}

const own = compileTheme({ file: "themes/blabbrr.css", css: fs.readFileSync(ownTheme, "utf8"), scope: () => ":root" })
const themes = [{ ...own.entry, href: null }]
const seen = new Set([own.entry.id])

fs.rmSync(sheets, { recursive: true, force: true })
fs.mkdirSync(sheets, { recursive: true })
fs.writeFileSync(defaultSheet, own.css)

const compiled = quiThemeFiles()
  .map(({ file, label }) =>
    compileTheme({ file: label, css: fs.readFileSync(file, "utf8"), scope: (id) => `[data-theme="${id}"]` }),
  )
  .sort((a, b) => a.entry.name.localeCompare(b.entry.name, "en"))

for (const theme of compiled) {
  if (seen.has(theme.entry.id)) {
    throw new Error(`two themes share the id "${theme.entry.id}"`)
  }
  seen.add(theme.entry.id)
  fs.writeFileSync(path.join(sheets, `${theme.entry.id}.css`), theme.css)
  const description = descriptions[theme.entry.id] ?? theme.entry.description
  themes.push({ ...theme.entry, description, href: `themes/${theme.entry.id}.css` })
  if (theme.dropped.length > 0) {
    console.log(`${theme.entry.id}: left out ${theme.dropped.length} rule(s) written for qui: ${theme.dropped.map((rule) => rule.slice(0, 60)).join(" | ")}`)
  }
}

const catalog = { source: `${quiModule}@${quiVersion}`, themes }
fs.writeFileSync(
  catalogFile,
  `import type { Catalog } from "./catalog"\n\nexport const catalog: Catalog = ${JSON.stringify(catalog, null, 2)}\n`,
)
console.log(`${themes.length} themes: ${path.relative(web, sheets)}, ${path.relative(web, defaultSheet)}, ${path.relative(web, catalogFile)}`)
