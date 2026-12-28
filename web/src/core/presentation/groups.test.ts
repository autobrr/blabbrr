import { describe, expect, it } from "vitest"

import { buffer, networkPhases, type Buffer, type NetworkStatus } from "@/protocol"

import { groupNetworks, placed } from "./groups"
import { networkControls, networkMenu, roomActivity, sidebarFor, unreadTarget } from "./sidebar"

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
  it("prioritizes mentions, caps only the displayed number and keeps muted rooms quiet", () => {
    const room = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 1234, unread: 1234, mentions: 0 })
    const roomBadge = (value: typeof room, mode: "all" | "mentions") => roomActivity(value, network(1), mode).badge
    expect(roomBadge(room, "all")).toEqual({ label: "999+", title: "1234 unread", mention: false })
    expect(roomBadge(room, "mentions")).toBeNull()
    for (const mode of ["all", "mentions"] as const) {
      expect(roomBadge({ ...room, mentions: 2 }, mode)).toEqual({ label: "2", title: "2 mentions", mention: true })
      expect(roomBadge({ ...room, unread: 0, mentions: 1 }, mode)).toEqual({ label: "1", title: "1 mention", mention: true })
      expect(roomBadge({ ...room, mentions: 1123 }, mode)?.label).toBe("999+")
      expect(roomBadge({ ...room, muted: true, mentions: 2 }, mode)).toBeNull()
      expect(roomActivity(room, network(1, true), mode)).toEqual({ muted: true, waiting: false, badge: null })
    }
  })

  it("keeps conversations waiting when only mentions have numbers", () => {
    const room = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 30, unread: 12, mentions: 0 })
    const server = { ...room, id: 4, kind: "server" as const }
    const rooms = [room, { ...room, id: 2, pinned: true }, { ...room, id: 3, kind: "query" as const, mentions: 2 }, server]
    const groups = sidebarFor([network(1)], rooms, 1, false, "mentions")
    expect(groups.overview.counts).toMatchObject({ elsewhere: 2, direct: 2, mentions: 2 })
    expect(groups.overview.unread).toEqual([1, 2, 3])
    expect(groups.following[0]?.rooms[0]?.visibleWhenFolded).toBe(true)
    expect(groups.directBadge).toMatchObject({ label: "2", mention: true })
    expect(groups.pinnedBadge).toBeNull()
    expect(groups.networksBadge).toBeNull()
    expect(groups.following[0]?.serverBadge).toBeNull()
    expect(groups.unreadGroups).toEqual({ pinned: true, direct: true, following: true })
    expect(sidebarFor([network(1)], [server], null, false, "mentions").unreadGroups.following).toBe(true)
    expect(sidebarFor([network(1, true)], rooms, null, false, "all").pinnedBadge).toBeNull()
  })

  it("prioritizes DMs and mentions on the back button without double-counting either", () => {
    const channel = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 1200, unread: 1200, mentions: 0 })
    const dm = { ...channel, id: 2, kind: "query" as const, unread: 2, mentions: 1, pinned: true }
    const hit = { ...channel, id: 3, unread: 1, mentions: 1 }
    const rooms = [channel, dm, hit, { ...hit, id: 4, muted: true }, { ...dm, id: 5, network: 2 }, { ...dm, id: 6, closed: true }]
    const back = (mode: "all" | "mentions", active: number | null, entries = rooms) =>
      sidebarFor([network(1), network(2, true)], entries, active, false, mode).overview.counts.backBadge
    expect(back("all", null)).toMatchObject({ count: 3, personal: true })
    expect(back("mentions", null)).toMatchObject({ count: 2, personal: true })
    expect(back("all", dm.id)).toMatchObject({ count: 1, personal: true })
    expect(back("all", hit.id)).toMatchObject({ count: 2, personal: true })
    expect(back("all", null, [channel])).toMatchObject({ count: 1200, personal: false })
    expect(back("mentions", null, [channel, { ...dm, mentions: 0 }])).toBeNull()
    expect(back("all", channel.id, [channel])).toBeNull()
  })

  it("counts network notices as mentions and an excluded DM as ordinary unread on a phone", () => {
    const hit = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 9, unread: 8, mentions: 6 })
    const excluded = { ...hit, id: 2, name: "fern", kind: "query" as const, unread: 3, mentions: 0, mentionsExcluded: true }
    const dm = { ...excluded, id: 3, unread: 2, mentions: 2, mentionsExcluded: false }
    const server = { ...hit, id: 4, name: "*", kind: "server" as const, unread: 20, mentions: 3 }
    const overview = (rooms: (typeof hit)[], mode: "all" | "mentions" = "all", active: number | null = null, muted = false) =>
      sidebarFor([network(1, muted)], rooms, active, false, mode).overview
    for (const mode of ["all", "mentions"] as const) {
      const { counts, unread } = overview([hit, excluded, server], mode)
      expect(counts).toMatchObject({ mentions: 9, backBadge: { count: 9, personal: true } })
      expect(unread).toEqual([1, 2])
      expect(overview([hit, excluded, dm, server], mode).counts.directTab).toEqual({ count: 2, personal: true })
    }
    expect(overview([excluded]).counts).toMatchObject({ direct: 3, mentions: 0, directTab: { count: 3, personal: false }, backBadge: { count: 3, personal: false } })
    expect(overview([excluded], "mentions").counts).toMatchObject({ direct: 0, directTab: null, backBadge: null })
    expect(overview([server], "all", server.id).counts).toMatchObject({ mentions: 3, elsewhere: 0, backBadge: null })
    expect(overview([{ ...server, mentions: 0 }]).counts).toMatchObject({ mentions: 0, elsewhere: 0, backBadge: null })
    expect(overview([{ ...server, muted: true }]).counts).toMatchObject({ mentions: 0, backBadge: null })
    expect(overview([server], "all", null, true).counts).toMatchObject({ mentions: 0, backBadge: null })
  })

  it("counts unread messages outside the open chat once, even for pinned DMs and mentions", () => {
    const room = buffer.parse({ id: 1, network: 1, name: "#here", kind: "channel", readUpTo: 0, newest: 30, unread: 12, mentions: 1 })
    const rooms = [
      room, { ...room, id: 2 }, { ...room, id: 3, unread: 4 }, { ...room, id: 4, unread: 8 },
      { ...room, id: 5, name: "fern", kind: "query" as const, pinned: true, unread: 2, mentions: 0 },
      { ...room, id: 6, muted: true }, { ...room, id: 7, network: 2 },
      { ...room, id: 8, closed: true }, { ...room, id: 9, kind: "server" as const },
    ]
    const overview = (active: number, gather: boolean) => sidebarFor([network(1), network(2, true)], rooms, active, gather).overview
    for (const gather of [false, true]) {
      expect(overview(1, gather).counts).toMatchObject({ elsewhere: 26, direct: 2, mentions: 5 })
      expect(overview(1, gather).unread).toEqual([1, 2, 3, 4, 5])
      expect(overview(5, gather).counts.elsewhere).toBe(36)
    }
    const caughtUp = rooms.map(item => ({ ...item, unread: 0, mentions: 0 }))
    expect(sidebarFor([network(1)], caughtUp, 1, false).overview.counts.elsewhere).toBe(0)
  })

  it("lists pins and DMs once, with their network, and keeps their activity out of the Networks total", () => {
    const networks = [network(2), network(1), network(3, true)]
    const room = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 20, unread: 17, mentions: 0 })
    const dm = { ...room, kind: "query" as const, name: "fern" }
    const rooms = [
      room, { ...dm, id: 2 }, { ...dm, id: 3, network: 2 }, { ...room, id: 4, pinned: true },
      { ...dm, id: 5, network: 2, pinned: true }, { ...room, id: 6, muted: true },
      { ...room, id: 7, closed: true }, { ...room, id: 8, kind: "server" as const, unread: 3 },
      { ...dm, id: 9, network: 3, muted: true }, { ...room, id: 10, mentions: 1, unread: 2 },
    ]
    const groups = sidebarFor(networks, rooms, 1, true)
    expect(groups.pinned.map(({ buffer }) => buffer.id)).toEqual([5, 4])
    expect(groups.direct.map(({ network, buffer }) => [network.name, buffer.id])).toEqual([["net2", 3], ["net1", 2]])
    expect(groups.quiet[0]?.rooms.map(({ buffer }) => buffer.id)).toEqual([9])
    expect(groups.overview.channelPins.map(({ buffer }) => buffer.id)).toEqual([4])
    expect(groups.overview.directPins.map(({ buffer }) => buffer.id)).toEqual([5])
    expect(groups.overview.directRooms.map(({ buffer }) => buffer.id)).toEqual([3, 2, 9])
    const section = groups.following[1]!
    expect(section.rooms.map(({ buffer }) => buffer.id)).toEqual([1, 6, 10])
    expect(groups.networksBadge).toEqual({ label: "1", mention: true, title: "1 mention" })
    expect(section.serverBadge?.label).toBe("3")
    expect(section.unread).toEqual([1, 2, 4, 6, 8, 10])
    expect(unreadTarget(networks, rooms, 4, true, false)?.room).toBe(3)
    expect(unreadTarget(networks, rooms, 5, true, true)?.room).toBe(10)
  })

  it("keeps unread and open channels in order under a collapsed network with only its server badge", () => {
    const room = buffer.parse({ id: 1, network: 1, name: "#chat", kind: "channel", readUpTo: 0, newest: 4, unread: 4, mentions: 0 })
    const rooms = [
      room, { ...room, id: 2, muted: true, mentions: 1 }, { ...room, id: 3, unread: 0 },
      { ...room, id: 4, unread: 0 }, { ...room, id: 5, unread: 0, mentions: 2 },
      { ...room, id: 6, kind: "server" as const, unread: 3 },
    ]
    const section = (active: number, muted = false) => sidebarFor([network(1, muted)], rooms, active, false).following[0]!
    const folded = (active: number, muted = false) => section(active, muted).rooms
      .filter(entry => entry.visibleWhenFolded).map(({ buffer }) => buffer.id)
    expect(folded(3)).toEqual([1, 3, 5])
    expect(folded(1)).toEqual([1, 5])
    expect(folded(2, true)).toEqual([2])
    expect(section(3).serverBadge?.label).toBe("3")
    expect(section(3)).not.toHaveProperty("foldedBadge")
  })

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
  it("shows whether network notices are included when the server supports the choice and sends it", () => {
    const offered = (mentionsExcluded: boolean | null | undefined, mentionControls: boolean) => {
      const rooms = mentionsExcluded === null ? [] : [buffer.parse({ id: 9, network: 1, name: "*", kind: "server", readUpTo: 0, newest: 0, unread: 0, mentions: 0, mentionsExcluded })]
      const [section] = sidebarFor([network(1)], rooms, null, false).following
      return networkMenu(section!, false, mentionControls).flat().filter((item) => item.command === "notices").map(({ label, checked }) => [label, checked])
    }
    const label = "Include network notices in Mentions"
    expect(offered(true, true)).toEqual([[label, false]])
    expect(offered(false, true)).toEqual([[label, true]])
    expect([offered(true, false), offered(undefined, true), offered(null, true)]).toEqual([[], [], []])
  })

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

  it("offers to sort the channels of a network that has some outside Pinned", () => {
    const channel = (id: number, extra = {}) => buffer.parse({ id, network: 1, name: `#room${id}`, kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0, ...extra })
    const offered = (rooms: readonly Buffer[], canReset: boolean) => {
      const [section] = sidebarFor([network(1)], rooms, null, false).following
      return networkMenu(section!, true, false, canReset).flat().filter((item) => item.command === "reset")
    }
    expect(offered([channel(1), channel(2)], true)).toEqual([expect.objectContaining({ opensDialog: true, destructive: false })])
    expect(offered([channel(1), channel(2)], false)).toEqual([])
    expect(offered([channel(1, { pinned: true }), channel(2, { closed: true }), channel(3, { kind: "query" })], true)).toEqual([])
  })
})
