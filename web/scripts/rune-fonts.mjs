import { readFile, writeFile } from "node:fs/promises"
import { resolve } from "node:path"
import postcss from "postcss"

const families = {
  "Recursive Variable": "Recursive Sans Linear Light",
  "Montserrat Variable": "Montserrat Thin",
  "Outfit Variable": "Outfit Thin",
  "Fira Code Variable": "Fira Code Light",
  "Source Code Pro Variable": "Source Code Pro ExtraLight",
}

export async function embedFonts(output) {
  const styles = await readFile("src/app/fonts.ts", "utf8")
  const fonts = new Set()
  const licenses = new Set()
  const hosted = new Map()
  for (const line of styles.trim().split("\n")) {
    const sheet = line.trim().match(/^import "((@fontsource(?:-variable)?\/[^/]+)\/[^/]+\.css)"$/)
    if (!sheet) throw new Error("Unsupported font import in fonts.ts: " + line)
    const file = new URL(import.meta.resolve(sheet[1]))
    const pkg = sheet[2]
    licenses.add(pkg + "/LICENSE")
    const faces = postcss.parse(await readFile(file, "utf8"))
    faces.walkAtRules("font-face", (rule) => {
      const fields = Object.fromEntries(rule.nodes.map(({ prop, value }) => [prop, value]))
      const url = fields.src.match(/url\(\.\/(files\/[\w.-]+\.woff2)\)/)?.[1]
      if (!url) throw new Error("Missing WOFF2 in " + file)
      const alias = fields["font-family"].replaceAll(/['"]/g, "")
      hosted.set(alias, families[alias] ?? alias.replace(/ Variable$/, ""))
      fonts.add(pkg + "/" + url)
    })
  }
  if (!fonts.size) throw new Error("No web fonts to embed")
  const include = (path) => 'concat!(env!("CARGO_MANIFEST_DIR"), "/../../web/node_modules/' + path + '")'
  await writeFile(resolve(output, "../fonts.txt"), [...fonts].join("\n"))
  const files = [...fonts].map((_, index) => `include_bytes!(concat!(env!("OUT_DIR"), "/font-${index}"))`)
  const notices = [...licenses].map((path) => "include_str!(" + include(path) + ")")
  await writeFile(resolve(output, "../fonts.rs"), [
    "pub const FONTS: &[&[u8]] = &[", ...files.map((file) => file + ","), "];",
    "pub const LICENSES: &str = concat!(" + notices.join(', "\\n", ') + ");",
  ].join("\n"))

  const mac = process.env.CARGO_CFG_TARGET_OS === "macos"
  const sans = mac ? "System Font" : "Liberation Sans"
  const mono = mac ? "Menlo" : "Liberation Mono"
  const platform = { "ui-monospace": mono }
  if (mac) Object.assign(platform, { "-apple-system": sans, "ui-sans-serif": sans })
  if (!mac) Object.assign(platform, { Arial: sans, "Courier New": mono })
  return (names) => {
    if (mac && platform[names[0].name] === sans) return sans
    return names.map(({ name, text }) => {
      const alias = hosted.get(name) ?? platform[name]
      return alias ? JSON.stringify(alias) : text
    }).join(", ")
  }
}
