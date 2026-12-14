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

describe.each(["start", "end"] as const)("a return from %s while the closing keyboard holds back every frame", (side) => {
  it.each([0, 40, 145])("rests at chat within 200 ms of a tap handled after %i ms", (delay) => {
    vi.useFakeTimers()
    vi.stubGlobal("matchMedia", () => ({ matches: false }))
    const track = document.createElement("div")
    const start = document.createElement("aside")
    start.getBoundingClientRect = () => new DOMRect(0, 0, 304, 800)
    const scrim = document.createElement("button")
    const landed: Pane[] = []
    const settled: Pane[] = []
    const slide = paneMotion({
      track, start, scrim, land: (pane) => landed.push(pane),
      settle: (pane) => settled.push(pane), choose: (pane) => slide.sync(pane, true),
    })
    slide.sync(side, true)
    vi.advanceTimersByTime(300)
    expect(settled).toEqual([side])
    const held: FrameRequestCallback[] = []
    vi.stubGlobal("requestAnimationFrame", (tick: FrameRequestCallback) => held.push(tick))
    vi.stubGlobal("cancelAnimationFrame", (id: number) => { held[id - 1] = () => {} })
    const tap = new MouseEvent("click")
    Object.defineProperty(tap, "timeStamp", { value: performance.now() })
    vi.advanceTimersByTime(delay)
    scrim.dispatchEvent(tap)
    expect(settled).toEqual([side])
    vi.advanceTimersByTime(200 - delay)
    expect(settled).toEqual([side, "chat"])
    expect(landed.at(-1)).toBe("chat")
    expect(track.style.getPropertyValue("--pane-offset")).toBe("0")
    expect(track.style.transform).toBe("")
    expect(scrim.style.opacity).toBe("0")
    for (const tick of held) tick(performance.now())
    vi.advanceTimersByTime(300)
    expect(settled).toEqual([side, "chat"])
    slide.destroy()
  })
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
  const offset = () => {
    const match = track.style.transform.match(/^translate3d\((-?[\d.]+)px, 0(?:px)?, 0(?:px)?\)$/)
    if (match) return Math.abs(Number(match[1]) / 304 + 1)
    return Math.abs(Number(track.style.getPropertyValue("--pane-offset")))
  }
  for (const pane of [side, "chat"] as const) {
    const right = (side === "start") === (pane === side)
    touch("touchstart", right ? 50 : 340)
    vi.advanceTimersByTime(60)
    touch("touchmove", right ? 150 : 240)
    vi.advanceTimersByTime(16)
    const before = offset()
    touch("touchend", undefined, 95)
    if (pane === "chat") expect(offset()).toBeLessThan(before)
    else expect(offset()).toBeGreaterThan(before)
    vi.advanceTimersByTime(145)
    expect(settled.at(-1)).toBe(pane)
  }
  expect(settled).toEqual([side, "chat"])
  expect(track.style.transform).toBe("")
  expect(track.style.getPropertyValue("--pane-offset")).toBe("0")
  slide.destroy()
})

it("coalesces multiple touch moves into one animation frame and writes transform directly", () => {
  vi.useFakeTimers()
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  const frames: FrameRequestCallback[] = []
  vi.stubGlobal("requestAnimationFrame", (tick: FrameRequestCallback) => frames.push(tick))
  vi.stubGlobal("cancelAnimationFrame", (id: number) => { frames[id - 1] = () => {} })
  const track = document.createElement("div")
  const start = document.createElement("aside")
  start.getBoundingClientRect = () => new DOMRect(0, 0, 304, 800)
  const scrim = document.createElement("button")
  const settled: Pane[] = []
  const slide = paneMotion({
    track, start, scrim, land: vi.fn(),
    settle: (pane) => settled.push(pane), choose: (pane) => slide.sync(pane, true),
  })
  slide.sync("chat", true)
  const touch = (type: string, x?: number) => {
    const event = new Event(type, { cancelable: true })
    Object.defineProperty(event, "timeStamp", { value: performance.now() })
    track.dispatchEvent(Object.assign(event, { touches: x === undefined ? [] : [{ clientX: x, clientY: 200 }] }))
  }
  touch("touchstart", 40)
  vi.advanceTimersByTime(4)
  touch("touchmove", 80)
  vi.advanceTimersByTime(4)
  touch("touchmove", 140)
  vi.advanceTimersByTime(4)
  touch("touchmove", 192)
  expect(frames).toHaveLength(1)
  expect(track.style.transform).toBe("")
  expect(track.style.getPropertyValue("--pane-offset")).toBe("")
  frames[0]?.(performance.now())
  expect(track.style.transform).toMatch(/^translate3d\(-152px, 0(?:px)?, 0(?:px)?\)$/)
  expect(track.style.getPropertyValue("--pane-offset")).toBe("")
  expect(Number(scrim.style.opacity)).toBeCloseTo(0.5, 5)
  touch("touchend")
  expect(track.style.transform).not.toBe("")
  vi.advanceTimersByTime(200)
  while (frames.length > 1) {
    const next = frames.pop()
    next?.(performance.now())
    if (settled.length > 0) break
  }
  expect(settled).toEqual(["start"])
  expect(track.style.transform).toBe("")
  expect(track.style.getPropertyValue("--pane-offset")).toBe("1")
  slide.destroy()
})

it("releases from the latest touch position before a drag frame paints", () => {
  vi.useFakeTimers()
  vi.stubGlobal("matchMedia", () => ({ matches: false }))
  const frames = new Map<number, FrameRequestCallback>()
  let nextId = 1
  vi.stubGlobal("requestAnimationFrame", (tick: FrameRequestCallback) => {
    const id = nextId++
    frames.set(id, tick)
    return id
  })
  vi.stubGlobal("cancelAnimationFrame", (id: number) => {
    frames.delete(id)
  })
  const track = document.createElement("div")
  const start = document.createElement("aside")
  start.getBoundingClientRect = () => new DOMRect(0, 0, 304, 800)
  const slide = paneMotion({
    track, start, scrim: document.createElement("button"), land: vi.fn(),
    settle: vi.fn(), choose: (pane) => slide.sync(pane, true),
  })
  slide.sync("chat", true)
  const touch = (type: string, x?: number) => {
    const event = new Event(type, { cancelable: true })
    Object.defineProperty(event, "timeStamp", { value: performance.now() })
    track.dispatchEvent(Object.assign(event, { touches: x === undefined ? [] : [{ clientX: x, clientY: 200 }] }))
  }
  touch("touchstart", 40)
  vi.advanceTimersByTime(10)
  touch("touchmove", 192)
  expect(frames.size).toBe(1)
  const queuedDragId = [...frames.keys()][0]
  touch("touchend")
  expect(queuedDragId !== undefined && frames.has(queuedDragId)).toBe(false)
  expect(track.style.transform).toMatch(/^translate3d\(-152px, 0(?:px)?, 0(?:px)?\)$/)
  slide.destroy()
})

it("releases smoothly from a fling without jumping on normal touch latency", () => {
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
  const pixels = () => {
    const match = track.style.transform.match(/^translate3d\((-?[\d.]+)px, 0(?:px)?, 0(?:px)?\)$/)
    if (match) return Math.round((Number(match[1]) + 304) * 10) / 10
    return Math.round(Number(track.style.getPropertyValue("--pane-offset")) * 304 * 10) / 10
  }
  const touch = (type: string, x?: number, lagMs = 0) => {
    const event = new Event(type, { cancelable: true })
    Object.defineProperty(event, "timeStamp", { value: performance.now() - lagMs })
    track.dispatchEvent(Object.assign(event, { touches: x === undefined ? [] : [{ clientX: x, clientY: 200 }] }))
  }
  touch("touchstart", 60, 16)
  vi.advanceTimersByTime(16)
  touch("touchmove", 96, 16)
  vi.advanceTimersByTime(16)
  touch("touchmove", 132, 16)
  vi.advanceTimersByTime(16)
  const atDrag = pixels()
  expect(atDrag).toBe(72)
  touch("touchend", undefined, 18)
  expect(pixels()).toBe(atDrag)
  vi.advanceTimersByTime(16)
  const firstStep = pixels() - atDrag
  expect(firstStep).toBeGreaterThan(40)
  expect(firstStep).toBeLessThan(80)
  let previous = pixels()
  for (let i = 0; i < 12 && settled.length === 0; i++) {
    vi.advanceTimersByTime(16)
    const next = pixels()
    expect(next).toBeGreaterThanOrEqual(previous)
    expect(next).toBeLessThanOrEqual(304)
    previous = next
  }
  expect(settled).toEqual(["start"])
  expect(pixels()).toBe(304)
  slide.destroy()
})
