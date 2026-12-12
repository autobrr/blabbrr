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

it.each(["start", "end"] as const)("a short flick opening %s owns the next touch even before the first frame", (side) => {
  vi.useFakeTimers()
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  const track = document.createElement("div")
  const start = document.createElement("aside")
  vi.spyOn(start, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 304, 800))
  const scrim = document.createElement("button")
  const land = vi.fn()
  const settle = vi.fn()
  const choose = vi.fn<(pane: Pane) => void>()
  const slide = paneMotion({ track, start, scrim, land, settle, choose })
  choose.mockImplementation((pane) => slide.sync(pane, true))
  slide.sync("chat", true)
  const flick = (dx: number) => {
    for (const [type, x, ms] of [["touchstart", 150, 0], ["touchmove", 150 + dx, 12], ["touchend", null, 1]] as const) {
      vi.advanceTimersByTime(ms)
      const event = new Event(type, { cancelable: true })
      Object.defineProperty(event, "timeStamp", { value: performance.now() })
      track.dispatchEvent(Object.assign(event, { touches: x === null ? [] : [{ clientX: x, clientY: 200 }] }))
    }
  }
  const distance = side === "end" ? -36 : 36
  flick(distance)
  expect(choose).toHaveBeenLastCalledWith(side)
  expect(land).toHaveBeenLastCalledWith(side)
  vi.advanceTimersByTime(4)
  expect(land).toHaveBeenLastCalledWith(side)
  flick(-distance)
  vi.advanceTimersByTime(300)
  expect(settle).toHaveBeenLastCalledWith("chat")
  expect(track.style.getPropertyValue("--pane-offset")).toBe("0")
  slide.destroy()
})
