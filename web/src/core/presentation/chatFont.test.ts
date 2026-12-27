import { describe, expect, it } from "vitest"

import { message } from "@/protocol"

import { chatFontFor, chatFontPanel, chatFonts, type FontTrial } from "./chatFont"
import { fontPreview } from "./fontPreview"
import { sections } from "./layout"
import { settingsSummaries } from "./settings"
import { defaultPreferences } from "@/protocol"

const line = (id: number, kind = "message", more = {}) => message.parse({ id, buffer: 3, ts: id, nick: "ash", kind, text: `Line ${id}`, ...more })

describe("the chat font", () => {
  it("offers the six choices in order and reads an unknown one as the theme’s", () => {
    expect(chatFonts.map((font) => font.name)).toEqual(["Theme default", "Inter", "JetBrains Mono", "Fira Code", "Roboto Mono", "Source Code Pro"])
    for (const id of [undefined, null, 4, "comic-sans"]) expect(chatFontFor(id).id).toBe("theme")
  })

  it("shows a font only once it loads and offers to keep only that one", () => {
    const facts = (trial: FontTrial | null) => {
      const { selected, shown, trying, ready, problem } = chatFontPanel("inter", trial)
      return { selected, shown, trying, ready, problem }
    }
    const idle = { selected: "inter", shown: "inter", trying: false, ready: false, problem: null }
    expect(facts(null)).toEqual(idle)
    expect(facts({ id: "inter", status: "ready" })).toEqual(idle)
    expect(facts({ id: "fira-code", status: "loading" })).toEqual({ ...idle, selected: "fira-code", trying: true })
    expect(facts({ id: "fira-code", status: "ready" })).toEqual({ ...idle, selected: "fira-code", shown: "fira-code", trying: true, ready: true })
    expect(facts({ id: "fira-code", status: "failed" })).toEqual({ ...idle, problem: "Couldn’t load Fira Code. Your font hasn’t changed." })
  })
})

describe("the lines beneath the choices", () => {
  it("are the last messages of the open conversation under ids of their own", () => {
    const loaded = [line(1), line(2), line(3, "action"), line(4, "join"), line(5, "notice")]
    const shown = fontPreview(loaded, 0)
    expect(shown.map((message) => message.text)).toEqual(["Line 3", "Line 5"])
    expect(new Set([...shown, ...loaded].map((message) => message.id)).size).toBe(loaded.length + shown.length)
    expect(shown.every((message) => Number.isSafeInteger(message.id))).toBe(true)
  })

  it("are samples while no message has loaded", () => {
    const samples = fontPreview([], 1_000_000)
    expect(samples.length).toBeGreaterThan(1)
    expect(fontPreview([line(1, "join")], 1_000_000)).toEqual(samples)
    expect(samples.every((message) => message.ts <= 1_000_000)).toBe(true)
  })
})

it("sums up the look under Appearance and leaves the text size out of Interface", () => {
  const summaries = (look: Parameters<typeof settingsSummaries>[1]) => settingsSummaries({ preferences: defaultPreferences, networks: [], username: null }, look, 0, "off")
  expect(sections.map((section) => section.id).slice(0, 3)).toEqual(["chat", "appearance", "interface"])
  expect(summaries({ theme: "Meridian", font: "theme", size: "default" }).appearance).toBe("Meridian. Default text.")
  const chosen = summaries({ theme: "Meridian", font: "jetbrains-mono", size: "large" })
  expect(chosen.appearance).toBe("Meridian. Chat in JetBrains Mono. Large text.")
  expect(chosen.interface).not.toMatch(/text/)
  expect(summaries({ theme: null, font: "theme", size: "small" }).appearance).toBe("Small text.")
})
