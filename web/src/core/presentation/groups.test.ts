import { describe, expect, it } from "vitest"

import { buffer, networkPhases, type NetworkStatus } from "@/protocol"

import { groupNetworks, placed } from "./groups"
import { networkControls, networkMenu, sidebarFor } from "./sidebar"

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

describe("sidebarFor", () => {
  it("keeps the open channel visible in the collapsed muted group", () => {
    const networks = [network(1, true), network(2, true)]
    const room = buffer.parse({ id: 7, network: 1, name: "#room", kind: "channel", muted: true, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
    const shown = (active: number | null) => sidebarFor(networks, [room], active, true).quiet.filter((section) => section.holdsActive)
    expect(shown(7).map((section) => section.network.id)).toEqual([1])
    expect(shown(null)).toEqual([])
  })

  it("maps each network phase to its dot state and tooltip in the sidebar and settings controls", () => {
    const networks: NetworkStatus[] = networkPhases.map((phase, index) => ({
      id: index + 1, name: `net-${phase}`, phase, nick: "silt", muted: false, detail: "connection refused", revision: 1,
    }))
    const expectedDots = {
      connecting: "busy",
      authenticating: "busy",
      joining: "busy",
      ready: "none",
      waiting: "problem",
      stopped: "off",
    }
    const expectedTooltips = {
      connecting: "Connecting",
      authenticating: "Signing in",
      joining: "Joining channels",
      ready: undefined,
      waiting: "Reconnecting: connection refused",
      stopped: "Switched off",
    }
    const { following } = sidebarFor(networks, [], null, false)
    for (const section of following) {
      const { phase } = section.network
      expect(section.dot).toBe(expectedDots[phase])
      expect(section.tooltip).toBe(expectedTooltips[phase])
      expect(section.detail).toBe(phase === "waiting" ? "connection refused" : undefined)
      const controls = networkControls(section.network)
      expect(controls.dot).toBe(expectedDots[phase])
      expect(controls.tooltip).toBe(expectedTooltips[phase])
    }
    const bareWaiting: NetworkStatus = { id: 9, name: "bare", phase: "waiting", nick: "silt", muted: false, revision: 1 }
    expect(sidebarFor([bareWaiting], [], null, false).following[0]?.tooltip).toBe("Reconnecting")
    expect(networkControls(bareWaiting).tooltip).toBe("Reconnecting")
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

describe("networkMenu", () => {
  it("only offers moves to a neighbor in the same group", () => {
    const networks = [network(1, true), network(2), network(3, true), network(4)]
    for (const gather of [false, true]) {
      const { following, quiet } = sidebarFor(networks, [], null, gather)
      for (const group of [following, quiet]) {
        group.forEach((section, index) => {
          const actions = networkMenu(section, false).flat().map((item) => item.command)
          expect(actions.includes("up")).toBe(index > 0)
          expect(actions.includes("down")).toBe(index + 1 < group.length)
          expect(actions.includes("unmute")).toBe(section.network.muted)
        })
      }
    }
  })
})
