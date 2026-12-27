import { readFileSync, readdirSync, statSync } from "node:fs"
import { dirname, join, normalize } from "node:path"

const repo = "https://github.com/autobrr/blabbrr"
const guides = readdirSync("docs", { recursive: true }).filter((name) => name.endsWith(".md")).map((name) => "docs/" + name)

function markdown(file) {
  return readFileSync(file, "utf8").replace(/^ *(```|~~~).*?^ *\1 *$/gms, "")
}

function headings(text) {
  const ids = new Set()
  for (const [, title] of text.matchAll(/^#{1,6} +(.+)$/gm)) {
    const slug = title.trim().toLowerCase().replace(/[^\p{L}\p{N}_ -]/gu, "").replaceAll(" ", "-")
    let id = slug
    for (let n = 1; ids.has(id); n++) id = slug + "-" + n
    ids.add(id)
  }
  return ids
}

function check(source, href) {
  const [location, anchor] = href.split("#")
  const path = location.split("?")[0]
  let target
  if (path === repo || path === repo + "/") {
    target = "README.md"
  } else if (path.startsWith(repo + "/blob/main/")) {
    target = normalize(path.slice((repo + "/blob/main/").length))
  } else if (/^\w+:|^\/\//.test(path)) {
    return
  } else if (source.endsWith(".html")) {
    target = !path ? source : join(path.startsWith("/") ? "site" : dirname(source), path)
    if (target.endsWith("/")) target += "index.html"
  } else {
    target = !path ? source : join(path.startsWith("/") ? "." : dirname(source), path)
  }

  if (target.startsWith("/") || target.startsWith("../") || !statSync(target, { throwIfNoEntry: false })?.isFile()) {
    console.error(source + ": missing file for " + href)
    process.exitCode = 1
  } else if (anchor) {
    const ids = target.endsWith(".html")
      ? new Set(Array.from(readFileSync(target, "utf8").matchAll(/\bid="([^"]+)"/g), (match) => match[1]))
      : headings(markdown(target))
    if (!ids.has(decodeURIComponent(anchor))) {
      console.error(source + ": missing section for " + href)
      process.exitCode = 1
    }
  }
}

const rootInstructions = "AGENTS.md"
for (const [, path] of markdown(rootInstructions).matchAll(/`((?:[\w.-]+\/)+[\w.-]*)`/g)) {
  if (!statSync(path, { throwIfNoEntry: false })) {
    console.error(rootInstructions + ": missing path " + path)
    process.exitCode = 1
  }
}

for (const file of ["README.md", rootInstructions, ...guides]) {
  for (const [, href] of markdown(file).matchAll(/\]\(([^\s)]+)/g)) check(file, href)
}
for (const file of ["site/index.html", "site/privacy/index.html"]) {
  for (const [, href] of readFileSync(file, "utf8").matchAll(/\bhref=["']([^"']+)["']/g)) check(file, href)
}
