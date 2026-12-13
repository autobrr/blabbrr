import { describe, expect, it } from "vitest"

import { matchScore } from "./match"

const trackers = [
  { id: "redacted", keywords: ["Redacted", "Scratch-Network"] },
  { id: "thedarkcommunity", keywords: ["TheDarkCommunity", "TheDarkCommunity"] },
  { id: "orpheus", keywords: ["Orpheus", "Orpheus"] },
  { id: "passthepopcorn", keywords: ["PassThePopcorn", "PTP"] },
  { id: "0dayfiles", keywords: ["0DayFiles", "P2P-Network"] },
  { id: "beyondhd", keywords: ["BeyondHD", "BeyondHD"] },
]

const found = (search: string) => trackers.filter((tracker) => matchScore(tracker.id, search, tracker.keywords) > 0).map((tracker) => tracker.id)

describe("matchScore", () => {
  it("finds a tracker by its name and nothing that merely holds the same letters in order", () => {
    expect(found("redacted")).toEqual(["redacted"])
    expect(found("red")).toEqual(["redacted"])
  })

  it("finds a word inside a joined-up name", () => {
    expect(found("dark")).toEqual(["thedarkcommunity"])
    expect(found("popcorn")).toEqual(["passthepopcorn"])
    expect(found("the dark")).toEqual(["thedarkcommunity"])
    expect(found("dark comm")).toEqual(["thedarkcommunity"])
  })

  it("finds the trackers on a network by the network's name", () => {
    expect(found("p2p")).toEqual(["0dayfiles"])
    expect(found("scratch")).toEqual(["redacted"])
  })

  it("ignores case, accents and punctuation", () => {
    expect(found("ORPHÉUS")).toEqual(["orpheus"])
    expect(found("beyond-hd")).toEqual(["beyondhd"])
  })

  it("ranks an exact name above a name that starts with it, and that above a name that holds it", () => {
    const exact = matchScore("ptp", "ptp", ["PTP"])
    const start = matchScore("ptpimg", "ptp", ["PTPImg"])
    const held = matchScore("myptp", "ptp", ["MyPTP"])
    expect(exact).toBeGreaterThan(start)
    expect(start).toBeGreaterThan(held)
    expect(held).toBeGreaterThan(0)
  })

  it("shows everything before anything is typed", () => {
    expect(found("")).toHaveLength(trackers.length)
    expect(found("  ")).toHaveLength(trackers.length)
  })
})
