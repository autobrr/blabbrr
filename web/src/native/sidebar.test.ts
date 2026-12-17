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
  }
}

function edit(state: State, id: number, change: Partial<Buffer>) {
  return { ...state, buffers: state.buffers.map((room) => room.id === id ? { ...room, ...change } : room) }
}

it("sends one changed channel without repeating the room list or topic", () => {
  const state = initial()
  const next = edit(state, 51, { newest: 2, unread: 2, mentions: 1 })
  const patch = roomChanges(next, state)
  expect(patch.sidebar).toBeUndefined()
  expect(patch).toMatchObject({
    edits: [{ index: 50, channel: { newest: 2, badge: { label: "1" } } }],
    badges: { mentions: 1, networksBadge: { label: "101" }, sections: { 1: { serverBadge: null } } },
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
    (s: State) => edit(s, 23, { pinned: true }),
    (s: State) => edit(s, 23, { unread: 8, mentions: 2 }),
    (s: State) => edit(s, 24, { closed: true }),
    (s: State) => edit(s, 25, { kind: "query", name: "fox" }),
    (s: State) => edit(s, 25, { unread: 12, mentions: 7 }),
    (s: State) => edit(s, 1, { name: "#active", topic: { text: "More news" } }),
    (s: State) => ({ ...s, active: 2 }),
    (s: State) => edit(s, 2, { cipher: "cbc" }),
    (s: State) => edit(s, 2, { cipher: "ecb" }),
    (s: State) => edit(s, 30, { cipher: "cbc" }),
    (s: State) => edit(s, 2, { cipher: undefined }),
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

it("marks a room that has a Blowfish key and tells the open room's header about it", () => {
  const state = initial()
  const elsewhere = roomChanges(edit(state, 51, { cipher: "cbc" }), state)
  expect(elsewhere).toMatchObject({ edits: [{ index: 50, channel: { keyMark: "Blowfish key saved, CBC mode" } }] })
  expect(elsewhere.sidebar).toBeUndefined()
  const here = roomChanges(edit(state, 1, { cipher: "ecb" }), state)
  expect(here).toMatchObject({ edits: [{ index: 0, channel: { keyMark: "Blowfish key saved, ECB mode" } }] })
  expect(here.sidebar).toBeDefined()
  const keyed = edit(state, 1, { cipher: "ecb" })
  const cleared = roomChanges(edit(keyed, 1, { cipher: undefined }), keyed)
  if ("channels" in cleared) throw new Error("Removing a key sent the whole room list again")
  expect(cleared.edits?.[0]?.channel.keyMark).toBeUndefined()
  expect(cleared.sidebar).toBeDefined()
})

it("hides confirmed operator status while the live connection is unavailable", () => {
  const state = initial()
  const confirmed = { ...state, networks: state.networks.map(network => ({ ...network, connection: "first", operator: true })) }
  const offline: State = { ...confirmed, link: "reconnecting" }
  expect(roomChanges(confirmed, state).sidebar?.caption).toBe("IRC operator · Simnet")
  expect(roomChanges(offline, confirmed).sidebar?.caption).toBe("Simnet")
  expect(roomChanges(state, offline).sidebar?.caption).toBe("Simnet")
})
