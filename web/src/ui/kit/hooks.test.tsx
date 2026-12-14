import { act } from "react"
import { createRoot } from "react-dom/client"
import { expect, it, vi } from "vitest"

import { useMediaQuery } from "./hooks"

it("keeps one listener per query and drops it on a change or unmount", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const wide = Object.assign(new EventTarget(), { matches: false })
  const touch = Object.assign(new EventTarget(), { matches: false })
  const add = vi.spyOn(wide, "addEventListener")
  const remove = vi.spyOn(wide, "removeEventListener")
  const close = vi.spyOn(touch, "removeEventListener")
  vi.stubGlobal("matchMedia", (query: string) => query === "wide" ? wide : touch)
  const host = document.createElement("div")
  const root = createRoot(host)
  function Result({ query }: { query: string }) {
    return String(useMediaQuery(query))
  }
  try {
    for (let i = 0; i < 12; i++) act(() => root.render(<Result query="wide" />))
    expect(add).toHaveBeenCalledTimes(1)
    expect(remove).not.toHaveBeenCalled()
    wide.matches = true
    act(() => { wide.dispatchEvent(new Event("change")) })
    expect(host.textContent).toBe("true")
    act(() => root.render(<Result query="touch" />))
    expect(host.textContent).toBe("false")
    expect(remove).toHaveBeenCalledTimes(1)
  } finally {
    act(() => root.unmount())
    vi.unstubAllGlobals()
  }
  expect(close).toHaveBeenCalledTimes(1)
})
