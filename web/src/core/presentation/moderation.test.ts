import { describe, expect, it } from "vitest"

import { members, type ModerationKind } from "@/protocol"

import { maskFor, moderationPrompt, movesFor } from "./moderation"

const everything: ModerationKind[] = ["kick", "ban", "unban", "quiet", "unquiet", "op", "deop", "voice", "devoice", "topic", "invite"]
const labels = (moves: ReturnType<typeof movesFor>) => moves.map((group) => group.map((move) => move.label))

describe("movesFor", () => {
  it("offers an op everything that fits a plain member", () => {
    expect(labels(movesFor(everything, "op", { nick: "pal" }))).toEqual([
      ["Give op", "Give voice"],
      ["Quiet…", "Kick…", "Ban…"],
    ])
  })

  it("offers to take away what they hold, and nothing they already have", () => {
    expect(labels(movesFor(everything, "op", { nick: "pal", role: "op" }))).toEqual([["Take op"], ["Quiet…", "Kick…", "Ban…"]])
    expect(labels(movesFor(everything, "op", { nick: "pal", role: "voice" }))).toEqual([
      ["Give op", "Take voice"],
      ["Quiet…", "Kick…", "Ban…"],
    ])
  })

  it("leaves alone someone who outranks you", () => {
    expect(labels(movesFor(everything, "op", { nick: "boss", role: "owner" }))).toEqual([[], []])
    expect(labels(movesFor(["kick", "ban", "quiet", "voice", "devoice", "topic", "invite"], "halfop", { nick: "boss", role: "op" }))).toEqual([[], []])
  })

  it("follows what the server lets you do", () => {
    expect(labels(movesFor(["kick", "ban", "unban", "voice", "devoice", "topic", "invite"], "halfop", { nick: "pal" }))).toEqual([["Give voice"], ["Kick…", "Ban…"]])
    expect(labels(movesFor(["topic", "invite"], "voice", { nick: "pal" }))).toEqual([[], []])
    expect(labels(movesFor([], undefined, { nick: "pal" }))).toEqual([[], []])
  })

  it("marks the moves that ask first", () => {
    const [quick, asked] = movesFor(everything, "op", { nick: "pal" })
    expect(quick?.every((move) => !move.asks)).toBe(true)
    expect(asked?.every((move) => move.asks)).toBe(true)
  })
})

describe("maskFor", () => {
  it("names the nick or the host", () => {
    expect(maskFor({ nick: "pal", host: "pal.example" }, "nick")).toBe("pal!*@*")
    expect(maskFor({ nick: "pal", host: "pal.example" }, "host")).toBe("*!*@pal.example")
    expect(maskFor({ nick: "pal" }, "host")).toBeNull()
  })

  it("names the account in the form this server bans it", () => {
    expect(maskFor({ nick: "pal", account: "palacct" }, "account", "$a:")).toBe("$a:palacct")
    expect(maskFor({ nick: "pal", account: "palacct" }, "account", undefined)).toBeNull()
    expect(maskFor({ nick: "pal" }, "account", "~a:")).toBeNull()
  })
})

describe("the member list from the server", () => {
  it("says how this server bans an account, and copes when it says nothing", () => {
    expect(members.parse({ members: [{ nick: "pal", account: "palacct" }], may: ["ban"], byAccount: { ban: "$a:", quiet: "$a:" } }).byAccount).toEqual({ ban: "$a:", quiet: "$a:" })
    expect(members.parse({ members: [], may: [], byAccount: null }).byAccount).toEqual({ ban: undefined, quiet: undefined })
    expect(members.parse({ members: [{ nick: "pal", account: 7 }], may: [] }).members[0]?.account).toBeUndefined()
  })
})

describe("moderationPrompt", () => {
  const target = { nick: "pal", host: "pal.example" }
  it("starts a ban by nick with an immediate kick and lets the operator opt out", () => {
    const prompt = moderationPrompt("ban", target, "#room", "$a:", {})
    expect(prompt.request).toEqual({ kind: "ban", nick: "pal", reach: "nick", kick: true })
    expect(prompt.scope?.choices.map(({ value, enabled }) => [value, enabled])).toEqual([["nick", true], ["host", true], ["account", false]])
    expect(moderationPrompt("ban", target, "#room", "$a:", { kick: false, reach: "host", reason: "  spam  " }).request)
      .toEqual({ kind: "ban", nick: "pal", reach: "host", kick: false, reason: "spam" })
  })

  it("never falls back to a different mask or submits a hidden field", () => {
    const draft = { reach: "account", kick: true, reason: "spam" } as const
    expect(moderationPrompt("ban", target, "#room", "$a:", draft).request).toBeNull()
    const quiet = moderationPrompt("quiet", target, "#room", undefined, { ...draft, reach: "host" })
    expect(quiet.scope?.choices.map(({ value }) => value)).toEqual(["nick", "host"])
    expect(quiet.request).toEqual({ kind: "quiet", nick: "pal", reach: "host" })
    expect(moderationPrompt("kick", target, "#room", undefined, draft).request).toEqual({ kind: "kick", nick: "pal", reason: "spam" })
  })
})
