import { describe, expect, it } from "vitest"

import { currentSpeed, edgeMargin, pageToward, scrollSpeed } from "./edge"

describe("how far ahead the timeline asks for more lines", () => {
  it("asks two and a half screens ahead while the reader is still", () => {
    expect(edgeMargin(800, 0)).toBe(2000)
  })

  it("never asks less than 1500 px ahead on a short screen", () => {
    expect(edgeMargin(300, 0)).toBe(1500)
  })

  it("asks further ahead the faster the reader scrolls toward that edge", () => {
    expect(edgeMargin(700, 6)).toBe(3600)
    expect(edgeMargin(700, 8)).toBeGreaterThan(edgeMargin(700, 6))
  })

  it("stops at eight screens however fast the reader flings", () => {
    expect(edgeMargin(700, 1000)).toBe(5600)
  })
})

describe("paging when another page would discard history", () => {
  it("only requests the edge the reader approaches, even on a short page", () => {
    expect(pageToward(990, 10, 80, 5, "older")).toBe("older")
    expect(pageToward(990, 10, 80, 5, "newer")).toBeUndefined()
    expect(pageToward(990, 80, 10, -5, "newer")).toBe("newer")
    expect(pageToward(990, 45, 45, 9, "older")).toBeUndefined()
  })

  it("requires input to page when all the loaded activity is hidden", () => {
    expect(pageToward(990, 0, 0, 0)).toBeUndefined()
    expect(pageToward(990, 0, 0, 0, "older")).toBe("older")
    expect(pageToward(990, 0, 0, 0, "newer")).toBe("newer")
  })
})

describe("the scroll speed of the reader", () => {
  it("is the distance over the time between two scroll events, positive toward older lines", () => {
    expect(scrollSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 0 }, 1050, -1000).olderPxPerMs).toBe(10)
  })

  it("is negative while the reader scrolls toward newer lines", () => {
    expect(scrollSpeed({ at: 1000, scrollTop: -1000, olderPxPerMs: 0 }, 1050, -500).olderPxPerMs).toBe(-10)
  })

  it("forgets a pause: after a quiet gap the speed starts again from zero", () => {
    expect(scrollSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 10 }, 2000, -520).olderPxPerMs).toBe(0)
  })

  it("keeps half of a fast speed through one slow frame, so a fling is not cut short", () => {
    expect(scrollSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 10 }, 1016, -516).olderPxPerMs).toBe(5)
  })

  it("keeps half of the speed through a scroll event that did not move, such as a held place", () => {
    expect(scrollSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 10 }, 1016, -500).olderPxPerMs).toBe(5)
  })

  it("takes the new speed at once when the reader speeds up", () => {
    expect(scrollSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 2 }, 1050, -1000).olderPxPerMs).toBe(10)
  })

  it("drops the old direction at once when the reader turns around", () => {
    expect(scrollSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 10 }, 1016, -484).olderPxPerMs).toBe(-1)
  })

  it("counts as still once the reader has not scrolled for a moment", () => {
    expect(currentSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 10 }, 1100)).toBe(10)
    expect(currentSpeed({ at: 1000, scrollTop: -500, olderPxPerMs: 10 }, 1300)).toBe(0)
  })
})
