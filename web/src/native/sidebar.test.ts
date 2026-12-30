import { expect, it } from "vitest"

import { defaultPreferences, type Buffer } from "@/protocol"

import { roomChanges } from "./sidebar"

type State = Parameters<typeof roomChanges>[0]

function initial(): State {
  return {
    networks: [{ id: 1, name: "Simnet", nick: "fox", muted: false, revision: 1, phase: "ready" }],
    buffers: Array.from({ length: 100 }, (_, i): Buffer => ({
      id: i + 1, network: 1, name: `#room${i}`, kind: "channel", muted: false, closed: false,
      readUpTo: 0, newest: 1, unread: 1, mentions: 0, topic: { text: `News for room ${i}` },
    })),
    link: "live", active: 1, preferences: defaultPreferences, savedPreferences: defaultPreferences, pendingPreviews: new Map(),
    support: { "search-zone": true, "mention-controls": true, "conversation-order": true, "conversation-reset": true, "conversation-pins": true, "user-identity": true, "conversation-close": false, "shared-appearance": true, "shared-appearance-edits": true, "soju-history": true, "soju-move": true, "soju-setup": true, margin: true, activity: true },
  }
}

function edit(state: State, id: number, change: Partial<Buffer>) {
  return { ...state, buffers: state.buffers.map((room) => room.id === id ? { ...room, ...change } : room) }
}

it("updates the overview count on a live line, a room change and catching up", () => {
  const source = initial()
  const state = { ...source, buffers: source.buffers.slice(0, 2) }
  const dm = edit(state, 2, { kind: "query", unread: 3, mentions: 1 })
  expect(roomChanges(dm)).toMatchObject({
    sidebar: { counts: { elsewhere: 3, direct: 3, mentions: 1 }, unread: [1, 2], directRooms: [1], directPins: [], channelPins: [] },
  })
  const next = edit(dm, 2, { unread: 4, mentions: 2 })
  const patch = roomChanges(next, dm)
  expect(patch.sidebar).toBeUndefined()
  expect(patch).toMatchObject({ badges: { counts: { elsewhere: 4, direct: 4, mentions: 2 } } })
  const active = { ...next, active: 2 }
  expect(roomChanges(active, next).sidebar?.counts.elsewhere).toBe(1)
  const read = edit(active, 1, { unread: 0 })
  expect(roomChanges(read, active).sidebar).toMatchObject({ counts: { elsewhere: 0 }, unread: [2] })
})

it("refreshes every badge on a preference change and follows new mentions incrementally", () => {
  const state = initial()
  const next: State = { ...state, preferences: { ...state.preferences, unreadBadges: "mentions" } }
  const change = roomChanges(next, state)
  expect(change).toMatchObject({ sidebar: { networksBadge: null, unreadGroups: { following: true }, counts: { elsewhere: 0 } } })
  if (!("channels" in change)) throw new Error("Missing refreshed channels")
  expect(change.channels[0]).toMatchObject({ badge: null, waiting: true, unread: 1 })
  const hit = edit(next, 51, { unread: 12, mentions: 2 })
  expect(roomChanges(hit, next)).toMatchObject({
    edits: [{ index: 50, channel: { badge: { label: "2", mention: true } } }],
    badges: { networksBadge: { label: "2" }, counts: { elsewhere: 2 } },
  })
  expect(roomChanges(next, hit)).toMatchObject({
    edits: [{ index: 50, channel: { badge: null, waiting: true } }],
    badges: { networksBadge: null, counts: { elsewhere: 0 } },
  })
})

it("sends one changed channel without repeating the room list or topic", () => {
  const state = initial()
  const next = edit(state, 51, { newest: 2, unread: 2, mentions: 1 })
  const patch = roomChanges(next, state)
  expect(patch.sidebar).toBeUndefined()
  expect(patch).toMatchObject({
    edits: [{ index: 50, channel: { newest: 2, badge: { label: "1", mention: true } } }],
    badges: { mentions: 1, networksBadge: { label: "1", mention: true }, sections: { 1: { serverBadge: null } } },
  })
  expect(JSON.stringify(patch)).not.toContain("News for room")
  expect(JSON.stringify(roomChanges(next, next))).toBe("{}")
})

it("keeps room details, grouping, counts and preview permissions equal to a fresh sidebar", () => {
  let state = initial()
  let projection = roomChanges(state)
  if (!("channels" in projection)) throw new Error("Missing initial channels")
  for (const update of [
    (s: State) => edit(s, 22, { mentions: 5, unread: 13 }),
    (s: State) => edit(s, 22, { muted: true }),
    (s: State) => edit(s, 22, { muted: false }),
    (s: State) => edit(s, 22, { unread: 0, mentions: 0 }),
    (s: State) => edit(s, 22, { unread: 1 }),
    (s: State) => edit(s, 23, { pinned: true, place: 0 }),
    (s: State) => edit(s, 23, { unread: 8, mentions: 2 }),
    (s: State) => edit(s, 26, { pinned: true, place: 1 }),
    (s: State) => ({ ...s, buffers: s.buffers.map((room) => room.id === 23 ? { ...room, place: 1 } : room.id === 26 ? { ...room, place: 0 } : room) }),
    (s: State) => edit(s, 24, { closed: true }),
    (s: State) => edit(s, 25, { kind: "query", name: "fox" }),
    (s: State) => edit(s, 25, { unread: 12, mentions: 7 }),
    (s: State) => edit(s, 1, { name: "#active", topic: { text: "More news" } }),
    (s: State) => ({ ...s, active: 2 }),
    (s: State) => edit(s, 2, { unread: 0, readUpTo: 1 }),
    (s: State) => ({ ...s, pendingPreviews: new Map([[3, "off" as const]]) }),
    (s: State) => ({ ...s, savedPreferences: { ...s.savedPreferences, linkPreviews: !s.savedPreferences.linkPreviews } }),
    (s: State) => ({ ...s, networks: s.networks.map((network) => ({ ...network, muted: true })) }),
    (s: State) => ({ ...s, buffers: s.buffers.toReversed() }),
    (s: State) => ({ ...s, buffers: s.buffers.slice(1) }),
  ]) {
    const next = update(state)
    const patch = roomChanges(next, state)
    if ("channels" in patch) {
      projection = patch
    } else {
      for (const { index, channel } of patch.edits ?? []) projection.channels[index] = channel
      if (patch.sidebar) projection.sidebar = patch.sidebar
      if (patch.badges) {
        const { sections, ...counts } = patch.badges
        Object.assign(projection.sidebar, counts)
        for (const section of [...projection.sidebar.following, ...projection.sidebar.quiet]) {
          Object.assign(section, sections[section.id])
        }
      }
    }
    expect(projection).toEqual(roomChanges(next))
    state = next
  }
})

it("offers to sort direct messages once there is one to sort and the server can", () => {
  const state = initial()
  const commands = (next: State, previous: State) => roomChanges(next, previous).sidebar?.directMenu.flat().map((item) => item.command)
  const older = { ...state, support: { ...state.support, "conversation-reset": false } }
  const direct = edit(state, 5, { kind: "query", name: "fox" })
  expect(commands(edit(older, 5, { kind: "query", name: "fox" }), older)).toEqual([])
  expect(commands(direct, state)).toEqual(["reset"])
  expect(commands({ ...direct, support: older.support }, direct)).toEqual([])
  expect(commands(edit(direct, 5, { pinned: true }), direct)).toEqual([])
})

it("hides confirmed operator status while the live connection is unavailable", () => {
  const state = initial()
  const confirmed = { ...state, networks: state.networks.map(network => ({ ...network, connection: "first", operator: true })) }
  const offline: State = { ...confirmed, link: "reconnecting" }
  expect(roomChanges(confirmed, state).sidebar?.caption).toBe("IRC operator · Simnet")
  expect(roomChanges(offline, confirmed).sidebar?.caption).toBe("Simnet")
  expect(roomChanges(state, offline).sidebar?.caption).toBe("Simnet")
})

function swiped(state: State, id: number) {
  const patch = roomChanges(state)
  const room = "channels" in patch ? patch.channels.find((entry) => entry.id === id) : undefined
  return room && [room.swipes.leading, room.swipes.trailing].map((side) => side.map((swipe) => swipe.label))
}

it("offers the room menu's read, mute and pin commands as one-word swipes", () => {
  const state = initial()
  expect(swiped(state, 5)).toEqual([["Read"], ["Mute", "Pin"]])
  expect(swiped(edit(state, 5, { unread: 0, muted: true, pinned: true }), 5)).toEqual([[], ["Unmute", "Unpin"]])
  expect(swiped(edit(state, 5, { kind: "server" }), 5)).toEqual([["Read"], ["Mute"]])
  expect(swiped(edit(state, 5, { closed: true, mentions: 2 }), 5)).toEqual([["Read"], ["Mute"]])
})

it("adds Close after the other trailing swipes of an open private chat", () => {
  const state = edit(initial(), 5, { kind: "query", name: "River" })
  expect(swiped(state, 5)).toEqual([["Read"], ["Mute", "Pin", "Close"]])
  expect(swiped(edit(state, 5, { muted: true, pinned: true }), 5)).toEqual([["Read"], ["Unmute", "Unpin", "Close"]])
  expect(swiped(edit(state, 5, { closed: true }), 5)).toEqual([["Read"], ["Mute"]])
})

it("sends every room again when a network is muted, because its rooms then offer Unmute", () => {
  const state = initial()
  const muted = { ...state, networks: state.networks.map((network) => ({ ...network, muted: true })) }
  const patch = roomChanges(muted, state)
  expect("channels" in patch && patch.channels.map((room) => room.swipes.trailing[0]?.command)).toEqual(state.buffers.map(() => "unmute"))
  expect(roomChanges(state, state)).not.toHaveProperty("channels")
  expect(roomChanges({ ...state, networks: state.networks.map((network) => ({ ...network, revision: 2 })) }, state)).not.toHaveProperty("channels")
})

it("sends every room again when two networks swap places and mutes in one step", () => {
  const state = initial()
  const [simnet, other] = [1, 2].map((id) => ({ id, name: `Network ${id}`, nick: "fox", revision: 1, phase: "ready" as const }))
  const before = { ...state, networks: [{ ...simnet!, muted: false }, { ...other!, muted: true }], buffers: state.buffers.map((room) => room.id > 50 ? { ...room, network: 2 } : room) }
  const after = { ...before, networks: [{ ...other!, muted: false }, { ...simnet!, muted: true }] }
  expect(roomChanges(after, before)).toEqual(roomChanges(after))
})
