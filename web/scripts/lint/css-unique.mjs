import { readFileSync } from "node:fs"

const file = new URL("../../src/app/styles.css", import.meta.url)
const css = readFileSync(file, "utf8")
const start = css.indexOf("@layer components {")
const end = css.indexOf("\n}\n", start)
const lines = css.slice(start, end).split("\n")
const seen = new Map()
const clashes = []
lines.forEach((line, index) => {
  const match = /^ {2}(\.[a-z][\w-]*) \{$/.exec(line)
  if (match === null || lines[index - 1]?.trimEnd().endsWith(",")) {
    return
  }
  const name = match[1]
  if (seen.has(name)) {
    clashes.push(`${name} is defined on its own twice in the components layer; one component's styles will leak into the other. Rename one of them.`)
  }
  seen.set(name, true)
})
if (clashes.length > 0) {
  console.error(clashes.join("\n"))
  process.exitCode = 1
}
