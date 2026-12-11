import { describe, expect, it } from "vitest"

import type { NetworkStatus } from "@/protocol"

import { groupNetworks, keptInSight, placed } from "./groups"

const network = (id: number, muted = false): NetworkStatus => ({ id, name: `net${id}`, phase: "ready", nick: "silt", muted, revision: 1 })

describe("groupNetworks", () => {
  it("moves muted networks to the end in their own order when asked, and leaves the order alone otherwise", () => {
    const networks = [network(1, true), network(2), network(3, true), network(4)]
    const gathered = groupNetworks(networks, true)
    expect(gathered.following.map((entry) => entry.id)).toEqual([2, 4])
    expect(gathered.quiet.map((entry) => entry.id)).toEqual([1, 3])
    const kept = groupNetworks(networks, false)
    expect(kept.following.map((entry) => entry.id)).toEqual([1, 2, 3, 4])
    expect(kept.quiet).toEqual([])
  })
})

describe("keptInSight", () => {
  it("keeps a folded muted network on screen only while it holds the open channel", () => {
    const holds = (entry: NetworkStatus) => entry.id === 1
    expect(keptInSight(network(1, true), false, holds, 7)).toBe(true)
    expect(keptInSight(network(2, true), false, holds, 7)).toBe(false)
    expect(keptInSight(network(2, true), true, holds, 7)).toBe(true)
    expect(keptInSight(network(1, true), false, holds, null)).toBe(false)
  })
})

describe("placed", () => {
  it("puts a group's new order into the places that group holds, so the others keep theirs", () => {
    expect(placed([1, 9, 2, 3, 8], [3, 1, 2])).toEqual([3, 9, 1, 2, 8])
    expect(placed([1, 9, 2, 3, 8], [8, 9])).toEqual([1, 8, 2, 3, 9])
  })

  it("ignores names it does not know, and keeps the order when nothing moved", () => {
    expect(placed([1, 2, 3], [3, 7, 1])).toEqual([3, 2, 1])
    expect(placed([1, 2, 3], [])).toEqual([1, 2, 3])
  })
})
