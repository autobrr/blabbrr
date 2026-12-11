import { describe, expect, it } from "vitest"

import { completeNick } from "./completion"

const nicks = ["zeus", "zeph", "Kira", "kira"]

describe("completeNick", () => {
  it("addresses a nick at the start of the line and cycles on the next press", () => {
    const first = completeNick("ze", 2, nicks, null)
    expect(first).toMatchObject({ text: "zeus: ", caret: 6 })
    const second = completeNick(first!.text, first!.caret, nicks, first)
    expect(second).toMatchObject({ text: "zeph: ", caret: 6 })
    const third = completeNick(second!.text, second!.caret, nicks, second)
    expect(third).toMatchObject({ text: "zeus: ", caret: 6 })
  })

  it("completes in the middle of a line without the colon and keeps what follows", () => {
    expect(completeNick("ask ki about it", 6, nicks, null)).toMatchObject({ text: "ask Kira  about it", caret: 9 })
  })

  it("offers each nick once whatever its case", () => {
    const first = completeNick("ki", 2, nicks, null)
    const second = completeNick(first!.text, first!.caret, nicks, first)
    expect(second?.text).toBe("Kira: ")
  })

  it("starts over when the text changed since the last completion", () => {
    const first = completeNick("ze", 2, nicks, null)
    expect(completeNick("zeus: k", 7, nicks, first)).toMatchObject({ text: "zeus: Kira ", index: 0 })
  })

  it("does nothing without a stem, without candidates or without a match", () => {
    expect(completeNick("hello ", 6, nicks, null)).toBeNull()
    expect(completeNick("", 0, nicks, null)).toBeNull()
    expect(completeNick("ze", 2, [], null)).toBeNull()
    expect(completeNick("xy", 2, nicks, null)).toBeNull()
  })
})
