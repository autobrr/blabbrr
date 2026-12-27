import { expect, it } from "vitest"

import { buffer, type NetworkStatus } from "@/protocol"

import { orderReset } from "./orderReset"
import { directMenu } from "./sidebar"

const network = (id: number, name: string): NetworkStatus => ({ id, name, phase: "ready", nick: "silt", muted: false, revision: 1 })
const room = (id: number, extra: object) => buffer.parse({ id, network: 1, name: `room${id}`, kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0, ...extra })
const state = {
  networks: [network(1, "North"), network(2, "South")],
  buffers: [
    room(1, {}), room(2, { kind: "query", network: 2, muted: true }),
    room(3, { network: 2, pinned: true }), room(4, { network: 2, closed: true }), room(5, { network: 2, kind: "server" }),
  ],
  support: { "conversation-reset": true },
}

it("names the one list that it sorts and says that pins stay", () => {
  const channels = orderReset(state, 1)
  const direct = orderReset(state, null)
  expect(channels?.title).toContain("channels on North")
  expect(direct?.title).toContain("direct messages")
  for (const prompt of [channels, direct]) expect(prompt?.warning).toContain("Pinned conversations stay")
})

it("asks nothing when the list has no open conversation outside Pinned", () => {
  expect(orderReset(state, 2)).toBeNull()
  expect(orderReset(state, 9)).toBeNull()
  expect(orderReset({ ...state, buffers: state.buffers.filter((entry) => entry.kind !== "query") }, null)).toBeNull()
})

it("asks nothing on a server that cannot sort", () => {
  const older = { ...state, support: { "conversation-reset": false } }
  expect([orderReset(older, 1), orderReset(older, null)]).toEqual([null, null])
  expect([directMenu(2, false), directMenu(0, true)]).toEqual([[], []])
  expect(directMenu(2, true).flat().map((item) => item.command)).toEqual(["reset"])
})
