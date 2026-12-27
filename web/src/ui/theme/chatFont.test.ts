import { describe, expect, it } from "vitest"

import { createChatFontController } from "./chatFont"

const chatFontKey = "font"

function rig({ stored }: { stored?: string } = {}) {
  const values = new Map(stored === undefined ? [] : [[chatFontKey, stored]])
  const loads: Array<{ family: string; settle: (loaded: boolean) => Promise<void> }> = []
  const watchers = new Set<() => void>()
  let state = { owner: 1, choices: { font: stored }, own: { font: stored } }
  const publish = (font: string, owner = state.owner) => {
    values.set(chatFontKey, font)
    state = { owner, choices: { font }, own: { font } }
    for (const watcher of watchers) watcher()
  }
  document.documentElement.style.removeProperty("--chat-font")
  const fonts = createChatFontController({
    document,
    source: {
      getState: () => state,
      subscribe(watcher) {
        watchers.add(watcher)
        return () => watchers.delete(watcher)
      },
      choose: ({ font = "" }) => { publish(font) },
    },
    load: (family) => new Promise((resolve) => {
      loads.push({ family, settle: async (loaded) => { resolve(loaded); await Promise.resolve(); await Promise.resolve() } })
    }),
  })
  const stop = fonts.start()
  const settle = async (index: number, loaded: boolean) => {
    const load = loads[index]
    if (load === undefined) throw new Error("no such load")
    await load.settle(loaded)
  }
  return { fonts, values, loads, settle, stop, elsewhere: publish, face: () => document.documentElement.style.getPropertyValue("--chat-font") }
}

describe("choosing a chat font", () => {
  it("starts with the theme’s font and restores a saved one", () => {
    expect(rig().face()).toBe("")
    expect(rig({ stored: "gone" }).fonts.getState().saved).toBe("theme")
    expect(rig({ stored: "fira-code" }).face()).toContain("Fira Code Variable")
  })

  it("leaves chat and the saved choice alone until the font is kept", async () => {
    const { fonts, values, settle, face } = rig({ stored: "inter" })
    const before = face()
    fonts.attempt("jetbrains-mono")
    fonts.keep()
    expect(fonts.getState()).toEqual({ saved: "inter", trial: { id: "jetbrains-mono", status: "loading" } })
    await settle(0, true)
    expect(fonts.getState().trial?.status).toBe("ready")
    expect([face(), values.get(chatFontKey)]).toEqual([before, "inter"])
    fonts.keep()
    expect(fonts.getState()).toEqual({ saved: "jetbrains-mono", trial: null })
    expect(values.get(chatFontKey)).toBe("jetbrains-mono")
    expect(face()).toContain("JetBrains Mono Variable")
    fonts.attempt("theme")
    fonts.keep()
    expect([face(), values.get(chatFontKey)]).toEqual(["", "theme"])
  })

  it("drops a cancelled, replaced or failed font", async () => {
    const { fonts, values, loads, settle } = rig({ stored: "inter" })
    fonts.attempt("fira-code")
    fonts.cancel()
    await settle(0, true)
    expect(fonts.getState()).toEqual({ saved: "inter", trial: null })
    fonts.attempt("fira-code")
    fonts.attempt("roboto-mono")
    await settle(2, true)
    await settle(1, false)
    expect(fonts.getState().trial).toEqual({ id: "roboto-mono", status: "ready" })
    fonts.attempt("source-code-pro")
    await settle(3, false)
    fonts.keep()
    expect(fonts.getState()).toEqual({ saved: "inter", trial: { id: "source-code-pro", status: "failed" } })
    fonts.attempt("source-code-pro")
    await settle(4, true)
    fonts.keep()
    expect(loads).toHaveLength(5)
    expect(values.get(chatFontKey)).toBe("source-code-pro")
  })

  it("follows a choice made in another tab", async () => {
    const { fonts, settle, stop, elsewhere } = rig()
    fonts.attempt("fira-code")
    await settle(0, true)
    elsewhere("inter")
    expect(fonts.getState()).toEqual({ saved: "inter", trial: { id: "fira-code", status: "ready" } })
    elsewhere("fira-code")
    expect(fonts.getState()).toEqual({ saved: "fira-code", trial: null })
    stop()
    elsewhere("inter")
    expect(fonts.getState().saved).toBe("fira-code")
  })

  it("goes back to the newest font when a trial is cancelled after another device changed it", async () => {
    const { fonts, settle, elsewhere, face } = rig({ stored: "inter" })
    fonts.attempt("fira-code")
    await settle(0, true)
    elsewhere("roboto-mono")
    expect(face()).toContain("Roboto Mono")
    fonts.cancel()
    expect(fonts.getState()).toEqual({ saved: "roboto-mono", trial: null })
    expect(face()).toContain("Roboto Mono")
  })

  it("drops a font that was tried when the account changes", async () => {
    const { fonts, loads, settle, elsewhere, face } = rig({ stored: "inter" })
    fonts.attempt("fira-code")
    elsewhere("theme", 2)
    await settle(0, true)
    fonts.keep()
    expect(fonts.getState()).toEqual({ saved: "theme", trial: null })
    expect([loads.length, face()]).toEqual([1, ""])
  })
})
