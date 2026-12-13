import { expect, it } from "vitest"

import { copyTranscript, createCopyFeedback } from "./transcript"

it("copies only selected fields and preserves whitespace inside the selection", () => {
  for (let mask = 0; mask < 64; mask++) {
    const time = mask & 1 ? "09:00" : ""
    const author = mask & 2 ? "@pine" : ""
    const via = mask & 4 ? "via bridge" : ""
    const replyNick = mask & 8 ? "elm" : ""
    const replyText = mask & 16 ? "one  two" : ""
    const body = mask & 32 ? " 🦀\n海 " : ""
    const copy = copyTranscript([{ body: "first" }, { time, author, via, replyNick, replyText, body }, { body: "last" }])
    const middle = [time, `${author} ${via}`.trim(), `${replyNick} ${replyText}`.trim(), body].filter(Boolean)
    expect(copy).toBe(middle.length ? "first\n" + middle.join("\t") + "\nlast" : "first\nlast")
  }
})

it("acknowledges only the newest attempt for each message and forgets requests when leaving a room", () => {
  const feedback = createCopyFeedback()
  const first = feedback.begin(1)
  const other = feedback.begin(2)
  const latest = feedback.begin(1)
  expect(feedback.finish(1, first, true)).toBeNull()
  expect(feedback.finish(2, other, true)).toBe(true)
  expect(feedback.finish(1, latest, false)).toBe(false)
  expect(feedback.finish(1, latest, true)).toBeNull()
  const old = feedback.begin(1)
  const oldOther = feedback.begin(2)
  feedback.clear()
  const current = feedback.begin(1)
  expect(feedback.finish(2, oldOther, true)).toBeNull()
  expect(feedback.finish(1, old, true)).toBeNull()
  expect(feedback.finish(1, current, true)).toBe(true)
})
