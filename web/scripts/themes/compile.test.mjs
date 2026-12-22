import { describe, expect, test } from "vitest"

import { compileTheme, hostedFonts, requiredVariables, slug, themesWithTheirOwnFont } from "./compile.mjs"

const colours = (value) => requiredVariables.map((name) => `  ${name}: ${value};`).join("\n")

const theme = ({ header = "@name: Night Owl", light = "", dark = "", extra = "", darkBlock = true } = {}) =>
  `/* ${header}\n */\n:root {\n${colours("#fff")}\n${light}\n}\n${darkBlock ? `.dark {\n  --background: #000;\n${dark}\n}\n` : ""}${extra}`

const compile = (css, scope = (id) => `[data-theme="${id}"]`) => compileTheme({ file: "night.css", css, scope })

describe("a theme file becomes a sheet that only its own theme switches on", () => {
  test("light values apply always, dark values when the system or the user asks for dark", () => {
    const { css, entry } = compile(theme())
    expect(entry).toMatchObject({ id: "night-owl", name: "Night Owl", scheme: "both", variations: [] })
    expect(css).toContain('[data-theme="night-owl"] {')
    expect(css).toContain('@media (prefers-color-scheme: dark) {\n    [data-theme="night-owl"]:not([data-scheme="light"]) {\n        --background: #000')
    expect(css).toContain('[data-theme="night-owl"][data-scheme="dark"] {\n    --background: #000')
    expect(entry.swatch).toEqual({
      light: { background: "#fff", foreground: "#fff", primary: "#fff", sidebar: "#fff" },
      dark: { background: "#000", foreground: "#fff", primary: "#fff", sidebar: "#fff" },
    })
  })

  test("a light-only theme has no dark rules, and a dark-only theme has only its dark values", () => {
    const light = compile(theme({ header: "@name: Paper\n * @lightOnly: true" }))
    expect(light.entry.scheme).toBe("light")
    expect(light.entry.swatch.dark).toBeUndefined()
    expect(light.css).not.toContain("prefers-color-scheme")
    expect(light.css).not.toContain("#000")

    const dark = compile(theme({ header: "@name: Ink\n * @darkOnly: true" }))
    expect(dark.entry.scheme).toBe("dark")
    expect(dark.entry.swatch.light).toBeUndefined()
    expect(dark.css).not.toContain("prefers-color-scheme")
    expect(dark.css).toContain("--background: #000")
    expect(dark.css.match(/--background:/g)).toHaveLength(1)
  })

  test("an accent colour is switched by an attribute and shown in the picker in both modes", () => {
    const { css, entry } = compile(
      theme({
        header: "@name: Wave\n * @variations: pink, green",
        light: "  --variation-pink: #f0a;\n  --variation-green: #0a0;\n  --variation-color: var(--variation-pink);\n  --primary: var(--variation-color);",
        dark: "  --variation-pink: #f9c;",
      }),
    )
    expect(css).toContain('[data-theme="wave"][data-variation="green"] {\n    --variation-color: var(--variation-green)')
    expect(entry.variations).toEqual([
      { id: "pink", light: "#f0a", dark: "#f9c" },
      { id: "green", light: "#0a0", dark: "#0a0" },
    ])
    expect(entry.swatch.light.primary).toBe("#f0a")
    expect(entry.swatch.dark.primary).toBe("#f9c")
  })

  test("rules written for another app are left out and named", () => {
    const { css, dropped } = compile(theme({ extra: "@theme inline {\n  --color-x: var(--x);\n}\nbody {\n  letter-spacing: 1px;\n}\nhtml[data-theme]  header {\n  color: red;\n}\n" }))
    expect(dropped).toEqual(["@theme inline", "body", "html[data-theme] header"])
    expect(css).not.toContain("letter-spacing")
    expect(css).not.toContain("color: red")
  })

  test("a variable that only names itself is dropped, because it would have no value", () => {
    const { css } = compile(theme({ light: "  --font-mono: var(--font-mono);" }))
    expect(css).not.toContain("--font-mono")
  })

  test("the id in the header wins over the name, and the licence lines stay on the sheet", () => {
    const { css, entry } = compile(theme({ header: "@name: Rosé Pine\n * @id: rose-pine\n * Palette from Rosé Pine (MIT)." }))
    expect(entry.id).toBe("rose-pine")
    expect(css).toContain("Palette from Rosé Pine (MIT).")
    expect(css).toContain("Compiled from night.css.")
  })

  test.each(Object.entries(hostedFonts))("%s is asked for under the name that blabbrr serves it by, with the plain name behind it", (plain, hosted) => {
    const { css } = compile(theme({ header: "@name: Phosphor", light: `  --font-sans: ${plain}, sans-serif;\n  --font-mono: '${plain}';` }))
    expect(css).toContain(`--font-sans: "${hosted}", ${plain}, sans-serif`)
    expect(css).toContain(`--font-mono: "${hosted}", '${plain}'`)
  })

  test("a font that is on the reader's own machine is left as it is", () => {
    const { css } = compile(theme({ header: "@name: Napster", light: '  --font-sans: Tahoma, "Segoe UI", sans-serif;' }))
    expect(css).toContain('--font-sans: Tahoma, "Segoe UI", sans-serif')
  })

  const fonts = { light: "  --font-sans: Poppins;\n  --font-brand: Lobster;\n  --font-mono: Hack;", dark: "  --font-sans: Outfit;\n  --font-mono: Menlo;" }

  test("a theme loses its text and name fonts in both modes, so it shows the shared ones, and keeps its code font", () => {
    const { css } = compile(theme(fonts))
    expect(css).not.toContain("--font-sans")
    expect(css).not.toContain("--font-brand")
    expect(css.match(/--font-mono: \w+/g)).toEqual(["--font-mono: Hack", "--font-mono: Menlo", "--font-mono: Menlo"])
  })

  test.each([...themesWithTheirOwnFont])("%s keeps its text font in both modes and uses it for the blabbrr name", (id) => {
    const { css } = compile(theme({ ...fonts, header: `@name: X\n * @id: ${id}` }))
    expect(css.match(/--font-sans: \w+/g)).toEqual(["--font-sans: Poppins", "--font-sans: Outfit", "--font-sans: Outfit"])
    expect(css).toContain("--font-brand: var(--font-sans)")
  })
})

describe("a broken theme file stops the build", () => {
  test.each([
    ["no name", theme({ header: "@description: nameless" }), "no @name"],
    ["a missing colour", theme().replace("  --ring: #fff;\n", ""), "lacks --ring"],
    ["no dark values and no light-only mark", theme({ darkBlock: false }), "no .dark block"],
    ["an accent with no colour", theme({ header: "@name: Wave\n * @variations: pink" }), "lacks --variation-pink"],
    ["both light-only and dark-only", theme({ header: "@name: Both\n * @lightOnly: true\n * @darkOnly: true" }), "both @lightOnly and @darkOnly"],
    ["an id that cannot be a file name", theme({ header: "@name: X\n * @id: ../etc" }), "not a usable theme id"],
    ["a colour that points at nothing", theme({ light: "  --primary: var(--nowhere);" }), "--primary does not resolve"],
  ])("%s", (_, css, message) => {
    expect(() => compile(css)).toThrow(message)
  })
})

test("a name becomes an id of lower-case letters, digits and dashes", () => {
  expect(slug("The Kyle")).toBe("the-kyle")
  expect(slug("  CS Office!! ")).toBe("cs-office")
  expect(slug("Kanagawa (Dragon)")).toBe("kanagawa-dragon")
})
