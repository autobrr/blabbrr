import { describe, expect, it } from "vitest"

import { buffer, type ConversationMove, type NetworkStatus } from "@/protocol"

import { roomMoves } from "./moves"
import { sidebarFor, type Collapsed } from "./sidebar"

const network = (id: number, muted = false): NetworkStatus => ({ id, name: `net${id}`, phase: "ready", nick: "silt", muted, revision: 1 })
const room = (id: number, extra: Partial<ReturnType<typeof buffer.parse>> & { place?: number } = {}) =>
  ({ ...buffer.parse({ id, network: 1, name: `#room${id}`, kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 }), ...extra })
const dm = (id: number, extra: Parameters<typeof room>[1] = {}) => room(id, { kind: "query", name: `nick${id}`, ...extra })

const networks = [network(1), network(2), network(3, true)]
const pins = [room(11, { pinned: true, place: 0 }), dm(21, { network: 2, pinned: true, place: 1 }), room(12, { pinned: true, place: 2 }), dm(31, { network: 3, pinned: true, place: 3 })]
const rooms = [
  ...pins,
  room(13, { place: 0 }), room(14, { place: 1, muted: true }), room(15, { place: 2 }), room(22, { network: 2, place: 3 }),
  dm(23, { network: 2, place: 0 }), dm(33, { network: 3, place: 1 }), dm(16, { place: 2 }),
]
const wide: Pick<Collapsed, "overview" | "networks"> = { networks: [] }
const state = { networks, buffers: rooms, active: 13, preferences: { gatherMuted: true }, support: { "conversation-order": true } }
const moves = (id: number, hidden = wide, changed: Partial<typeof state> = {}) => roomMoves({ ...state, ...changed }, id, hidden)

describe("the sidebar in the server's order", () => {
  it.each([false, true])("mixes pins across networks and keeps a muted network's pins there when gathered is %s", (gather) => {
    const groups = sidebarFor(networks, rooms, 13, gather)
    expect(groups.pinned.map((entry) => entry.buffer.id)).toEqual([11, 21, 12, 31])
    expect(groups.overview.channelPins.map((entry) => entry.buffer.id)).toEqual([11, 12])
    expect(groups.overview.directPins.map((entry) => entry.buffer.id)).toEqual([21, 31])
    expect(groups.overview.directRooms.map((entry) => entry.buffer.id)).toEqual([23, 33, 16])
    expect(groups.direct.map((entry) => entry.buffer.id)).toEqual(gather ? [23, 16] : [23, 33, 16])
    expect(groups.quiet.flatMap((section) => section.rooms.map((entry) => entry.buffer.id))).toEqual(gather ? [33] : [])
    expect(groups.pinnedBadge).toBeNull()
  })

  it("orders conversations the same after their network moves, and keeps pins quiet", () => {
    const order = (list: readonly NetworkStatus[], buffers = rooms) => sidebarFor(list, buffers, 13, true).pinned.map((entry) => entry.buffer.id)
    expect(order(networks.toReversed())).toEqual([11, 21, 12, 31])
    const loud = rooms.map((entry) => entry.id === 31 ? { ...entry, unread: 4, mentions: 2 } : entry)
    expect(sidebarFor(networks, loud, 13, true).pinnedBadge).toBeNull()
  })
})

describe("roomMoves", () => {
  it("moves pins past any neighbor, whatever its kind or network", () => {
    const mixed = { from: "pinned", to: "pinned", view: "mixed" }
    expect(moves(11)).toEqual({ down: { ...mixed, after: 21 } })
    expect(moves(21)).toEqual({ up: { ...mixed, before: 11 }, down: { ...mixed, after: 12 } })
    expect(moves(31)).toEqual({ up: { ...mixed, before: 12 } })
  })

  it("moves DMs across networks and names the ones that gathering hides", () => {
    expect(moves(16)).toEqual({ up: { from: "direct", to: "direct", view: "direct", visible: [23, 16], before: 23 } })
    expect(moves(16, wide, { preferences: { gatherMuted: false } })).toEqual({ up: { from: "direct", to: "direct", view: "direct", before: 33 } })
    expect(moves(33)).toEqual({})
  })

  it("moves channels within their network and past the rows that a folded network still shows", () => {
    const own = { from: "channels", to: "channels", view: "network", network: 1 }
    expect(moves(14)).toEqual({ up: { ...own, before: 13 }, down: { ...own, after: 15 } })
    expect(moves(22)).toEqual({})
    const unread = rooms.map((entry) => entry.id === 15 ? { ...entry, unread: 1 } : entry)
    expect(moves(13, { networks: [1] }, { buffers: unread })).toEqual({ down: { ...own, visible: [13, 15], after: 15 } })
    expect(moves(14, { networks: [1] })).toEqual({})
  })

  it("splits pins by kind in the narrow tabs", () => {
    const tabs = { overview: true, networks: [] }
    expect(moves(12, tabs)).toEqual({ up: { from: "pinned", to: "pinned", view: "channels", before: 11 } })
    expect(moves(31, tabs)).toEqual({ up: { from: "pinned", to: "pinned", view: "direct", before: 21 } })
    expect(moves(16, tabs)).toEqual({ up: { from: "direct", to: "direct", view: "direct", before: 33 } })
  })

  it("offers only the moves that an older server can save", () => {
    const older = { support: { "conversation-order": false } }
    const near = (id: number) => Object.values(moves(id, wide, older)).map((move: ConversationMove) => move.before ?? move.after)
    expect(near(11)).toEqual([12])
    expect(near(21)).toEqual([])
    expect(near(14)).toEqual([13, 15])
    expect(near(16)).toEqual([])
  })

  it("has no move for closed chats, server messages or unknown rooms", () => {
    const buffers = [room(1, { kind: "server" }), room(2, { closed: true }), room(3)]
    for (const id of [1, 2, 3, 9]) expect(moves(id, wide, { buffers })).toEqual({})
  })
})
