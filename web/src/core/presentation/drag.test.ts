import { describe, expect, it } from "vitest"

import { buffer, type Buffer, type BufferId, type NetworkStatus } from "@/protocol"

import { conversationDrop, dropTargets } from "./drag"

const network = (id: number, muted = false): NetworkStatus => ({ id, name: `net${id}`, phase: "ready", nick: "silt", muted, revision: 1 })
const room = (id: number, extra: Partial<Buffer> = {}): Buffer =>
  ({ ...buffer.parse({ id, network: 1, name: `#room${id}`, kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 }), ...extra })
const dm = (id: number, extra: Partial<Buffer> = {}) => room(id, { kind: "query", name: `nick${id}`, ...extra })

const buffers = [
  room(11, { pinned: true, place: 0 }), dm(21, { network: 2, pinned: true, place: 1 }), room(12, { pinned: true, place: 2 }), dm(31, { network: 3, pinned: true, place: 3 }),
  room(13, { place: 0 }), room(14, { place: 1 }), room(22, { network: 2, place: 2 }),
  dm(23, { network: 2, place: 0 }), dm(33, { network: 3, place: 1 }), dm(16, { place: 2 }),
  room(1, { kind: "server" }), room(17, { closed: true, place: 3 }),
]
const support = { "conversation-order": true, "conversation-pins": true }
const state = { networks: [network(1), network(2), network(3, true)], buffers, active: null, preferences: { gatherMuted: false }, support }
const wide = { networks: [] }
const tabs = { overview: true, networks: [] }
const targets = (id: BufferId, hidden: Parameters<typeof dropTargets>[1] = wide, changed: Partial<typeof state> = {}) =>
  Object.fromEntries(dropTargets({ ...state, ...changed }, hidden, id).map(({ list, rooms }) => [list, rooms]))
const drop = (id: BufferId, list: string, index: number, hidden: Parameters<typeof dropTargets>[1] = wide, changed: Partial<typeof state> = {}) =>
  conversationDrop({ ...state, ...changed }, hidden, id, list, index)
const only = (...ids: number[]) => ({ buffers: buffers.filter(({ id }) => ids.includes(id)) })

describe("dropTargets", () => {
  it("offers Pinned and the conversation's own list", () => {
    expect(targets(13)).toEqual({ pinned: [11, 21, 12, 31], "network:1": [13, 14] })
    expect(targets(16)).toEqual({ pinned: [11, 21, 12, 31], direct: [23, 33, 16] })
    expect(targets(22, tabs)).toEqual({ pinned: [11, 12], "network:2": [22] })
    expect(targets(21, tabs)).toEqual({ pinned: [21, 31], direct: [23, 33, 16] })
  })

  it("keeps a private chat of a gathered network with that network", () => {
    const gathered = { preferences: { gatherMuted: true } }
    expect(targets(33, wide, gathered)).toEqual({ pinned: [11, 21, 12, 31], "network:3": [33] })
    expect(targets(16, wide, gathered)).toEqual({ pinned: [11, 21, 12, 31], direct: [23, 16] })
    expect(targets(33, tabs, gathered)).toEqual({ pinned: [21, 31], direct: [23, 33, 16] })
  })

  it("names the private chat below the channels of a gathered network", () => {
    const gathered = { preferences: { gatherMuted: true }, ...only(33), networks: [network(3, true)] }
    const pinned = room(34, { network: 3, pinned: true })
    const next = (changed: Partial<typeof state>) => dropTargets({ ...state, ...gathered, buffers: [...gathered.buffers, pinned], ...changed }, wide, pinned.id).map((target) => target.next)
    expect(next({})).toEqual([undefined, 33])
    expect(next({ preferences: { gatherMuted: false } })).toEqual([undefined, undefined])
  })

  it("lists only the rows that a folded network shows, and an empty Pinned", () => {
    expect(targets(13, { networks: [1] }, { ...only(13, 14), active: 14 as never })).toEqual({ pinned: [], "network:1": [14] })
  })

  it.each(["conversation-order", "conversation-pins"] as const)("offers nothing without %s, for server messages or for closed chats", (feature) => {
    expect(targets(13, wide, { support: { ...support, [feature]: false } })).toEqual({})
    for (const id of [1, 17, 99]) expect(targets(id)).toEqual({})
  })
})

describe("conversationDrop", () => {
  it("moves within the list that is on screen", () => {
    expect(drop(12, "pinned", 0)).toEqual({ move: { from: "pinned", to: "pinned", view: "mixed", before: 11 }, place: "1 of 4 in Pinned" })
    expect(drop(12, "pinned", 0, tabs)).toEqual({ move: { from: "pinned", to: "pinned", view: "channels", before: 11 }, place: "1 of 2 in Pinned" })
    expect(drop(23, "direct", 9)?.move).toEqual({ from: "direct", to: "direct", view: "direct", after: 16 })
    expect(drop(13, "network:1", 1)).toEqual({ move: { from: "channels", to: "channels", view: "network", network: 1, after: 14 }, place: "2 of 2 in net1" })
  })

  it("pins and unpins beside the neighbor or at the edge", () => {
    expect(drop(13, "pinned", 1)?.move).toEqual({ from: "channels", to: "pinned", view: "mixed", before: 21 })
    expect(drop(16, "pinned", 9, tabs)?.move).toEqual({ from: "direct", to: "pinned", view: "direct", after: 31 })
    expect(drop(11, "network:1", 1)?.move).toEqual({ from: "pinned", to: "channels", view: "network", network: 1, before: 14 })
    expect(drop(21, "direct", 0)?.move).toEqual({ from: "pinned", to: "direct", view: "direct", before: 23 })
    expect(drop(13, "pinned", 0, tabs, only(13, 21))?.move).toEqual({ from: "channels", to: "pinned", view: "channels", edge: "start" })
  })

  it("names the rows on screen when others are hidden, without the one that arrives", () => {
    const gathered = { preferences: { gatherMuted: true } }
    expect(drop(16, "direct", 0, wide, gathered)?.move).toMatchObject({ visible: [23, 16], before: 23 })
    expect(drop(21, "direct", 1, wide, gathered)?.move).toMatchObject({ visible: [23, 16], before: 16 })
    expect(drop(11, "network:1", 0, { networks: [1] })?.move).toEqual({ from: "pinned", to: "channels", view: "network", network: 1, visible: [], edge: "start" })
  })

  it("leaves a conversation alone where it already is or cannot go", () => {
    expect(drop(12, "pinned", 2)).toBeNull()
    expect(drop(13, "direct", 0)).toBeNull()
    expect(drop(16, "network:1", 0)).toBeNull()
    expect(drop(13, "nowhere", 0)).toBeNull()
    expect(drop(99, "pinned", 0)).toBeNull()
  })

  it("refuses another network and says why", () => {
    for (const id of [13, 11, 16]) expect(drop(id, "network:2", 0)).toEqual({ refusal: `${buffers.find((entry) => entry.id === id)!.name} belongs to net1 and cannot move to another network.` })
  })
})
