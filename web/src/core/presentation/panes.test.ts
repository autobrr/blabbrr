import { describe, expect, it } from "vitest"

import { paneWheel } from "./panes"

describe("horizontal trackpad gestures", () => {
  it("adds small deltas, cancels reversals and consumes momentum until 150 ms of inactivity", () => {
    for (const direction of [-1, 1]) {
      const scroll = paneWheel()
      const side = direction < 0 ? "start" : "end"
      expect(scroll("chat", true, direction * 35, 0)).toBeNull()
      expect(scroll("chat", true, -direction * 10, 1)).toBeNull()
      expect(scroll("chat", true, direction * 14, 2)).toBeNull()
      expect(scroll("chat", true, direction, 3)).toBe(side)
      for (let i = 1; i <= 10; i++) {
        expect(scroll(side, true, -direction * 120, 3 + 149 * i)).toBeNull()
      }
      expect(scroll(side, true, -direction * 120, 1643)).toBe("chat")
      expect(scroll("chat", true, -direction * 120, 1644)).toBeNull()
    }
  })

  it("does not open members when there is no roster, even if one arrives during the gesture", () => {
    const scroll = paneWheel()
    expect(scroll("chat", false, 400, 0)).toBeNull()
    expect(scroll("chat", true, 100, 20)).toBeNull()
    expect(scroll("chat", true, 40, 220)).toBe("end")
  })
})
