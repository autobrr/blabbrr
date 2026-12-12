import { afterEach, expect, it, vi } from "vitest"

import { paneMotion } from "./glide"
import type { Pane } from "./settle"

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it.each(["start", "end"] as const)("a delayed tap on the dimmed chat returns from %s within a quarter second", (side) => {
  vi.useFakeTimers()
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  const track = document.createElement("div")
  const start = document.createElement("aside")
  const scrim = document.createElement("button")
  const settled: Pane[] = []
  const slide = paneMotion({
    track, start, scrim, land: vi.fn(), settle: (pane) => settled.push(pane), choose: (pane) => slide.sync(pane, true),
  })
  slide.sync(side, true)
  vi.advanceTimersByTime(300)
  expect(settled).toEqual([side])
  const tap = new MouseEvent("click")
  Object.defineProperty(tap, "timeStamp", { value: performance.now() })
  vi.advanceTimersByTime(95)
  scrim.dispatchEvent(tap)
  vi.advanceTimersByTime(32)
  const remaining = Math.abs(Number(track.style.getPropertyValue("--pane-offset")))
  expect(remaining).toBeGreaterThan(0)
  expect(remaining).toBeLessThan(1)
  vi.advanceTimersByTime(115)
  expect(settled).toEqual([side, "chat"])
  expect(track.style.getPropertyValue("--pane-offset")).toBe("0")
  slide.destroy()
})
