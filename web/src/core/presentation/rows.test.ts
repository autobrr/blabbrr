import { describe, expect, it } from "vitest"

import { nickFinder, noNicks } from "@/core/roster"
import { rowBlocks } from "@/core/timeline"
import type { Message } from "@/protocol"

import { buildRows, landingRow, messageActions, statusSummary, timelineJumps } from "./rows"
import { messageBody } from "./styled"

const noon = new Date(2026, 4, 10, 12, 0, 0).getTime()

function line(id: number, extra: Partial<Message> = {}): Message {
  return { id, buffer: 1, ts: noon + id * 1000, kind: "message", nick: "zeph", text: `line ${id}`, self: false, highlight: false, ...extra }
}

function shape(rows: ReturnType<typeof buildRows>): string[] {
  return rows.map((row) => {
    switch (row.kind) {
      case "message":
        return `${row.message.id}${row.lead ? "L" : ""}${row.showReply ? "R" : ""}`
      case "activity":
        if (row.activity.kind === "event") return `event:${row.message.id}`
        return "status:" + (row.activity.kind === "group" ? row.activity.lines.map((line) => line.id).join("+") : String(row.message.id))
      case "day":
      case "unread":
        return row.kind
      default:
        return row satisfies never
    }
  })
}

describe("channel references in messages", () => {
  it("keeps punctuation, URL fragments and embedded hashes separate", () => {
    const text = 'Try (#channel_name), #c++,#other! “#café” or ##chat.net… [#Help[EU]]. #. C#help HtTpS://example.org/docs#section.'
    const body = messageBody(line(1, { text }), false, noNicks)
    expect(body.links).toEqual([
      ...["#channel_name", "#c++", "#other", "#café", "##chat.net", "#Help[EU]"].map(channel => ({ buffer: 1, channel })),
      "HtTpS://example.org/docs#section",
    ])
    expect(body.pieces.map(piece => piece.text).join("")).toBe(text)
  })

  it("leaves international sentence punctuation outside channel names and previews only web links", () => {
    const text = "هل #help؟ #room؛ #日本語。 #group！ #🦉help\u{11047} #c++ https://example.org/a#one https://example.org/b"
    const body = messageBody(line(1, { text }), false, noNicks)
    expect(body.links).toEqual([
      ...["#help", "#room", "#日本語", "#group", "#🦉help", "#c++"].map(channel => ({ buffer: 1, channel })),
      "https://example.org/a#one", "https://example.org/b",
    ])
    expect(body.previews).toEqual(["https://example.org/a#one", "https://example.org/b"])
    expect(body.pieces.map(piece => piece.text).join("")).toBe(text)
  })

  it("previews the first five distinct web links in the visible quote and keeps every inline link", () => {
    const urls = ["one", "two", "three", "four", "five", "six"].map(name => "https://example.test/" + name)
    const body = "> #room https://example.test/one, " + urls.join(" ")
    const reply = { to: 1, nick: "ash", snippet: "https://earlier.test/", certainty: "quoted" as const, body }
    const shown = messageBody(line(2, { text: reply.snippet + " " + body, reply }), true, noNicks)
    expect(shown.quote).toBe(true)
    expect(shown.previews).toEqual(urls.slice(0, 5))
    expect(shown.links).toEqual([{ buffer: 1, channel: "#room" }, urls[0], ...urls])
  })

  it("keeps one link across styles and nicknames inside a quoted reply", () => {
    const style = [{ text: "ash: > #bi" }, { text: "rch", bold: true }, { text: "?" }]
    const reply = { to: 1, nick: "ash", snippet: "hello", certainty: "explicit" as const, body: "> #birch?" }
    const body = messageBody(line(2, { text: "ash: > #birch?", style, reply }), true, nickFinder(["birch"]))
    expect(body.quote).toBe(true)
    expect(body.links).toEqual([{ buffer: 1, channel: "#birch" }])
    expect(body.pieces).toEqual([
      { text: "#bi", look: null, link: 0, nick: null },
      { text: "rch", look: { bold: true }, link: 0, nick: null },
      { text: "?", look: null, link: -1, nick: null },
    ])
  })
})

describe("buildRows", () => {
  it("returns no rows for no messages", () => {
    expect(buildRows([], null, 5, "grouped")).toEqual([])
  })

  it("groups a run from one nick and starts a new group on a new nick or a long pause", () => {
    const rows = buildRows([line(1), line(2), line(3, { nick: "kira" }), line(4, { nick: "kira", ts: noon + 400_000 })], null, null, "grouped")
    expect(shape(rows)).toEqual(["1L", "2", "3L", "4L"])
  })

  it("shows a new author line when a speaker gains or loses a role", () => {
    const messages = [line(1), line(2, { role: "voice" }), line(3, { role: "voice" }), line(4, { role: "op" }), line(5)]
    const rows = buildRows(messages, null, null, "grouped")
    expect(rows.flatMap((row) => row.kind === "message" ? [row.lead] : [])).toEqual([true, true, false, true, true])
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
    expect(shape(buildRows([line(1, { kind: "join" }), line(2, { kind: "topic" })], null, null, "grouped"))).toEqual(["status:1", "event:2"])
  })

  it("uses the new nick once when Quassel records a self rename without the old nick", () => {
    const rows = buildRows([
      line(1, { kind: "nick", self: true, nick: "nova", text: "nova" }),
      line(2, { kind: "nick", self: true, nick: "nova", text: "Nova" }),
      line(3, { kind: "nick", nick: "alpha", text: "beta" }),
    ], null, null, "each")
    expect(rows).toMatchObject([
      { activity: { text: "You are now known as nova" } },
      { activity: { text: "nova is now Nova" } },
      { activity: { text: "alpha is now beta" } },
    ])
  })

  it("sets the reason of a kick apart from the nick", () => {
    const told = (text: string) => buildRows([line(1, { kind: "kick", text })], null, null, "grouped")
    expect(told("bob please keep it civil")).toMatchObject([{ activity: { text: "zeph kicked bob (please keep it civil)" } }])
    expect(told("bob")).toMatchObject([{ activity: { text: "zeph kicked bob" } }])
  })

  it("preserves Quassel topic announcements and formats changes with a sender", () => {
    const announcement = 'alpha has changed topic for #room to: "topic"'
    const translated = "Kein Thema für #room gesetzt."
    const rows = buildRows([
      line(1, { kind: "topic", nick: "", text: announcement }),
      line(2, { kind: "topic", nick: "", text: translated }),
      line(3, { kind: "topic", nick: "alpha", text: "topic" }),
      line(4, { kind: "topic", nick: "alpha", text: "" }),
    ], null, null, "grouped")
    expect(rows).toMatchObject([
      { activity: { kind: "event", text: announcement } },
      { activity: { kind: "event", text: translated } },
      { activity: { kind: "event", text: "alpha changed the topic to: topic" } },
      { activity: { kind: "event", text: "alpha removed the topic" } },
    ])
  })

  it("puts the unread line before the first unseen message and only when the seen side is known", () => {
    expect(shape(buildRows([line(4), line(5), line(6)], line(3), 4, "grouped"))).toEqual(["4L", "unread", "5L", "6"])
    const chunks = [{ key: "page", messages: [line(5), line(6)] }]
    for (const hasOlder of [true, false]) {
      const rows = rowBlocks({ chunks, divider: 4, hasOlder }, "grouped").flatMap(({ chunk, before, divider }) =>
        buildRows(chunk.messages, before, divider, "grouped"))
      expect(shape(rows)).toEqual(hasOlder ? ["5L", "6"] : ["unread", "5L", "6"])
    }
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
    expect(shape(buildRows(busy, null, null, "each"))).toEqual(["status:1", "status:2", "3L", "status:4", "status:5", "event:6", "7L"])
  })

  it("leaves out joins, leaves, nick and mode changes when they are hidden, but keeps kicks", () => {
    expect(shape(buildRows(busy, null, null, "hidden"))).toEqual(["3L", "event:6", "7L"])
  })

  it("keeps a person's lines together when the joins between them are hidden", () => {
    expect(shape(buildRows([line(1), line(2, { kind: "join", nick: "kira" }), line(3)], null, null, "hidden"))).toEqual(["1L", "3"])
  })

  it("keeps every activity group on one side of midnight and one side of the read marker", () => {
    for (const day of [false, true]) {
      for (const unread of [false, true]) {
        const messages = Array.from({ length: 4 }, (_, i) => line(i + 1, { kind: "join", ts: noon + (day && i >= 2 ? 86_400_000 : 0) }))
        const rows = buildRows(messages, null, unread ? 2 : null, "grouped")
        const breaks = [...(day ? ["day"] : []), ...(unread ? ["unread"] : [])]
        expect(shape(rows)).toEqual(breaks.length ? ["status:1+2", ...breaks, "status:3+4"] : ["status:1+2+3+4"])
      }
    }
  })

  it("still marks the first unread line when the lines around the mark are hidden", () => {
    expect(shape(buildRows([line(1), line(2, { kind: "join" }), line(3, { kind: "part" }), line(4)], null, 2, "hidden"))).toEqual(["1L", "unread", "4L"])
  })
})

it("lands on rendered messages, folded activity or the closest visible fallback", () => {
  const messages = [line(1), line(2, { kind: "join" }), line(3, { kind: "part" }), line(6)]
  const timeline = { chunks: [{ key: "a", messages }], hasOlder: false, divider: 3 }
  expect(landingRow(timeline, "grouped", 3)?.key).toBe("s2")
  expect(landingRow(timeline, "each", 3)?.key).toBe("s3")
  expect(landingRow(timeline, "hidden", 3)?.key).toBe("m6")
  expect(landingRow(timeline, "hidden", 0)?.key).toBe("m1")
  expect(landingRow(timeline, "grouped", 4)?.key).toBe("m6")
  expect(landingRow(timeline, "grouped", 7)?.key).toBe("m6")
  expect(landingRow({ ...timeline, chunks: [] }, "grouped", 1)).toBeUndefined()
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
      expect(messageActions(message, false)).toEqual({
        replyLabel: "Reply to zeph", context: undefined, bookmark: "Bookmark message", save: true,
        unread: "Mark as unread", link: `?buffer=${message.buffer}&message=6`,
      })
      expect(messageActions({ ...message, self: true, bookmarked: true }, false)).toMatchObject({
        unread: null, bookmark: "Remove bookmark", save: false,
      })
      expect(messageActions(message, true).context).toEqual({
        ...reply, hint: certainty === "addressed" ? "Probably a reply to this message. Jump to it." : "Jump to the message this replies to",
      })
    }
    expect(messageActions(line(6), true).context).toBeUndefined()
  })
})

describe("timeline jumps", () => {
  const ready = { status: "ready", divider: 7, edge: { kind: "attached" }, following: true, unseen: { count: 0, mentions: 0 } } as const

  it("offers the last read line on a ready conversation and hides both actions while loading", () => {
    expect(timelineJumps(ready, "channel")).toEqual({ unread: { id: 7, text: "Jump to where you left off" }, latest: null })
    expect(timelineJumps(ready, "server").unread).toBeNull()
    expect(timelineJumps({ ...ready, divider: null }, "query").unread).toBeNull()
    for (const status of ["loading", "failed"] as const) {
      expect(timelineJumps({ ...ready, status, following: false }, "query")).toEqual({ unread: null, latest: null })
    }
  })

  it("prioritizes mentions over message counts and keeps a way back from detached history", () => {
    for (const [count, mentions, text] of [[0, 0, "Jump to latest"], [1, 0, "1 new message"], [3, 0, "3 new messages"], [3, 1, "1 new mention"], [3, 2, "2 new mentions"]] as const) {
      expect(timelineJumps({ ...ready, following: false, unseen: { count, mentions } }, "query").latest).toEqual({ text, mentions: mentions > 0 })
    }
    const edge = { kind: "detached", floor: null, tail: [], behind: true } as const
    expect(timelineJumps({ ...ready, edge }, "channel").latest?.text).toBe("Jump to latest")
  })
})

describe("joins and leaves in the margin", () => {
  const margin = (messages: Message[], divider: number | null = null) => buildRows(messages, null, divider, "margin")
  const lines = (rows: ReturnType<typeof buildRows>) =>
    rows.flatMap((row) => row.kind === "activity" && row.activity.kind === "margin" ? [row.activity.lines] : [])

  it("sets every event after the message it follows and keeps the author's messages together", () => {
    const rows = margin([
      line(1),
      line(2, { kind: "join", nick: "ash", text: "" }),
      line(3, { kind: "part", nick: "ash", text: "" }),
      line(4, { kind: "nick", nick: "ash", text: "birch" }),
      line(5),
    ])
    expect(rows.map((row) => row.kind)).toEqual(["message", "activity", "message"])
    expect(lines(rows)[0]?.map(({ id, mark }) => [id, mark])).toEqual([[2, "came"], [3, "left"], [4, "other"]])
    expect(rows.at(-1)).toMatchObject({ kind: "message", lead: false })
  })

  it.each(["kick", "topic", "error"] as const)("leaves a %s in the conversation", (kind) => {
    const rows = margin([line(1), line(2, { kind, text: "news" })])
    expect(rows.at(-1)).toMatchObject({ kind: "activity", activity: { kind: "event" } })
  })

  it("puts the unread line on the next message", () => {
    const rows = margin([line(1), line(2, { kind: "join", text: "" }), line(3)], 1)
    expect(rows.map((row) => row.kind)).toEqual(["message", "activity", "unread", "message"])
  })

  it("keeps one group when its events fall in several chunks", () => {
    const join = (id: number) => line(id, { kind: "join", nick: `n${id}`, text: "" })
    const chunks = [
      { key: "a", messages: [line(1), join(2)] },
      { key: "b", messages: [join(3), join(4)] },
      { key: "c", messages: [join(5), line(6)] },
    ]
    const timeline = { chunks, divider: null, hasOlder: false }
    const blocks = rowBlocks(timeline, "margin")
    const rows = blocks.flatMap(({ chunk, before, divider }) => buildRows(chunk.messages, before, divider, "margin"))
    expect(rows.map((row) => row.kind)).toEqual(["message", "activity", "message"])
    expect(lines(rows)[0]?.map(({ id }) => id)).toEqual([2, 3, 4, 5])
    expect(rowBlocks(timeline, "margin").every(({ chunk }, i) => chunk === blocks[i]?.chunk)).toBe(true)
  })

  it("reads out the newest seven and counts the rest", () => {
    const rows = margin([line(1), ...Array.from({ length: 9 }, (_, i) => line(i + 2, { kind: "join", nick: `n${i}`, text: "" }))])
    const row = rows.at(-1)
    expect(row?.kind === "activity" && row.activity.text).toMatch(/n2.*n8.*, and 2 earlier$/)
  })
})
