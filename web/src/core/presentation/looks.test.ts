import { describe, expect, it } from "vitest"

import { catalog } from "./catalog.gen"
import { appearanceScopes, appearanceShare, quickScope, shownAppearance } from "./looks"

type State = Parameters<typeof appearanceScopes>[1]

const state = (appearance: Partial<State["appearance"]> = {}, edits = true): State =>
  ({ appearance: { choices: {}, own: {}, sharing: "shared", ...appearance }, support: { "shared-appearance-edits": edits } })

describe("where an appearance setting applies", () => {
  it("offers both places for each setting once an appearance is shared and can be edited", () => {
    for (const sharing of [null, "ready", "pending", "failed"] as const) expect(appearanceScopes(catalog, state({ sharing }))).toBeNull()
    expect(appearanceScopes(catalog, state({}, false))).toBeNull()
    for (const sharing of ["shared", "saved", "conflict", "saving", "unsaved"] as const) {
      const scopes = appearanceScopes(catalog, state({ sharing, own: { size: "large", variations: { catppuccin: "peach" } }, choices: { theme: "catppuccin" } }))
      expect(Object.entries(scopes ?? {}).map(([name, scope]) => [name, scope?.scope])).toEqual([
        ["theme", "shared"], ["mode", "shared"], ["accent", "device"], ["size", "device"], ["font", "shared"],
      ])
      expect(scopes?.accent?.setting).toEqual({ accent: "catppuccin" })
      expect(scopes?.theme.choices.map(({ label }) => label)).toEqual(["This device only", "Use shared default"])
    }
  })

  it("offers no accent for a theme without one and follows the theme that is tried on", () => {
    const plain = catalog.themes.find(({ variations }) => variations.length === 0)
    if (!plain) throw new Error("Every theme has accents")
    expect(appearanceScopes(catalog, state({ choices: { theme: plain.id } }))?.accent).toBeNull()
    expect(appearanceScopes(catalog, state({ choices: { theme: plain.id } }), "catppuccin")?.accent?.setting).toEqual({ accent: "catppuccin" })
  })

  it("says in the theme picker what a change there reaches", () => {
    const quick = (own: State["appearance"]["own"]) => quickScope(catalog, state({ own }), "catppuccin")
    expect(quickScope(catalog, state({}, false), "catppuccin")).toBeNull()
    expect(quick({ size: "large" })).toBe("Changes here update your shared defaults.")
    expect(quick({ mode: "dark", variations: { nord: "frost" } })).toBe("Only changes to your theme and accent apply across devices.")
    expect(quick({ theme: "nord", variations: { catppuccin: "peach" } })).toBe("Only changes to your color mode apply across devices.")
    expect(quick({ theme: "nord", mode: "dark", variations: { catppuccin: "peach" } })).toBe("Changes here stay on this device.")
  })

  it("tells a waiting save from a failed one and claims neither as shared", () => {
    expect(appearanceShare(state({ sharing: null }))).toBeNull()
    expect(appearanceShare(state({ sharing: "saving" }))).toMatchObject({ busy: true, action: null, problem: null })
    expect(appearanceShare(state({ sharing: "saving" }))?.status).not.toBeNull()
    expect(appearanceShare(state({ sharing: "unsaved" }))).toMatchObject({ busy: false, action: null, status: null })
    expect(appearanceShare(state({ sharing: "unsaved" }))?.problem).toMatch(/other devices/)
    expect(appearanceShare(state())?.hint).not.toBe(appearanceShare(state({}, false))?.hint)
  })
})

describe("the choices that this version shows", () => {
  it("names a fallback for each value that it does not know", () => {
    const shown = shownAppearance(catalog, { theme: "tomorrow", mode: "sepia", font: "future", size: "huge", variations: { catppuccin: "midnight", tomorrow: "teal" } })
    expect(shown).toEqual(shownAppearance(catalog, {}))
    expect(shown).toMatchObject({ theme: catalog.themes[0].id, mode: "system", font: "theme", size: "default" })
    expect(shown.variations).not.toHaveProperty("tomorrow")
    expect(shownAppearance(catalog, { theme: "nord", mode: "dark", font: "inter", size: "large", variations: { catppuccin: "peach" } }))
      .toMatchObject({ theme: "nord", mode: "dark", font: "inter", size: "large", variations: { catppuccin: "peach" } })
  })
})
