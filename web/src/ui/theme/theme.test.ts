import { afterEach, describe, expect, test, vi } from "vitest"

import { paintKey, paintStored } from "./boot"
import { catalog, type Catalog, type Theme } from "@/core/presentation"
import { choiceKey, createThemeController, readChoice, resolveTarget, type Choice, type Mode } from "./controller"

const swatch = { background: "#fff", foreground: "#000", primary: "#00f", sidebar: "#eee" }
const entry = (id: string, more: Partial<Theme> = {}): Theme => ({
  id,
  name: id,
  description: "",
  scheme: "both",
  variations: [],
  swatch: { light: swatch, dark: swatch },
  href: `themes/${id}.css`,
  ...more,
})
const small: Catalog = {
  source: "test",
  themes: [
    entry("home", { href: null }),
    entry("both"),
    entry("paper", { scheme: "light" }),
    entry("ink", { scheme: "dark" }),
    entry("wave", { variations: [{ id: "pink", light: "#f0a", dark: "#f9c" }, { id: "green", light: "#0a0", dark: "#0a0" }] }),
  ],
}

function page(): Document {
  const doc = document.implementation.createHTMLDocument("")
  const meta = doc.createElement("meta")
  meta.name = "color-scheme"
  meta.content = "light dark"
  doc.head.append(meta)
  doc.documentElement.dataset.theme = "home"
  return doc
}

function facts(doc: Document) {
  return {
    theme: doc.documentElement.dataset.theme,
    variation: doc.documentElement.dataset.variation ?? null,
    scheme: doc.querySelector('meta[name="color-scheme"]')?.getAttribute("content"),
    sheets: [...doc.querySelectorAll<HTMLLinkElement>("link[data-theme-sheet]")].map((link) => link.getAttribute("href")),
  }
}

function livePage(): Document {
  const meta = document.createElement("meta")
  meta.name = "color-scheme"
  meta.content = "light dark"
  document.head.append(meta)
  document.documentElement.dataset.theme = "home"
  return document
}

function rig(options: { stored?: Record<string, string>; dark?: boolean; storage?: "broken"; catalog?: Catalog; sheetTimeoutMs?: number; live?: boolean } = {}) {
  const doc = options.live === true ? livePage() : page()
  const values = new Map(Object.entries(options.stored ?? {}))
  const listeners = new Set<() => void>()
  const system = {
    matches: options.dark ?? false,
    addEventListener: (_: string, listener: () => void) => listeners.add(listener),
    removeEventListener: (_: string, listener: () => void) => listeners.delete(listener),
  }
  const storage =
    options.storage === "broken"
      ? {
          getItem: (): string => {
            throw new Error("storage is blocked")
          },
          setItem: (): void => {
            throw new Error("storage is blocked")
          },
        }
      : { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => void values.set(key, value) }
  const controller = createThemeController({
    document: doc,
    storage,
    systemDark: system as unknown as MediaQueryList,
    catalog: options.catalog ?? small,
    sheetTimeoutMs: options.sheetTimeoutMs,
  })
  const answer = async (theme: string, event: "load" | "error") => {
    doc.querySelector(`link[data-theme-sheet="${theme}"]`)!.dispatchEvent(new Event(event))
    await settle()
  }
  const turnSystem = (dark: boolean) => {
    system.matches = dark
    for (const listener of listeners) {
      listener()
    }
  }
  return { doc, controller, values, answer, turnSystem }
}

const settle = () => new Promise<void>((resolve) => setTimeout(resolve, 0))

afterEach(() => {
  vi.useRealTimers()
  document.head.replaceChildren()
  delete document.documentElement.dataset.scheme
  delete document.documentElement.dataset.theme
  delete document.documentElement.dataset.variation
})

describe("which theme and mode a choice gives", () => {
  const choice = (theme: string, mode: Mode = "system", variations: Choice["variations"] = {}): Choice => ({ theme, mode, variations })

  test.each([
    ["system follows a light system", "both", "system", false, "light", "light dark"],
    ["system follows a dark system", "both", "system", true, "dark", "light dark"],
    ["dark stays dark on a light system", "both", "dark", false, "dark", "dark"],
    ["light stays light on a dark system", "both", "light", true, "light", "light"],
    ["a light-only theme stays light when dark was asked for", "paper", "dark", true, "light", "light"],
    ["a dark-only theme stays dark when light was asked for", "ink", "light", false, "dark", "dark"],
  ] as const)("%s", (_, theme, mode, systemDark, scheme, meta) => {
    const target = resolveTarget(small, choice(theme, mode), null, systemDark)
    expect(target.scheme).toBe(scheme)
    expect(target.paint.scheme).toBe(meta)
  })

  test("a theme that no longer exists gives the first theme, not an empty page", () => {
    expect(resolveTarget(small, choice("deleted"), null, false).theme.id).toBe("home")
    expect(resolveTarget(small, choice("both"), "deleted", false).theme.id).toBe("home")
  })

  test("a theme with accents starts on its first accent and keeps the one that was picked", () => {
    expect(resolveTarget(small, choice("wave"), null, false).variation).toBe("pink")
    expect(resolveTarget(small, choice("wave", "system", { wave: "green" }), null, false).variation).toBe("green")
    expect(resolveTarget(small, choice("wave", "system", { wave: "teal" }), null, false).variation).toBe("pink")
    expect(resolveTarget(small, choice("both", "system", { wave: "green" }), null, false).variation).toBeNull()
  })

  test.each([null, "", "nope", "[]", "42", '"both"', "{}", '{"theme":7,"mode":"neon","variations":"x"}', '{"theme":"both","variations":{"wave":"teal","gone":"pink","both":5}}'])(
    "stored text %j never breaks the reader and never names an unknown theme",
    (stored) => {
      const read = readChoice(small, stored)
      expect(small.themes.some((theme) => theme.id === read.theme)).toBe(true)
      expect(["system", "light", "dark"]).toContain(read.mode)
      expect(read.variations).toEqual({})
    },
  )
})

describe("the controller", () => {
  test("a new theme shows only once its sheet has loaded", async () => {
    const { doc, controller, values, answer } = rig()
    controller.start()
    controller.choose({ theme: "both", mode: "dark" })
    expect(facts(doc)).toMatchObject({ theme: "home", sheets: ["themes/both.css"] })
    expect(controller.getState().loading).toBe("both")
    await answer("both", "load")
    expect(facts(doc)).toMatchObject({ theme: "both", scheme: "dark" })
    expect(controller.getState()).toMatchObject({ loading: null, failed: null, scheme: "dark" })
    expect(JSON.parse(values.get(paintKey) ?? "")).toEqual({ theme: "both", sheet: true, variation: null, scheme: "dark" })
    expect(JSON.parse(values.get(choiceKey) ?? "")).toMatchObject({ theme: "both", mode: "dark" })
  })

  test("a slow sheet that arrives after a newer choice does not take the page back", async () => {
    const { doc, controller, answer } = rig()
    controller.start()
    controller.choose({ theme: "both" })
    controller.choose({ theme: "paper" })
    await answer("paper", "load")
    expect(facts(doc).theme).toBe("paper")
    await answer("both", "load")
    expect(facts(doc).theme).toBe("paper")
    expect(controller.getState().shown.id).toBe("paper")
  })

  test("a sheet that fails keeps the theme on screen, says which one failed, and can be tried again", async () => {
    const { doc, controller, answer } = rig()
    controller.start()
    controller.choose({ theme: "both" })
    await answer("both", "error")
    expect(facts(doc)).toMatchObject({ theme: "home", sheets: [] })
    expect(controller.getState()).toMatchObject({ failed: "both", loading: null })
    expect(controller.getState().shown.id).toBe("home")
    controller.choose({ theme: "both" })
    await answer("both", "load")
    expect(facts(doc).theme).toBe("both")
    expect(controller.getState().failed).toBeNull()
  })

  test("a failed choice ends the preview and preserves the last usable theme across reloads", async () => {
    const { controller, answer, values, doc } = rig()
    controller.start()
    controller.choose({ theme: "both", mode: "dark" })
    await answer("both", "load")
    const saved = new Map(values)
    controller.preview("paper")
    await answer("paper", "load")
    controller.choose({ theme: "ink" })
    await answer("ink", "error")
    expect(facts(doc)).toMatchObject({ theme: "both", scheme: "dark" })
    expect(controller.getState()).toMatchObject({ failed: "ink", chosen: { id: "both" }, shown: { id: "both" } })
    expect(values).toEqual(saved)
    const reload = rig({ stored: Object.fromEntries(values) })
    reload.controller.start()
    await reload.answer("both", "load")
    expect(facts(reload.doc)).toMatchObject({ theme: "both", scheme: "dark" })
  })

  test("a sheet finishing after a system change uses the current scheme for accents", async () => {
    const { controller, turnSystem, answer } = rig()
    controller.start()
    controller.preview("wave")
    turnSystem(true)
    await answer("wave", "load")
    expect(controller.getState()).toMatchObject({ shown: { id: "wave" }, scheme: "dark", system: "dark" })
  })

  test("saving a theme while previewing another keeps first paint in sync", async () => {
    const { controller, values, answer, doc } = rig()
    controller.start()
    controller.choose({ theme: "both" })
    controller.preview("paper")
    await answer("paper", "load")
    await answer("both", "load")
    expect(facts(doc).theme).toBe("paper")
    expect(JSON.parse(values.get(paintKey) ?? "")).toMatchObject({ theme: "both" })
    controller.choose({ mode: "dark" })
    expect(JSON.parse(values.get(paintKey) ?? "")).toMatchObject({ theme: "both", scheme: "dark" })
    controller.preview(null)
    expect(facts(doc)).toMatchObject({ theme: "both", scheme: "dark" })
  })

  test.each(["load", "error"] as const)("a mode change survives a delayed theme %s", async (event) => {
    const { controller, values, answer } = rig()
    controller.start()
    controller.choose({ theme: "both" })
    controller.choose({ mode: "dark" })
    await answer("both", event)
    const theme = event === "load" ? "both" : "home"
    expect(JSON.parse(values.get(choiceKey) ?? "")).toMatchObject({ theme, mode: "dark" })
    expect(controller.getState()).toMatchObject({ scheme: "dark", shown: { id: theme } })
  })

  test("a failed preview cannot obscure a choice that finishes later", async () => {
    const { controller, answer, doc } = rig()
    controller.start()
    controller.choose({ theme: "both" })
    controller.preview("paper")
    await answer("paper", "error")
    await answer("both", "load")
    expect(facts(doc)).toMatchObject({ theme: "both", sheets: ["themes/both.css"] })
    expect(controller.getState()).toMatchObject({ chosen: { id: "both" }, shown: { id: "both" }, loading: null })
  })

  test("a sheet that never answers is given up on", async () => {
    vi.useFakeTimers()
    const { doc, controller } = rig({ sheetTimeoutMs: 500 })
    controller.start()
    controller.choose({ theme: "both" })
    await vi.advanceTimersByTimeAsync(499)
    expect(controller.getState().loading).toBe("both")
    await vi.advanceTimersByTimeAsync(2)
    expect(controller.getState()).toMatchObject({ failed: "both", loading: null })
    expect(facts(doc).theme).toBe("home")
  })

  test("trying a theme on changes the page and not what is kept", async () => {
    const { doc, controller, values, answer } = rig()
    controller.start()
    const kept = values.get(paintKey)
    controller.preview("paper")
    await answer("paper", "load")
    expect(facts(doc)).toMatchObject({ theme: "paper", scheme: "light" })
    expect(controller.getState()).toMatchObject({ chosen: { id: "home" }, shown: { id: "paper" } })
    expect(values.get(paintKey)).toBe(kept)
    expect(values.has(choiceKey)).toBe(false)
    controller.preview(null)
    expect(facts(doc)).toMatchObject({ theme: "home", scheme: "light dark" })
  })

  test("trying on the theme that is already kept is no try-on, so a change of mode is still written for the next page load", () => {
    const { controller, values } = rig()
    controller.start()
    controller.preview("home")
    controller.choose({ mode: "dark" })
    expect(JSON.parse(values.get(paintKey) ?? "")).toMatchObject({ theme: "home", scheme: "dark" })
  })

  test("keeping a theme while another one is tried on ends the try-on", async () => {
    const { doc, controller, answer } = rig()
    controller.start()
    controller.preview("paper")
    await answer("paper", "load")
    controller.choose({ theme: "ink" })
    await answer("ink", "load")
    expect(facts(doc).theme).toBe("ink")
    expect(controller.getState()).toMatchObject({ chosen: { id: "ink" }, shown: { id: "ink" } })
  })

  test("a choice made in another tab shows here, until the controller is stopped", async () => {
    const { doc, controller, answer } = rig({ live: true })
    const another = (theme: string) => window.dispatchEvent(new StorageEvent("storage", { key: choiceKey, newValue: JSON.stringify({ theme, mode: "system", variations: {} }) }))
    const stop = controller.start()
    another("ink")
    await answer("ink", "load")
    expect(facts(doc)).toMatchObject({ theme: "ink", scheme: "dark" })
    window.dispatchEvent(new StorageEvent("storage", { key: "something-else", newValue: JSON.stringify({ theme: "paper" }) }))
    expect(controller.getState().chosen.id).toBe("ink")
    stop()
    another("home")
    expect(facts(doc).theme).toBe("ink")
  })

  test("a theme that was already loaded shows at once the second time", async () => {
    const { doc, controller, answer } = rig()
    controller.start()
    controller.preview("both")
    await answer("both", "load")
    controller.preview(null)
    controller.preview("both")
    expect(facts(doc).theme).toBe("both")
    expect(facts(doc).sheets).toEqual(["themes/both.css"])
  })

  test("an accent is kept per theme", async () => {
    const { doc, controller, values, answer } = rig()
    controller.start()
    controller.choose({ theme: "wave" })
    await answer("wave", "load")
    expect(facts(doc).variation).toBe("pink")
    controller.choose({ variation: "green" })
    expect(facts(doc).variation).toBe("green")
    controller.choose({ variation: "teal" })
    expect(facts(doc).variation).toBe("green")
    controller.choose({ theme: "home" })
    expect(facts(doc).variation).toBeNull()
    expect(JSON.parse(values.get(choiceKey) ?? "")).toMatchObject({ theme: "home", variations: { wave: "green" } })
  })

  test("blocked storage does not stop a theme from showing", async () => {
    const { doc, controller, answer } = rig({ storage: "broken" })
    controller.start()
    controller.choose({ theme: "ink" })
    await answer("ink", "load")
    expect(facts(doc)).toMatchObject({ theme: "ink", scheme: "dark" })
  })

  test("the system turning dark changes the reported mode only while following the system", () => {
    const { controller, turnSystem } = rig()
    controller.start()
    turnSystem(true)
    expect(controller.getState()).toMatchObject({ scheme: "dark", system: "dark" })
    controller.choose({ mode: "light" })
    turnSystem(false)
    turnSystem(true)
    expect(controller.getState()).toMatchObject({ scheme: "light", system: "dark" })
  })

  test("after stop, a late sheet changes nothing", async () => {
    const { doc, controller, answer } = rig()
    const stop = controller.start()
    controller.choose({ theme: "both" })
    stop()
    await answer("both", "load")
    expect(facts(doc).theme).toBe("home")
  })

  test("starting from a stored choice adopts the sheet that the page head already asked for", async () => {
    const stored = { [choiceKey]: JSON.stringify({ theme: "both", mode: "light", variations: {} }) }
    const { doc, controller, answer } = rig({ stored })
    paintStored(doc, JSON.stringify({ theme: "both", sheet: true, variation: null, scheme: "light" }))
    controller.start()
    expect(facts(doc).sheets).toEqual(["themes/both.css"])
    await answer("both", "load")
    expect(facts(doc)).toMatchObject({ theme: "both", scheme: "light", sheets: ["themes/both.css"] })
  })
})

describe("the script in the page head", () => {
  test("it shows what the controller would show, for every theme, mode and system setting", async () => {
    for (const theme of catalog.themes) {
      for (const mode of ["system", "light", "dark"] as const) {
        const variation = theme.variations.at(-1)?.id
        const stored = { [choiceKey]: JSON.stringify({ theme: theme.id, mode, variations: variation === undefined ? {} : { [theme.id]: variation } }) }
        const live = rig({ stored, catalog })
        live.controller.start()
        if (theme.href !== null) {
          await live.answer(theme.id, "load")
        }
        const fresh = page()
        paintStored(fresh, live.values.get(paintKey) ?? null)
        const expected = facts(live.doc)
        expect(facts(fresh), `${theme.id} ${mode}`).toEqual(expected)
        expect(live.doc.documentElement.dataset.scheme).toBe(expected.scheme)
        expect(fresh.documentElement.dataset.scheme ?? "light dark").toBe(expected.scheme)
      }
    }
  })

  test.each([
    "",
    "null",
    "not json",
    "[1,2]",
    '{"theme":"../../evil","sheet":true}',
    '{"theme":"a b","sheet":true}',
    '{"theme":"x\\"><script>","sheet":true}',
    '{"theme":5,"variation":7,"scheme":"neon"}',
    '{"variation":"<b>","scheme":"light dark"}',
  ])("stored text %j changes nothing", (stored) => {
    const doc = page()
    paintStored(doc, stored)
    expect(facts(doc)).toEqual({ theme: "home", variation: null, scheme: "light dark", sheets: [] })
  })
})
