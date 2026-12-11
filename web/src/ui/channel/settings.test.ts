import { describe, expect, it } from "vitest"

import { createTimeline, type Timeline } from "@/core/timeline"
import type { Message } from "@/protocol"

import { applied, changed, entryCredit, entrySlot, lastOutsideChange, limitText, shown, type Changes, type Settings } from "./settings"

const base: Settings = {
  moderated: false,
  inviteOnly: true,
  topicLock: true,
  key: "hunter2",
  limit: 40,
  lists: [
    { name: "bans", entries: [{ mask: "troll!*@*" }, { mask: "*!*@spam.example" }] },
    { name: "quiets", entries: [{ mask: "troll!*@*" }] },
  ],
}

describe("a confirmed change to the channel settings", () => {
  it("turns a switch on or off", () => {
    expect(applied(base, { kind: "moderated", on: true }).moderated).toBe(true)
    expect(applied(base, { kind: "inviteOnly" }).inviteOnly).toBe(false)
    expect(applied(base, { kind: "topicLock", on: false }).topicLock).toBe(false)
  })

  it("sets or lifts the key", () => {
    expect(applied(base, { kind: "key", on: true, text: " open sesame " }).key).toBe("open sesame")
    expect(applied(base, { kind: "key", text: "hunter2" }).key).toBeUndefined()
  })

  it("sets or lifts the user limit", () => {
    expect(applied(base, { kind: "limit", on: true, text: "12" }).limit).toBe(12)
    expect(applied(base, { kind: "limit" }).limit).toBeUndefined()
  })

  it("lifts an entry from its own list only", () => {
    const after = applied(base, { kind: "unban", mask: "troll!*@*" })
    expect(after.lists[0]?.entries).toEqual([{ mask: "*!*@spam.example" }])
    expect(after.lists[1]?.entries).toEqual([{ mask: "troll!*@*" }])
  })

  it("leaves the settings alone for a change that is not about them", () => {
    expect(applied(base, { kind: "kick", nick: "troll" })).toBe(base)
    expect(applied(base, { kind: "unban" })).toBe(base)
  })
})

describe("the words around a list entry", () => {
  const now = Date.parse("2026-12-11T20:00:00Z")

  it("says who set it and when", () => {
    expect(entryCredit({ mask: "x", by: "ChanServ", at: "2026-12-11T09:30:00Z" }, now)).toMatch(/^Set by ChanServ today at \d\d:\d\d$/)
    expect(entryCredit({ mask: "x", by: "ChanServ" }, now)).toBe("Set by ChanServ")
    expect(entryCredit({ mask: "x" }, now)).toBe("")
    expect(entryCredit({ mask: "x", at: "not a date" }, now)).toBe("")
  })
})

describe("a user limit typed into the box", () => {
  it("takes a whole number above zero", () => {
    expect(limitText(" 50 ")).toBe("50")
    expect(limitText("0")).toBeNull()
    expect(limitText("-3")).toBeNull()
    expect(limitText("4.5")).toBeNull()
    expect(limitText("")).toBeNull()
  })
})

describe("what the panel shows while changes are on their way", () => {
  it("shows a switch the way it was asked for until the server answers", () => {
    const sending: Changes = changed(new Map(), "moderated", { state: "sending", action: { kind: "moderated", on: true } })
    expect(shown(base, sending).moderated).toBe(true)
    expect(shown(base, changed(sending, "moderated", { state: "failed", reason: "no" })).moderated).toBe(false)
    expect(shown(base, changed(sending, "moderated", null))).toBe(base)
  })

  it("keeps a key, a limit and a list entry as they are until the server confirms", () => {
    const sending: Changes = new Map([
      ["key", { state: "sending", action: { kind: "key", text: "hunter2" } }],
      ["limit", { state: "sending", action: { kind: "limit" } }],
      [entrySlot("bans", "troll!*@*"), { state: "sending", action: { kind: "unban", mask: "troll!*@*" } }],
    ])
    expect(shown(base, sending)).toBe(base)
  })

  it("shows a confirmed change before the next read of the channel arrives", () => {
    const landed: Changes = new Map([
      ["key", { state: "landed", action: { kind: "key", text: "hunter2" } }],
      [entrySlot("bans", "troll!*@*"), { state: "landed", action: { kind: "unban", mask: "troll!*@*" } }],
    ])
    const view = shown(base, landed)
    expect(view.key).toBeUndefined()
    expect(view.lists[0]?.entries).toEqual([{ mask: "*!*@spam.example" }])
  })
})

describe("a mode change someone else made", () => {
  const line = (id: number, extra: Partial<Message> = {}): Message => ({ id, buffer: 1, ts: id, kind: "message", nick: "pal", text: "", self: false, highlight: false, ...extra })
  const holding = (messages: Message[], edge: Timeline["edge"] = { kind: "attached" }): Timeline => ({ ...createTimeline(null, null), chunks: [{ key: "a", messages }], edge })

  it("is found at the newest end of the timeline", () => {
    expect(lastOutsideChange(undefined)).toBeNull()
    expect(lastOutsideChange(holding([line(1), line(2, { kind: "mode" }), line(3), line(4, { kind: "mode", self: true })]))).toBe(2)
    expect(lastOutsideChange(holding([line(1)]))).toBeNull()
  })

  it("is found in the live tail while the reader looks at older lines", () => {
    const older = [line(1, { kind: "mode" })]
    expect(lastOutsideChange(holding(older, { kind: "detached", floor: 1, tail: [line(9, { kind: "mode" })], behind: true }))).toBe(9)
    expect(lastOutsideChange(holding(older, { kind: "detached", floor: 1, tail: [line(9)], behind: true }))).toBe(1)
  })
})
