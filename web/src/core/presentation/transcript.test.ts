import { expect, it } from "vitest"

import { copyTranscript } from "./transcript"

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
