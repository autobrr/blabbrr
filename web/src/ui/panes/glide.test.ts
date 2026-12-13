import { afterEach, describe, expect, it, vi } from "vitest"

import { paneMotion } from "./glide"
import type { Pane } from "./settle"

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it.each(["start", "end"] as const)("paints %s on dispatch and catches up after a busy frame", (side) => {
  vi.useFakeTimers()
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  const frames: FrameRequestCallback[] = []
  vi.stubGlobal("requestAnimationFrame", (tick: FrameRequestCallback) => frames.push(tick))
  const track = document.createElement("div")
  const settled = vi.fn()
  const slide = paneMotion({
    track, start: document.createElement("aside"), scrim: document.createElement("button"),
    land: vi.fn(), settle: settled, choose: vi.fn(),
  })
  const tap = performance.now()
  vi.advanceTimersByTime(50)
  slide.sync(side, true, tap)
  const progress = () => Math.abs(Number(track.style.getPropertyValue("--pane-offset")))
  const initial = progress()
  vi.advanceTimersByTime(100)
  frames[0]?.(tap + 32)
  expect(progress()).toBe(1)
  expect(settled).toHaveBeenCalledExactlyOnceWith(side)
  expect(initial).toBeGreaterThan(0)
  expect(initial).toBeLessThan(1)
  slide.destroy()
})

describe.each(["start", "end"] as const)("late taps on %s", (side) => {
  it.each([233, 240])("settles by the deadline when only one or no frames fit after %i ms", (delay) => {
    vi.useFakeTimers()
    vi.stubGlobal("matchMedia", () => ({ matches: false }))
    const settled = vi.fn()
    const slide = paneMotion({
      track: document.createElement("div"), start: document.createElement("aside"), scrim: document.createElement("button"),
      land: vi.fn(), settle: settled, choose: vi.fn(),
    })
    const tap = performance.now()
    vi.advanceTimersByTime(delay)
    slide.sync(side, true, tap)
    vi.advanceTimersByTime(250 - delay)
    expect(settled).toHaveBeenCalledExactlyOnceWith(side)
    slide.destroy()
  })

  it.each([140, 213])("shows an intermediate position after %i ms of input delay and catches up within two frames", (delay) => {
    vi.useFakeTimers()
    vi.stubGlobal("matchMedia", () => ({ matches: false }))
    const track = document.createElement("div")
    const scrim = document.createElement("button")
    const settled: Pane[] = []
    const slide = paneMotion({
      track, start: document.createElement("aside"), scrim, land: vi.fn(),
      settle: (pane) => settled.push(pane), choose: (pane) => slide.sync(pane, true),
    })
    const pixels = () => Math.round(304 * Math.abs(Number(track.style.getPropertyValue("--pane-offset"))))
    for (const pane of [side, "chat"] as const) {
      const tap = performance.now()
      vi.advanceTimersByTime(delay)
      if (pane === "chat") {
        const event = new MouseEvent("click")
        Object.defineProperty(event, "timeStamp", { value: tap })
        scrim.dispatchEvent(event)
      } else slide.sync(side, true, tap)
      expect(pixels()).toBeGreaterThan(1)
      expect(pixels()).toBeLessThan(303)
      vi.advanceTimersByTime(4)
      expect(pixels()).toBeGreaterThan(1)
      expect(pixels()).toBeLessThan(303)
      vi.advanceTimersByTime(30)
      expect(pixels()).toBe(pane === "chat" ? 0 : 304)
      expect(settled.at(-1)).toBe(pane)
      expect(performance.now() - tap).toBeLessThan(250)
    }
    expect(settled).toEqual([side, "chat"])
    slide.destroy()
  })
})

it.each(["start", "end"] as const)("includes the time to handle a tap when opening %s", (side) => {
  vi.useFakeTimers()
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  const track = document.createElement("div")
  const settled = vi.fn()
  const slide = paneMotion({
    track, start: document.createElement("aside"), scrim: document.createElement("button"),
    land: vi.fn(), settle: settled, choose: vi.fn(),
  })
  const tap = performance.now()
  vi.advanceTimersByTime(95)
  slide.sync(side, true, tap)
  vi.advanceTimersByTime(32)
  const progress = Math.abs(Number(track.style.getPropertyValue("--pane-offset")))
  expect(progress).toBeGreaterThan(0)
  expect(progress).toBeLessThan(1)
  vi.advanceTimersByTime(115)
  expect(settled).toHaveBeenCalledExactlyOnceWith(side)
  slide.destroy()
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

function interrupt(side: "start" | "end", pixels: number, delay: number, action: "tap" | "late tap" | "reverse") {
  const track = document.createElement("div")
  const start = document.createElement("aside")
  start.getBoundingClientRect = () => new DOMRect(0, 0, 304, 800)
  const scrim = document.createElement("button")
  const context = `${action} after ${delay}ms, ${pixels}px`
  const chosen: Pane[] = []
  const landed: Pane[] = []
  const settled: Pane[] = []
  const slide = paneMotion({
    track, start, scrim,
    land: (pane) => landed.push(pane),
    settle: (pane) => settled.push(pane),
    choose: (pane) => {
      chosen.push(pane)
      slide.sync(pane, true)
    },
  })
  slide.sync("chat", true)

  function touch(type: string, x?: number) {
    const event = new Event(type, { cancelable: true })
    Object.defineProperty(event, "timeStamp", { value: performance.now() })
    track.dispatchEvent(Object.assign(event, { touches: x === undefined ? [] : [{ clientX: x, clientY: 200 }] }))
  }

  const direction = side === "end" ? -1 : 1
  const from = side === "end" ? 380 : 60
  touch("touchstart", from)
  vi.advanceTimersByTime(10)
  touch("touchmove", from + direction * pixels)
  touch("touchend")
  expect(landed.at(-1), context).toBe(side)
  vi.advanceTimersByTime(delay)
  expect(landed.at(-1), context).toBe(side)

  const chat = side === "end" ? 22 : 418
  touch("touchstart", chat)
  if (action === "reverse") {
    vi.advanceTimersByTime(10)
    touch("touchmove", chat - direction * 40)
  }
  touch("touchend")
  if (action !== "reverse") {
    const click = new MouseEvent("click")
    Object.defineProperty(click, "timeStamp", { value: performance.now() })
    if (action === "late tap") vi.advanceTimersByTime(95)
    scrim.dispatchEvent(click)
  }
  vi.advanceTimersByTime(250)
  slide.destroy()
  const opposite = side === "start" ? "end" : "start"
  expect(chosen, context).toEqual([side, "chat"])
  expect(landed, context).not.toContain(opposite)
  expect(settled, context).not.toContain(opposite)
  expect(settled.at(-1), context).toBe("chat")
  expect(track.style.getPropertyValue("--pane-offset")).toBe("0")
}

describe.each(["start", "end"] as const)("interrupting the %s pane", (side) => {
  it.each([false, true])("stops at chat with reduced motion set to %s", (reduced) => {
    vi.useFakeTimers()
    vi.stubGlobal("matchMedia", () => ({ matches: reduced }))
    for (const pixels of [20, 36, 80, 151, 160, 268, 304]) {
      for (const delay of [0, 1, 4, 12, 15, 16, 17, 32, 64, 90, 150, 179, 181, 255]) {
        for (const action of ["tap", "late tap", "reverse"] as const) {
          interrupt(side, pixels, delay, action)
        }
      }
    }
  })
})

it.each(["start", "end"] as const)("includes delayed touch release in the journey to %s and back", (side) => {
  vi.useFakeTimers()
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  const track = document.createElement("div")
  const start = document.createElement("aside")
  start.getBoundingClientRect = () => new DOMRect(0, 0, 304, 800)
  const settled: Pane[] = []
  const slide = paneMotion({
    track, start, scrim: document.createElement("button"), land: vi.fn(),
    settle: (pane) => settled.push(pane), choose: (pane) => slide.sync(pane, true),
  })
  slide.sync("chat", true)
  const touch = (type: string, x?: number, delay = 0) => {
    const event = new Event(type, { cancelable: true })
    Object.defineProperty(event, "timeStamp", { value: performance.now() })
    vi.advanceTimersByTime(delay)
    track.dispatchEvent(Object.assign(event, { touches: x === undefined ? [] : [{ clientX: x, clientY: 200 }] }))
  }
  const offset = () => Math.abs(Number(track.style.getPropertyValue("--pane-offset")))
  for (const pane of [side, "chat"] as const) {
    const right = (side === "start") === (pane === side)
    touch("touchstart", right ? 50 : 340)
    vi.advanceTimersByTime(60)
    touch("touchmove", right ? 150 : 240)
    const before = offset()
    touch("touchend", undefined, 95)
    if (pane === "chat") expect(offset()).toBeLessThan(before)
    else expect(offset()).toBeGreaterThan(before)
    vi.advanceTimersByTime(145)
    expect(settled.at(-1)).toBe(pane)
  }
  expect(settled).toEqual([side, "chat"])
  slide.destroy()
})
