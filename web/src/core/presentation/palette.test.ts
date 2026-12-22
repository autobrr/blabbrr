import { describe, expect, it } from "vitest"

import { buffer, type NetworkStatus } from "@/protocol"

import { paletteGroups } from "./palette"
import { trackerWording } from "./wording"

const score = (value: string, query: string) => (value.includes(query) ? 1 : 0)

describe("Jump to", () => {
  it("offers Mark all as read only when the overview has conversations to clear", () => {
    const chat = buffer.parse({ id: 1, network: 1, name: "River", kind: "query", readUpTo: 0, newest: 1, unread: 1, mentions: 1 })
    const network: NetworkStatus = { id: 1, name: "North", phase: "ready", nick: "me", muted: false, revision: 1 }
    const titles = (room = chat, muted = false) => paletteGroups(score, [room], [{ ...network, muted }], null, "mark all", false, null, trackerWording)
      .flatMap(group => group.items.map(item => item.title))
    expect(titles()).toContain("Mark all as read")
    expect(titles({ ...chat, unread: 0, mentions: 0 })).not.toContain("Mark all as read")
    expect(titles({ ...chat, closed: true })).not.toContain("Mark all as read")
    expect(titles({ ...chat, muted: true })).not.toContain("Mark all as read")
    expect(titles({ ...chat, kind: "server" })).not.toContain("Mark all as read")
    expect(titles(chat, true)).not.toContain("Mark all as read")
  })

  it("keeps ordinary unread rooms prominent in Jump to with only mention counts", () => {
    const chat = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 12, unread: 12, mentions: 0 })
    const network: NetworkStatus = { id: 1, name: "North", phase: "ready", nick: "me", muted: false, revision: 1 }
    const rooms = [chat, { ...chat, id: 2, mentions: 2 }, { ...chat, id: 3, muted: true }]
    const groups = paletteGroups(score, rooms, [network], null, "", false, null, trackerWording, "mentions")
    expect(groups[0]?.items).toMatchObject([
      { room: 2, waiting: true, badge: { label: "2", mention: true } },
      { room: 1, waiting: true, badge: null },
      { room: 3, waiting: false, badge: null },
    ])
    const muted = paletteGroups(score, [chat], [{ ...network, muted: true }], null, "", false, null, trackerWording)
    expect(muted[0]?.items).toMatchObject([{ room: 1, muted: true, waiting: false, badge: null }])
  })

  it("names the network of each room so a client can draw its mark", () => {
    const chat = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
    const rooms = [chat, { ...chat, id: 2, network: 2 }, { ...chat, id: 3, network: 2, kind: "server" as const, name: "" }]
    const north: NetworkStatus = { id: 1, name: "North", phase: "ready", nick: "me", muted: false, revision: 1 }
    const networks = [north, { ...north, id: 2, name: "South" }]
    const groups = paletteGroups(score, rooms, networks, null, "", false, null, trackerWording)
    const places: [number, number, string][] = []
    for (const group of groups) for (const item of group.items) if (item.target === "Room") places.push([item.room, item.network, item.detail])
    expect(places).toEqual([[1, 1, "North"], [2, 2, "South"], [3, 2, "South"]])
  })
})
