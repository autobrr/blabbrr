import { describe, expect, it } from "vitest"

import { buffer, type NetworkStatus } from "@/protocol"
import { topicEditor } from "./channel"
import { conversationTarget, roomMenu, unreadTarget, type Collapsed } from "./sidebar"

it("walks unread conversations in both directions in sidebar order and skips closed and muted chats", () => {
  const network: NetworkStatus = { id: 4, name: "Coast", phase: "ready", nick: "owl", muted: false, revision: 1 }
  const networks = [{ ...network, id: 5 }, network]
  const chat = buffer.parse({ id: 2, network: 4, name: "#lounge", kind: "channel", readUpTo: 4, newest: 9, unread: 2, mentions: 0 })
  const buffers = [chat, { ...chat, id: 3, muted: true }, { ...chat, id: 4, closed: true }, { ...chat, id: 5, network: 5 }, { ...chat, id: 6, network: 5 }]
  expect(unreadTarget(networks, buffers, 2, false, false)).toEqual({ room: 5, after: 4 })
  expect(unreadTarget(networks, buffers, 5, false, true)?.room).toBe(2)
  expect(unreadTarget(networks, buffers, 2, false, true)?.room).toBe(6)
  expect(unreadTarget(networks, buffers.slice(0, 3), 2, false, false)).toBeNull()
})

describe("conversationTarget", () => {
  const network: NetworkStatus = { id: 1, name: "Coast", phase: "ready", nick: "owl", muted: false, revision: 1 }
  const networks = [network, { ...network, id: 2 }, { ...network, id: 3, muted: true }]
  const chat = buffer.parse({ id: 11, network: 1, name: "#lounge", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const rooms = [
    { ...chat, id: 10, kind: "server" as const }, chat, { ...chat, id: 12, muted: true }, { ...chat, id: 13, closed: true }, { ...chat, id: 14 },
    { ...chat, id: 20, network: 2, kind: "server" as const }, { ...chat, id: 21, network: 2 }, { ...chat, id: 22, network: 2, pinned: true },
    { ...chat, id: 23, network: 2, kind: "query" as const },
    { ...chat, id: 30, network: 3, kind: "server" as const }, { ...chat, id: 31, network: 3 }, { ...chat, id: 32, network: 3 },
  ]
  const open: Collapsed = { pinned: false, direct: false, following: false, muted: false, networks: [] }
  const step = (active: number | null, collapsed: Partial<Collapsed> = {}, backwards = false, buffers = rooms, gather = true) =>
    conversationTarget(networks, buffers, active, gather, { ...open, ...collapsed }, backwards)
  const walk = (start: number, collapsed: Partial<Collapsed> = {}, backwards = false, buffers = rooms) => {
    const visited = [start]
    for (;;) {
      const next = step(visited.at(-1)!, collapsed, backwards, buffers)
      if (next === null || next === start) return visited
      expect(visited).not.toContain(next)
      visited.push(next)
    }
  }
  const change = (id: number, patch: Partial<typeof chat>) => rooms.map((room) => room.id === id ? { ...room, ...patch } : room)

  it("visits every visible row in sidebar order, wraps, and never stops at server messages or closed chats", () => {
    expect(walk(22)).toEqual([22, 23, 11, 12, 14, 21, 31, 32])
    expect(walk(22, {}, true)).toEqual([22, 32, 31, 21, 14, 12, 11, 23])
    expect(step(null)).toBe(22)
    expect(step(null, {}, true)).toBe(32)
    expect(step(32, {}, false, rooms, false)).toBe(22)
  })

  it("follows the narrow DMs list even when its network is in the collapsed Muted group", () => {
    const chats = [...rooms, { ...chat, id: 33, network: 3, kind: "query" as const }]
    const folded = { pinned: true, direct: true, muted: true, networks: [3] }
    expect(step(11, folded, true, chats)).toBe(21)
    const narrow = { ...folded, overview: true }
    expect(walk(11, narrow, false, chats)).toEqual([11, 12, 14, 21, 22, 23, 33])
    expect(step(11, narrow, true, chats)).toBe(33)
    expect(step(33, narrow, false, chats)).toBe(11)
  })

  it("skips the rows of each collapsed group", () => {
    expect(walk(11, { pinned: true })).toEqual([11, 12, 14, 21, 31, 32, 23])
    expect(walk(11, { direct: true })).toEqual([11, 12, 14, 21, 31, 32, 22])
    expect(walk(22, { following: true })).toEqual([22, 23, 31, 32])
    expect(walk(22, { muted: true })).toEqual([22, 23, 11, 12, 14, 21])
  })

  it("stops only at unread rows under a collapsed network", () => {
    const unread = change(14, { unread: 2, newest: 2 })
    expect(step(23, { networks: [1] }, false, unread)).toBe(14)
    expect(step(14, { networks: [1] }, false, unread)).toBe(21)
    expect(step(21, { networks: [1] }, true)).toBe(23)
    expect(step(23, { networks: [1] }, false, change(12, { unread: 2, newest: 2 }))).toBe(21)
    expect(step(23, { networks: [1], following: true }, false, unread)).toBe(31)
  })

  it("keeps a muted network with the open conversation reachable while its group is collapsed", () => {
    expect(step(31, { muted: true })).toBe(32)
    expect(step(32, { muted: true })).toBe(22)
    expect(step(30, { muted: true })).toBe(31)
    expect(step(31, { muted: true, networks: [3] })).toBe(22)
  })

  it("continues from the place of a hidden row, a closed chat or server messages", () => {
    expect(step(12, { networks: [1] })).toBe(21)
    expect(step(12, { following: true })).toBe(31)
    expect(step(12, { following: true }, true)).toBe(23)
    expect(step(13)).toBe(14)
    expect(step(13, {}, true)).toBe(12)
    expect(step(20)).toBe(21)
    expect(step(20, {}, true)).toBe(14)
    const parted = change(31, { closed: true })
    expect(step(31, { muted: true }, false, parted)).toBe(22)
    expect(step(31, {}, false, parted)).toBe(32)
  })

  it("has nowhere to go from a single conversation", () => {
    for (const backwards of [false, true]) {
      expect(step(11, {}, backwards, [chat])).toBeNull()
      expect(step(null, {}, backwards, [])).toBeNull()
      expect(step(22, { direct: true, following: true, muted: true }, backwards)).toBeNull()
    }
    expect(step(10, {}, false, rooms.slice(0, 2))).toBe(11)
  })
})

describe("roomMenu", () => {
  const network: NetworkStatus = { id: 4, name: "Coast", phase: "ready", nick: "owl", muted: false, revision: 1 }
  const chat = buffer.parse({ id: 2, network: 4, name: "#lounge", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  it("routes actions by the chosen room and limits settings and leave to channels", () => {
    for (const kind of ["query", "channel", "server"] as const) {
      for (const muted of [false, true]) {
        for (const mentions of [0, 1]) {
          for (const unread of [0, 1]) {
            const menu = roomMenu({ ...chat, kind, mentions, unread }, { ...network, muted }, { linkPreviews: true })
            const commands = menu.groups.flat().map((entry) => entry.command)
            expect(commands.includes("read")).toBe(unread + mentions > 0)
            expect(commands.includes("settings")).toBe(kind === "channel")
            expect(commands.includes("close")).toBe(kind === "query")
            expect(commands.includes("leave")).toBe(kind === "channel")
            expect(commands.includes("hide")).toBe(kind !== "server")
            expect(commands.at(-1) === "delete").toBe(kind !== "server")
            expect(commands.includes("delete")).toBe(kind !== "server")
            expect(menu.mute.target).toEqual(muted ? { network: 4 } : { buffer: 2 })
            expect(menu.mute.muted).toBe(!muted)
          }
        }
      }
    }
  })

  it("offers the mention choice of a private chat only when the server supports it and sends it", () => {
    const offered = (kind: "query" | "channel" | "server", mentionsExcluded: boolean | undefined, mentionControls: boolean) =>
      roomMenu({ ...chat, kind, mentionsExcluded }, network, { linkPreviews: true }, { mentionControls }).groups.flat()
        .filter((entry) => entry.command === "exclude" || entry.command === "include").map((entry) => [entry.command, entry.label])
    expect(offered("query", false, true)).toEqual([["exclude", "Exclude from Mentions"]])
    expect(offered("query", true, true)).toEqual([["include", "Include in Mentions"]])
    expect([offered("query", true, false), offered("query", undefined, true), offered("channel", false, true), offered("server", true, true)]).toEqual([[], [], [], []])
  })

  it("ends the menu of a channel or private chat with a destructive delete that opens a dialog", () => {
    for (const [kind, closed, last] of [["channel", false, ["leave", "delete"]], ["channel", true, ["leave", "delete"]], ["query", false, ["close", "delete"]], ["query", true, ["delete"]]] as const) {
      const group = roomMenu({ ...chat, kind, closed }, network, { linkPreviews: true }).groups.at(-1) ?? []
      expect(group.map((entry) => entry.command)).toEqual(last)
      expect(group.at(-1)).toMatchObject({ label: "Delete conversation and history…", destructive: true, opensDialog: true })
    }
  })

  it("turns previews back to the default after an override", () => {
    const announce = { ...chat, name: "#announce" }
    expect(roomMenu(announce, network, { linkPreviews: true }).preview.choice).toBe("on")
    expect(roomMenu({ ...announce, previews: "on" }, network, { linkPreviews: true }).preview.choice).toBeUndefined()
  })

  it("offers no preview choice for a room whose own choice it cannot read", () => {
    const commands = (previews: "on" | "unknown") => roomMenu({ ...chat, previews }, network, { linkPreviews: true })
      .groups.flat().map(entry => entry.command)
    expect(commands("unknown")).toEqual(commands("on").filter(command => command !== "hide"))
  })
})

describe("topicEditor", () => {
  it("keeps a locked topic read-only even when topic is listed in may", () => {
    const locked = topicEditor("Welcome", "New", true, ["topic"])
    expect(locked.locked).toBe(true)
    expect(locked.request).toBeNull()
    expect(topicEditor("Welcome", " New ", true, ["topic", "topicLock"]).request).toEqual({ kind: "topic", text: "New" })
  })

  it("distinguishes clearing a topic from leaving it unchanged", () => {
    expect(topicEditor("Welcome", " Welcome ", false, ["topic"]).request).toBeNull()
    expect(topicEditor("Welcome", " ", false, ["topic"]).request).toEqual({ kind: "topic", text: "" })
  })
})
