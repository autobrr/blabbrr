import { describe, expect, it } from "vitest"

import { buffer, type NetworkStatus } from "@/protocol"

import { paletteGroups } from "./palette"

const score = (value: string, query: string) => (value.includes(query) ? 1 : 0)

describe("Jump to", () => {
  it("names the network of each room so a client can draw its mark", () => {
    const chat = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
    const rooms = [chat, { ...chat, id: 2, network: 2 }, { ...chat, id: 3, network: 2, kind: "server" as const, name: "" }]
    const north: NetworkStatus = { id: 1, name: "North", phase: "ready", nick: "me", muted: false, revision: 1 }
    const networks = [north, { ...north, id: 2, name: "South" }]
    const groups = paletteGroups(score, rooms, networks, null, "", false, null)
    const places: [number, number, string][] = []
    for (const group of groups) for (const item of group.items) if (item.target === "Room") places.push([item.room, item.network, item.detail])
    expect(places).toEqual([[1, 1, "North"], [2, 2, "South"], [3, 2, "South"]])
  })
})
