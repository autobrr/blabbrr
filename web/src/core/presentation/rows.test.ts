import { describe, expect, it } from "vitest"

import type { Message } from "@/protocol"

import { buildRows, messageActions, statusSummary } from "./rows"

const noon = new Date(2026, 4, 10, 12, 0, 0).getTime()

function line(id: number, extra: Partial<Message> = {}): Message {
  return { id, buffer: 1, ts: noon + id * 1000, kind: "message", nick: "zeph", text: `line ${id}`, self: false, highlight: false, ...extra }
}

function shape(rows: ReturnType<typeof buildRows>): string[] {
  return rows.map((row) => {
    switch (row.kind) {
      case "message":
        return `${row.message.id}${row.lead ? "L" : ""}${row.showReply ? "R" : ""}`
      case "status":
        return `status:${row.messages.map((message) => message.id).join("+")}`
      case "day":
      case "unread":
        return row.kind
      default:
        return row satisfies never
    }
  })
}

describe("buildRows", () => {
  it("returns no rows for no messages", () => {
    expect(buildRows([], null, 5, "grouped")).toEqual([])
  })

  it("groups a run from one nick and starts a new group on a new nick or a long pause", () => {
    const rows = buildRows([line(1), line(2), line(3, { nick: "kira" }), line(4, { nick: "kira", ts: noon + 400_000 })], null, null, "grouped")
    expect(shape(rows)).toEqual(["1L", "2", "3L", "4L"])
  })

  it("keeps a relayed speaker apart from a nick of the same name on IRC and from another relay", () => {
    const rows = buildRows([line(1, { via: "Bridge" }), line(2, { via: "Bridge" }), line(3), line(4, { via: "Other" })], null, null, "grouped")
    expect(shape(rows)).toEqual(["1L", "2", "3L", "4L"])
  })

  it("continues a group across a chunk boundary only when the earlier line is known", () => {
    expect(shape(buildRows([line(2)], line(1), null, "grouped"))).toEqual(["2L"])
    expect(shape(buildRows([line(1), line(2)], null, null, "grouped"))).toEqual(["1L", "2"])
  })

  it("folds joins and parts into one status row and breaks the fold on a real line", () => {
    const rows = buildRows([line(1, { kind: "join" }), line(2, { kind: "quit" }), line(3), line(4, { kind: "part" })], null, null, "grouped")
    expect(shape(rows)).toEqual(["status:1+2", "3L", "status:4"])
  })

  it("keeps a topic change out of the fold", () => {
    expect(shape(buildRows([line(1, { kind: "join" }), line(2, { kind: "topic" })], null, null, "grouped"))).toEqual(["status:1", "2L"])
  })

  it("puts the unread line before the first unseen message and only when the seen side is known", () => {
    expect(shape(buildRows([line(4), line(5), line(6)], line(3), 4, "grouped"))).toEqual(["4L", "unread", "5L", "6"])
    expect(shape(buildRows([line(5), line(6)], null, 4, "grouped"))).toEqual(["5L", "6"])
    expect(shape(buildRows([line(5)], line(4), 4, "grouped"))).toEqual(["unread", "5L"])
  })

  it("adds a day row when the date changes", () => {
    const next = line(2, { ts: noon + 86_400_000 })
    expect(shape(buildRows([line(1), next], null, null, "grouped"))).toEqual(["1L", "day", "2L"])
  })

  it("shows reply context only when the target is not among the last three lines", () => {
    const reply = (to: number) => ({ to, nick: "zeph", snippet: "x", certainty: "addressed" as const })
    const rows = buildRows([line(1), line(2), line(3), line(4), line(5, { nick: "kira", reply: reply(4) }), line(6, { nick: "kira", reply: reply(1) })], null, null, "grouped")
    expect(shape(rows)).toEqual(["1L", "2", "3", "4", "5L", "6LR"])
  })

  it("shows a quote that came with the line as context even when the target is the line above, so the quote never shows as raw text", () => {
    const quoted = { to: 4, nick: "zeph", snippet: "x", certainty: "addressed" as const, body: "same here" }
    expect(shape(buildRows([line(3), line(4), line(5, { nick: "kira", reply: quoted })], null, null, "grouped"))).toEqual(["3L", "4", "5LR"])
  })
})

describe("buildRows with a status mode", () => {
  const busy = [line(1, { kind: "join" }), line(2, { kind: "quit" }), line(3), line(4, { kind: "nick" }), line(5, { kind: "mode" }), line(6, { kind: "kick" }), line(7)]

  it("gives each status line its own row when asked", () => {
    expect(shape(buildRows(busy, null, null, "each"))).toEqual(["status:1", "status:2", "3L", "status:4", "status:5", "6L", "7L"])
  })

  it("leaves out joins, leaves, nick and mode changes when they are hidden, but keeps kicks", () => {
    expect(shape(buildRows(busy, null, null, "hidden"))).toEqual(["3L", "6L", "7L"])
  })

  it("keeps a person's lines together when the joins between them are hidden", () => {
    expect(shape(buildRows([line(1), line(2, { kind: "join", nick: "kira" }), line(3)], null, null, "hidden"))).toEqual(["1L", "3"])
  })

  it("still marks the first unread line when the lines around the mark are hidden", () => {
    expect(shape(buildRows([line(1), line(2, { kind: "join" }), line(3, { kind: "part" }), line(4)], null, 2, "hidden"))).toEqual(["1L", "unread", "4L"])
  })
})

describe("statusSummary", () => {
  it("names up to two nicks and counts the rest", () => {
    const joins = ["a", "b", "c", "d"].map((nick, index) => line(index + 1, { kind: "join", nick }))
    expect(statusSummary(joins)).toBe("a, b and 2 more joined")
    expect(statusSummary([...joins.slice(0, 2), line(9, { kind: "quit", nick: "z" })])).toBe("a and b joined; z left")
  })

  it("is empty for no messages", () => {
    expect(statusSummary([])).toBe("")
  })
})

describe("message controls", () => {
  it("labels the author and only links replies that have a visible preview", () => {
    for (const certainty of ["addressed", "explicit", "quoted", "tagged"] as const) {
      const reply = { to: 4, nick: "silt", snippet: "earlier", certainty }
      const message = line(6, { reply })
      expect(messageActions(message, false)).toEqual({ replyLabel: "Reply to zeph", context: undefined })
      expect(messageActions(message, true).context).toEqual({
        ...reply, hint: certainty === "addressed" ? "Probably a reply to this message. Jump to it." : "Jump to the message this replies to",
      })
    }
    expect(messageActions(line(6), true).context).toBeUndefined()
  })
})
