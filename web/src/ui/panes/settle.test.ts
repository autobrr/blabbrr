import { describe, expect, it } from "vitest"

import { drag, nearest, release } from "./settle"

describe("a swipe can move at most one panel", () => {
  it("keeps the chat between the channels and members, even during a long swipe or a flick", () => {
    for (const offset of [-5, -1, -0.7, -0.5, 0, 0.5, 0.7, 1, 5]) {
      expect(drag("start", offset, true)).toBeGreaterThanOrEqual(0)
      expect(drag("end", offset, true)).toBeLessThanOrEqual(0)
      for (const speed of [-1, 0, 1]) {
        expect(release("start", offset, speed, true)).not.toBe("end")
        expect(release("end", offset, speed, true)).not.toBe("start")
      }
    }
  })

  it("allows the next swipe from chat to open either side", () => {
    expect(release("chat", 0.6, 0, true)).toBe("start")
    expect(release("chat", -0.6, 0, true)).toBe("end")
    expect(release("chat", -0.2, -0.004, true)).toBe("end")
    expect(release("chat", 0.2, 0.004, true)).toBe("start")
    expect(release("chat", 0.2, 0, true)).toBe("chat")
    expect(nearest(0.5)).toBe("chat")
    expect(nearest(-0.5)).toBe("chat")
  })

  it("never reveals empty space without a member list", () => {
    expect(drag("chat", -0.8, false)).toBe(0)
    expect(release("chat", -0.7, -0.1, false)).toBe("chat")
    expect(release("chat", 0.7, 0, false)).toBe("start")
  })
})
