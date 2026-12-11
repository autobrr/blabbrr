import { describe, expect, it } from "vitest"

import { dimming, nearest, settled, share, strip, type Pane } from "./settle"

const port = { left: 0, right: 390 }

describe("which side panel is in view", () => {
  it("measures how much of a panel the screen shows", () => {
    expect(share({ left: -304, right: 0 }, port)).toBe(0)
    expect(share({ left: -152, right: 152 }, port)).toBe(0.5)
    expect(share({ left: 0, right: 304 }, port)).toBe(1)
    expect(share({ left: 390, right: 694 }, port)).toBe(0)
    expect(share({ left: 238, right: 542 }, port)).toBe(0.5)
  })

  it("counts a missing or empty panel as out of view", () => {
    expect(share(null, port)).toBe(0)
    expect(share({ left: 10, right: 10 }, port)).toBe(0)
  })

  it("settles on a panel only once it is all but fully in view", () => {
    expect(settled({ start: 1, end: 0 })).toBe("start")
    expect(settled({ start: 0.985, end: 0 })).toBe("start")
    expect(settled({ start: 0, end: 1 })).toBe("end")
    expect(settled({ start: 0, end: 0 })).toBe("chat")
    expect(settled({ start: 0.01, end: 0 })).toBe("chat")
  })

  it("settles nowhere while a panel is on its way in or out", () => {
    expect(settled({ start: 0.5, end: 0 })).toBeNull()
    expect(settled({ start: 0, end: 0.97 })).toBeNull()
    expect(settled({ start: 0.03, end: 0 })).toBeNull()
  })

  it("counts a touch as starting on the panel that fills most of its width", () => {
    expect(nearest({ start: 1, end: 0 })).toBe("start")
    expect(nearest({ start: 0.6, end: 0 })).toBe("start")
    expect(nearest({ start: 0.5, end: 0 })).toBe("chat")
    expect(nearest({ start: 0.2, end: 0 })).toBe("chat")
    expect(nearest({ start: 0, end: 0.7 })).toBe("end")
    expect(nearest({ start: 0, end: 0 })).toBe("chat")
  })

  it("dims the chat as far as a panel has come in", () => {
    expect(dimming({ start: 0, end: 0 })).toBe(0)
    expect(dimming({ start: 0.4, end: 0 })).toBe(0.4)
    expect(dimming({ start: 0, end: 0.7 })).toBe(0.7)
  })
})

describe("which panels sit beside the chat", () => {
  const at = (shown: Pane, held: Pane, hasEnd = true) => strip({ shown, held, hasEnd })

  it("keeps both side panels in reach while the chat is at rest", () => {
    expect(at("chat", "chat")).toBe("both")
    expect(at("chat", "chat", false)).toBe("start")
  })

  it("keeps the people out of reach while the channels are open, so a swipe back stops at the chat", () => {
    expect(at("start", "start")).toBe("start")
    expect(at("chat", "start")).toBe("start")
  })

  it("keeps the channels out of reach while the people are open, so a swipe back stops at the chat", () => {
    expect(at("end", "end")).toBe("end")
    expect(at("chat", "end")).toBe("end")
  })

  it("brings back a panel that a button asks for", () => {
    expect(at("start", "end")).toBe("both")
    expect(at("end", "start")).toBe("both")
  })

  it("brings the channels back when the people panel goes away", () => {
    expect(at("chat", "end", false)).toBe("start")
  })
})
