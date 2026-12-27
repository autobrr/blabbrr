import { transformStyleAttribute } from "lightningcss"
import postcss from "postcss"
import valueParser from "postcss-value-parser"

import { roomColors } from "./rooms.mjs"

export const requiredVariables = [
  "--background",
  "--foreground",
  "--card",
  "--card-foreground",
  "--popover",
  "--popover-foreground",
  "--primary",
  "--primary-foreground",
  "--secondary",
  "--secondary-foreground",
  "--muted",
  "--muted-foreground",
  "--accent",
  "--accent-foreground",
  "--destructive",
  "--destructive-foreground",
  "--success",
  "--warning",
  "--info",
  "--border",
  "--input",
  "--ring",
  "--sidebar",
  "--sidebar-foreground",
  "--sidebar-primary",
  "--sidebar-primary-foreground",
  "--sidebar-accent",
  "--sidebar-accent-foreground",
  "--sidebar-border",
  "--sidebar-ring",
]

export const hostedFonts = {
  "Inter": "Inter Variable",
  "JetBrains Mono": "JetBrains Mono Variable",
  "Fira Code": "Fira Code Variable",
  "Roboto Mono": "Roboto Mono Variable",
  "Source Code Pro": "Source Code Pro Variable",
}

export const themesWithTheirOwnFont = new Set([
  "cs-office",
  "napster",
  "perpetuity",
  "phosphor",
  "spreadsheet",
  "spreadsheet-classic",
  "the-matrix",
])

export const swatchVariables = ["--background", "--foreground", "--primary", "--sidebar"]

const fontVariables = new Set(["--font-sans", "--font-mono"])
const lightOverride = `:not([data-scheme="light"])`
const darkOverride = `[data-scheme="dark"]`
const maxReferenceDepth = 10

export function slug(name) {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
}

export function compileTheme({ file, css, scope }) {
  const fail = (message) => {
    throw new Error(`${file}: ${message}`)
  }
  const root = postcss.parse(css, { from: file })
  const header = root.first?.type === "comment" ? root.first.text : ""
  const meta = readHeader(header)
  if (!meta.name) {
    fail("the header comment has no @name")
  }
  const id = meta.id ?? slug(meta.name)
  if (!/^[a-z0-9][a-z0-9-]*$/.test(id)) {
    fail(`"${id}" is not a usable theme id`)
  }
  if (meta.lightOnly && meta.darkOnly) {
    fail("a theme cannot be both @lightOnly and @darkOnly")
  }

  const ownFont = themesWithTheirOwnFont.has(id)
  const light = new Map(ownFont ? [["--font-brand", "var(--font-sans)"]] : [])
  const dark = new Map()
  const dropped = []
  for (const node of root.nodes) {
    if (node.type === "comment") {
      continue
    }
    const block = node.type === "rule" ? { ":root": light, ".dark": dark }[node.selector.trim()] : undefined
    if (block === undefined) {
      dropped.push(node.type === "atrule" ? `@${node.name} ${node.params}`.trim() : node.selector.replace(/\s+/g, " "))
      continue
    }
    for (const declaration of node.nodes) {
      if (declaration.type !== "decl" || !declaration.prop.startsWith("--")) {
        continue
      }
      const value = declaration.value.trim()
      if (value === `var(${declaration.prop})`) {
        continue
      }
      if (declaration.prop === "--font-brand" || (declaration.prop === "--font-sans" && !ownFont)) {
        continue
      }
      block.set(declaration.prop, fontVariables.has(declaration.prop) ? hostFonts(value) : value)
    }
  }

  const missing = requiredVariables.filter((name) => !light.has(name))
  if (missing.length > 0) {
    fail(`the :root block lacks ${missing.join(", ")}`)
  }
  if (dark.size === 0 && !meta.lightOnly) {
    fail("there is no .dark block, and the theme is not marked @lightOnly")
  }
  const variations = meta.variations ?? []
  for (const variation of variations) {
    if (!/^[a-z0-9-]+$/.test(variation)) {
      fail(`"${variation}" is not a usable variation name`)
    }
    if (!light.has(`--variation-${variation}`)) {
      fail(`the :root block lacks --variation-${variation}`)
    }
  }

  const scheme = meta.lightOnly ? "light" : meta.darkOnly ? "dark" : "both"
  const selector = scope(id)
  const merged = new Map([...light, ...dark])
  const palettes = { light, dark: merged }
  for (const [mode, palette] of Object.entries(palettes)) {
    if (scheme !== "both" && scheme !== mode) continue
    const colors = roomColors(resolve(palette, "--sidebar"), resolve(palette, "--sidebar-foreground"))
    for (const [name, value] of Object.entries(colors)) {
      palette.set(name, value)
      if (mode === "dark") dark.set(name, value)
    }
  }
  const swatch = (palette) =>
    Object.fromEntries(
      swatchVariables.map((name) => {
        const color = resolve(palette, name)
        if (color === undefined) {
          fail(`${name} does not resolve to a colour`)
        }
        return [name.slice(2), color]
      }),
    )

  const sheet = postcss.root()
  sheet.append(postcss.comment({ text: `${header.trim()}\n * Compiled from ${file}.` }))
  const rule = (selector, declarations) => {
    const node = postcss.rule({ selector })
    for (const [prop, value] of declarations) {
      node.append(postcss.decl({ prop, value }))
    }
    return node
  }
  if (scheme === "dark") {
    sheet.append(rule(selector, merged))
  } else {
    sheet.append(rule(selector, light))
  }
  if (scheme === "both") {
    if (variations.length > 0) dark.delete("--variation-color")
    const media = postcss.atRule({ name: "media", params: "(prefers-color-scheme: dark)" })
    media.append(rule(`${selector}${lightOverride}`, dark))
    sheet.append(media)
    sheet.append(rule(`${selector}${darkOverride}`, dark))
  }
  for (const variation of variations) {
    sheet.append(rule(`${selector}[data-variation="${variation}"]`, [["--variation-color", `var(--variation-${variation})`]]))
  }

  return {
    css: sheet.toString() + "\n",
    dropped,
    entry: {
      id,
      name: meta.name,
      description: meta.description ?? "",
      scheme,
      variations: variations.map((name) => ({
        id: name,
        light: resolve(light, `--variation-${name}`),
        dark: resolve(merged, `--variation-${name}`),
      })),
      swatch: {
        ...(scheme === "dark" ? {} : { light: swatch(palettes.light) }),
        ...(scheme === "light" ? {} : { dark: swatch(palettes.dark) }),
      },
    },
  }
}

function readHeader(text) {
  const meta = {}
  for (const [, key, raw] of text.matchAll(/@(\w+):[ \t]*([^\n]*)/g)) {
    const value = raw.replace(/\*+\s*$/, "").trim()
    if (key === "variations") {
      meta.variations = value
        .split(",")
        .map((name) => name.trim())
        .filter(Boolean)
    } else if (key === "lightOnly" || key === "darkOnly") {
      meta[key] = value === "true"
    } else {
      meta[key] = value
    }
  }
  return meta
}

export function fontNames(value) {
  const families = []
  let current = []
  for (const node of valueParser(value).nodes) {
    if (node.type === "div" && node.value === ",") {
      families.push(current)
      current = []
    } else {
      current.push(node)
    }
  }
  families.push(current)
  return families.map((nodes) => ({
    name: nodes.length === 1 && nodes[0].type === "string" ? nodes[0].value : valueParser.stringify(nodes).trim(),
    text: valueParser.stringify(nodes).trim(),
  }))
}

function hostFonts(value) {
  const names = fontNames(value)
  const present = new Set(names.map((family) => family.name))
  return names
    .flatMap((family) => {
      const hosted = hostedFonts[family.name]
      return hosted !== undefined && !present.has(hosted) ? [`"${hosted}"`, family.text] : [family.text]
    })
    .join(", ")
}

function resolve(palette, name) {
  let value = palette.get(name)
  for (let depth = 0; depth < maxReferenceDepth && value !== undefined; depth++) {
    const reference = /^var\((--[\w-]+)\)$/.exec(value)
    if (reference === null) {
      return value
    }
    value = palette.get(reference[1])
  }
  return undefined
}

function shadowLayers(value) {
  const length = ({ value: dimension }) => {
    if (dimension?.unit === "px") return [dimension.value, 0]
    if (dimension?.unit === "rem") return [0, dimension.value]
    throw new Error("Unsupported shadow length in " + value)
  }
  const ink = color => {
    if (color.type === "rgb") return "#" + [color.r, color.g, color.b].map(n => n.toString(16).padStart(2, "0")).join("")
    if (color.type === "oklch") return `oklch(${color.l} ${color.c} ${color.h})`
    throw new Error("Unsupported shadow color in " + value)
  }
  let layers
  transformStyleAttribute({
    code: Buffer.from("box-shadow:" + value),
    visitor: { Declaration(declaration) {
      if (declaration.property === "box-shadow") layers = declaration.value
    } },
  })
  if (!Array.isArray(layers)) throw new Error("Unsupported box shadow " + value)
  return layers.map(({ xOffset, yOffset, blur, spread, color, inset }) => ({
    lengths: [xOffset, yOffset, blur, spread].map(length), color: ink(color), alpha: color.alpha, inset,
  }))
}

export function renderedPalettes(theme, file, css, defaults, nativeFonts) {
  const sheet = postcss.parse(css, { from: file })
  const base = new Map()
  const dark = new Map()
  sheet.walkRules((rule) => {
    if (rule.selector.includes("[data-variation=")) return
    const values = rule.parent.type === "atrule" || rule.selector.includes(darkOverride) ? dark : base
    rule.walkDecls(/^--/, ({ prop, value }) => values.set(prop, value.trim()))
  })
  return Object.fromEntries(Object.keys(theme.swatch).map((mode) => {
    const values = mode === "light" ? base : new Map([...base, ...dark])
    if (theme.variations.length > 0) values.set("--variation-color", "variation")
    const colors = [...requiredVariables, "--room-read", "--room-unread", "--room-detail"].map((name) => {
      const color = resolve(values, name)
      if (!color || !/^(?:#[a-fA-F0-9]{6}|oklch\([.\d]+ [.\d]+ [.\d]+\)|variation)$/.test(color)) {
        throw new Error(`${file}: add support for ${name} (${String(color)}) in native/desktop/src/theme.rs`)
      }
      return [name.slice(2), color]
    })
    const radius = resolve(values, "--radius") ?? defaults.get("--radius")
    if (!radius || !/^[\d.]+rem$/.test(radius) || !Number.isFinite(Number(radius.slice(0, -3)))) {
      throw new Error(`${file}: set --radius in rem for ${mode} or extend the native theme compiler`)
    }
    const shadow = name => {
      try {
        return shadowLayers(resolve(values, name) ?? defaults.get(name))
      } catch (cause) {
        throw new Error(`${file}: cannot render ${name} for ${mode}`, { cause })
      }
    }
    const families = (name) => fontNames(resolve(values, name) ?? defaults.get(name))
    return [mode, {
      ...Object.fromEntries(colors), radius: Number.parseFloat(radius),
      shadows: { md: shadow("--shadow-md"), lg: shadow("--shadow-lg") },
      sans: nativeFonts(families("--font-sans")), mono: nativeFonts(families("--font-mono")),
      brand: nativeFonts(families("--font-brand").slice(0, 1)).replaceAll('"', ""),
    }]
  }))
}
