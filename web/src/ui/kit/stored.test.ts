import { act, createElement } from "react"
import { createRoot } from "react-dom/client"
import { afterEach, describe, expect, it, vi } from "vitest"

import { stored } from "./stored"

type Pair = { readonly left: boolean; readonly right: boolean }

const key = "blabbrr.test.pair"
const both: Pair = { left: true, right: true }
const pair = () =>
  stored<Pair>(
    key,
    (value) => {
      const saved = typeof value === "object" && value !== null ? (value as Partial<Record<keyof Pair, unknown>>) : {}
      if (saved.left === "boom") {
        throw new Error("cannot read this")
      }
      return { left: saved.left !== false, right: saved.right !== false }
    },
    both,
  )

function watch(value: () => Pair) {
  const seen: Pair[] = []
  const Probe = () => {
    seen.push(value())
    return null
  }
  const host = document.createElement("div")
  const root = createRoot(host)
  act(() => root.render(createElement(Probe)))
  return { seen, stop: () => act(() => root.unmount()) }
}

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("a setting kept on this device", () => {
  it("starts from the fallback when nothing is saved", () => {
    expect(pair().read()).toEqual(both)
  })

  it("is there for the next window or reload after a change", () => {
    pair().write({ left: false, right: true })
    expect(pair().read()).toEqual({ left: false, right: true })
  })

  it("falls back when the saved text is not JSON or does not decode", () => {
    localStorage.setItem(key, "{not json")
    expect(pair().read()).toEqual(both)
    localStorage.setItem(key, JSON.stringify({ left: "boom" }))
    expect(pair().read()).toEqual(both)
  })

  it("still changes in this window when the browser refuses to save it", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError")
    })
    const setting = pair()
    setting.write({ left: true, right: false })
    expect(setting.read()).toEqual({ left: true, right: false })
  })

  it("redraws the screen on a change here and on one from another window", () => {
    const setting = pair()
    const { seen, stop } = watch(setting.useValue)
    act(() => setting.write({ left: false, right: true }))
    act(() => {
      localStorage.setItem(key, JSON.stringify({ left: false, right: false }))
      dispatchEvent(new StorageEvent("storage", { key }))
    })
    act(() => {
      localStorage.setItem("blabbrr.other", "1")
      dispatchEvent(new StorageEvent("storage", { key: "blabbrr.other" }))
    })
    stop()
    expect(seen).toEqual([both, { left: false, right: true }, { left: false, right: false }])
  })
})
