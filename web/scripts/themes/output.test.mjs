import fs from "node:fs"
import path from "node:path"
import vm from "node:vm"

import { JSDOM } from "jsdom"
import { describe, expect, test } from "vitest"

import { bootScript, resumePrefix, savedScript } from "../../src/ui/theme/boot.ts"
import { textScript } from "../../src/ui/settings/textBoot.ts"
import { catalog } from "../../src/core/presentation/catalog.gen.ts"
import { chatFonts } from "../../src/core/presentation/chatFont.ts"
import { hostedFonts, themesWithTheirOwnFont } from "./compile.mjs"

const web = path.resolve(import.meta.dirname, "..", "..")
const sheets = fs.readdirSync(path.join(web, "public", "themes")).filter((name) => name.endsWith(".css"))

function page() {
  return new JSDOM(`<!doctype html><html data-theme="blabbrr"><head><meta name="color-scheme" content="light dark"></head><body></body></html>`).window.document
}

function facts(doc) {
  return {
    theme: doc.documentElement.dataset.theme,
    variation: doc.documentElement.dataset.variation ?? null,
    scheme: doc.querySelector('meta[name="color-scheme"]').getAttribute("content"),
    sheets: [...doc.querySelectorAll("link[data-theme-sheet]")].map((link) => `${link.getAttribute("href")} ${link.getAttribute("blocking")}`),
  }
}

describe("the built-in themes", () => {
  test("message changes never require reevaluating the page color scheme", () => {
    const styles = ["src/app/styles.css", "src/app/default-theme.css", ...sheets.map((name) => `public/themes/${name}`)]
    for (const name of styles) {
      const css = fs.readFileSync(path.join(web, name), "utf8")
      expect(css, `${name}: use [data-scheme] on the root so history updates cannot invalidate the entire page`).not.toMatch(/:has\([^)]*color-scheme/)
    }
  })

  test("blabbrr's own theme comes first and needs no sheet", () => {
    expect(catalog.themes[0]).toMatchObject({ id: "blabbrr", href: null, scheme: "both" })
  })

  test("every theme of qui is there, each with its sheet, and no sheet is left over", () => {
    const fromQui = catalog.themes.filter((theme) => theme.href !== null)
    expect(fromQui.length).toBeGreaterThanOrEqual(51)
    expect(new Set(catalog.themes.map((theme) => theme.id)).size).toBe(catalog.themes.length)
    expect(fromQui.map((theme) => theme.href).sort()).toEqual(sheets.map((name) => `themes/${name}`).sort())
    for (const theme of fromQui) {
      expect(theme.href).toBe(`themes/${theme.id}.css`)
      const css = fs.readFileSync(path.join(web, "public", theme.href), "utf8")
      expect(css, theme.id).toContain(`[data-theme="${theme.id}"] {`)
      for (const variation of theme.variations) {
        expect(css, theme.id).toContain(`[data-theme="${theme.id}"][data-variation="${variation.id}"] {`)
      }
    }
  })

  test("every theme can show in each mode that it offers, with a swatch for the picker", () => {
    for (const theme of catalog.themes) {
      expect(theme.swatch.light === undefined, theme.id).toBe(theme.scheme === "dark")
      expect(theme.swatch.dark === undefined, theme.id).toBe(theme.scheme === "light")
    }
  })

  test("only the themes on the list bring a text font", () => {
    const withFont = sheets.filter((name) => fs.readFileSync(path.join(web, "public", "themes", name), "utf8").includes("--font-sans:"))
    expect(withFont.map((name) => path.basename(name, ".css")).sort()).toEqual([...themesWithTheirOwnFont].sort())
  })

  test("blabbrr ships every font that a theme or the page asks it for, and no other", () => {
    const imports = [...fs.readFileSync(path.join(web, "src", "app", "fonts.ts"), "utf8").matchAll(/import "([^"]+)"/g)].map((match) => match[1])
    const shipped = new Set(
      imports.flatMap((specifier) => [...fs.readFileSync(path.join(web, "node_modules", specifier), "utf8").matchAll(/font-family: '([^']+)'/g)].map((match) => match[1])),
    )
    expect(imports.length).toBeGreaterThan(0)
    for (const family of Object.values(hostedFonts)) {
      expect(shipped, family).toContain(family)
    }
    const windowsFont = "Segoe UI Variable"
    const asked = new Set()
    for (const name of ["src/app/styles.css", ...sheets.map((sheet) => `public/themes/${sheet}`)]) {
      for (const [, stack] of fs.readFileSync(path.join(web, name), "utf8").matchAll(/--font-(?:sans|mono|brand): ([^;]+);/g)) {
        for (const [, family] of stack.matchAll(/"([^"]+ Variable)"/g)) {
          if (family !== windowsFont) asked.add(family)
        }
      }
    }
    for (const { family } of chatFonts) {
      for (const [, name] of (family ?? "").matchAll(/"([^"]+ Variable)"/g)) asked.add(name)
    }
    expect([...shipped].sort()).toEqual([...asked].sort())
  })
})

describe("the script in the page head", () => {
  const kept = JSON.stringify({
    paint: { theme: "nord", sheet: true, variation: "pink", scheme: "dark" }, choices: { size: "large" },
  })
  const opened = (address) => Object.defineProperty(page(), "baseURI", { value: address })

  test("it runs with nothing but the page and its storage, because the app is not loaded yet", () => {
    const doc = opened("https://chat.example/irc/?buffer=3&from=/elsewhere/#top")
    const asked = []
    vm.runInNewContext(bootScript(), { document: doc, localStorage: { getItem: (key) => (asked.push(key), kept) } })
    expect(asked).toEqual([resumePrefix + "https://chat.example/irc/"])
    expect(doc.documentElement.dataset.scheme).toBe("dark")
    expect(facts(doc)).toEqual({ theme: "nord", variation: "pink", scheme: "dark", sheets: ["themes/nord.css render"] })
  })

  test("the text size comes from the same record, and a record that is gone leaves both alone", () => {
    const sizes = []
    const run = (stored) => vm.runInNewContext(textScript(savedScript("choices.size")), {
      document: { baseURI: "https://chat.example/", documentElement: { dataset: { set text(size) { sizes.push(size) } } } },
      localStorage: { getItem: () => stored },
    })
    run(kept)
    run(null)
    run("{}")
    run("nonsense")
    expect(sizes).toEqual(["large"])
  })

  test("storage that is blocked or missing leaves the page as it was", () => {
    const blocked = page()
    vm.runInNewContext(bootScript(), {
      document: blocked,
      localStorage: {
        getItem: () => {
          throw new Error("storage is blocked")
        },
      },
    })
    const missing = page()
    vm.runInNewContext(bootScript(), { document: missing })
    for (const doc of [blocked, missing]) {
      expect(facts(doc)).toEqual({ theme: "blabbrr", variation: null, scheme: "light dark", sheets: [] })
    }
  })
})
