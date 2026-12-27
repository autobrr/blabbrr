import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { createSession } from "@/core/session"
import { createApi } from "@/core/transport"

import { appearanceStore, followTextSize } from "./appearance"

const prefix = "blabbrr.appearance:"

beforeEach(() => { localStorage.clear() })
afterEach(() => { vi.restoreAllMocks() })

describe("the saved appearance of a browser", () => {
  it("retires the older choices and leaves them for an older version", () => {
    localStorage.setItem("snug.theme", JSON.stringify({ theme: "nord", mode: "dark", variations: { catppuccin: "peach" } }))
    localStorage.setItem("snug.text", '"large"')
    localStorage.setItem("blabbrr.chatFont", "inter")
    const store = appearanceStore(window)
    expect(store.read("legacy")).toEqual({
      choices: { theme: "nord", mode: "dark", variations: { catppuccin: "peach" }, font: "inter", size: "large" },
    })
    const older = Object.fromEntries(Object.entries(localStorage))
    store.write("legacy", "retired")
    expect(Object.fromEntries(Object.entries(localStorage))).toEqual({ ...older, [prefix + "legacy"]: '"retired"' })
    expect(appearanceStore(window).read("legacy")).toBe("retired")
  })

  it("removes the older choices when there is no space to retire them", () => {
    localStorage.setItem("snug.text", '"large"')
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError") })
    appearanceStore(window).write("legacy", "retired")
    full.mockRestore()
    expect(appearanceStore(window).read("legacy")).toBeNull()
  })

  it.each([
    ["defaults", JSON.stringify({ theme: "blabbrr", mode: "system", variations: {} }), '"default"', "theme"],
    ["damaged values", "{", "{", null],
    ["other types", "7", "7", null],
    ["nothing", null, null, null],
  ])("finds no older appearance in %s", (_, theme, text, font) => {
    for (const [key, value] of [["snug.theme", theme], ["snug.text", text], ["blabbrr.chatFont", font]] as const) {
      if (value !== null) localStorage.setItem(key, value)
    }
    expect(appearanceStore(window).read("legacy")).toBeNull()
  })

  it("keeps an older theme that this version no longer has", () => {
    localStorage.setItem("snug.theme", JSON.stringify({ theme: "gone", mode: "system", variations: { gone: "red" } }))
    expect(appearanceStore(window).read("legacy")).toEqual({ choices: { theme: "gone", variations: { gone: "red" } } })
  })

  it("reads a damaged record as missing", () => {
    localStorage.setItem(prefix + "user:a", "{")
    expect(appearanceStore(window).read("user:a")).toBeNull()
  })

  it("remembers choices for the open page when storage is full or blocked", () => {
    localStorage.setItem(prefix + "user:a", '{"choices":{"theme":"nord"}}')
    const store = appearanceStore(window)
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError") })
    store.write("user:a", { choices: { theme: "dracula" } })
    expect(store.read("user:a")).toEqual({ choices: { theme: "dracula" } })
    expect(appearanceStore(window).read("user:a")).toEqual({ choices: { theme: "nord" } })
    full.mockRestore()
    store.write("user:a", { choices: { theme: "darcula" } })
    expect(appearanceStore(window).read("user:a")).toEqual({ choices: { theme: "darcula" } })
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new DOMException("blocked", "SecurityError") })
    expect(appearanceStore(window).read("user:a")).toBeNull()
  })

  it("keeps the older choices when an accepted appearance cannot be saved", async () => {
    const older = { "snug.theme": JSON.stringify({ theme: "nord", mode: "dark", variations: {} }), "snug.text": '"large"', "blabbrr.chatFont": "inter" }
    for (const [key, value] of Object.entries(older)) localStorage.setItem(key, value)
    const site = "https://chat.example/"
    const open = async () => {
      const session = createSession({
        appearance: appearanceStore(window), uploadDevice: { site, approval: () => false },
        api: { ...createApi({ site: () => site }), me: () => Promise.resolve({ username: "ada", userId: "a1", uploadLimit: 1 }) },
        openStream: () => ({ close: () => undefined, probe: () => undefined }),
      })
      session.start()
      await vi.waitFor(() => expect(session.getState().auth).toBe("open"))
      return session
    }
    const session = await open()
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError") })
    await session.answerAppearance("keep")
    const choices = { theme: "nord", mode: "dark", font: "inter", size: "large" }
    expect(session.getState().appearance).toMatchObject({ choices, offer: null })
    expect(Object.fromEntries(Object.entries(localStorage))).toMatchObject(older)
    session.stop()
    full.mockRestore()
    const next = await open()
    expect(next.getState().appearance).toMatchObject({ choices: {}, offer: { gate: true } })
    await next.answerAppearance("keep")
    expect(next.getState().appearance).toMatchObject({ choices, offer: null })
    expect(Object.fromEntries(Object.entries(localStorage))).toMatchObject(older)
    next.stop()
    const again = await open()
    expect(again.getState().appearance).toMatchObject({ choices, offer: null })
    again.stop()
  })

  it("sees another tab sign out even when the last appearance change did not fit", () => {
    const store = appearanceStore(window)
    const key = "resume:https://chat.example/"
    store.write(key, { tag: "first" })
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError") })
    expect(store.write(key, { tag: "first", choices: { size: "larger" } })).toBe(false)
    full.mockRestore()
    const seen: unknown[] = []
    const stop = store.follow?.(() => seen.push(store.read(key)))
    localStorage.removeItem(prefix + key)
    dispatchEvent(new StorageEvent("storage", { key: prefix + key }))
    stop?.()
    expect(seen).toEqual([null])
  })

  it("follows changes to appearance in other tabs only", () => {
    const changed = vi.fn()
    const stop = appearanceStore(window).follow?.(changed)
    dispatchEvent(new StorageEvent("storage", { key: "snug.lastRoom" }))
    expect(changed).not.toHaveBeenCalled()
    dispatchEvent(new StorageEvent("storage", { key: prefix + "user:a" }))
    dispatchEvent(new StorageEvent("storage", { key: null }))
    expect(changed).toHaveBeenCalledTimes(2)
    stop?.()
    dispatchEvent(new StorageEvent("storage", { key: prefix + "user:a" }))
    expect(changed).toHaveBeenCalledTimes(2)
  })
})

it("sizes the page from the resumed choices and clears it with them", () => {
  const site = "https://chat.example/"
  const store = appearanceStore(window)
  store.write("resume:" + site, { tag: "a", username: "ada", id: "a1", choices: { size: "large" } })
  const session = createSession({
    appearance: store, api: createApi({ site: () => site }), uploadDevice: { site, approval: () => false },
    openStream: () => ({ close: () => undefined, probe: () => undefined }),
  })
  const root = document.createElement("html")
  const stop = followTextSize(root, session)
  expect(root.dataset.text).toBe("large")
  session.forgetAppearance()
  expect(root.dataset.text).toBeUndefined()
  stop()
})
