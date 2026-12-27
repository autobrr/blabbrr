import { expect, it } from "vitest"

import type { Buffer, BufferId, ChatState } from "@/protocol"

import { choosing, createClosing } from "./closing"
import type { SessionState } from "./session"

it("checks for local work again before each part", async () => {
  const buffers = Array.from({ length: 202 }, (_, index): Buffer => ({
    id: index + 1, network: 1, name: `nick${index}`, kind: "query", muted: false, closed: false, readUpTo: 0, newest: 0, unread: 0, mentions: 0,
  }))
  let state = { buffers, active: null, closing: choosing, support: { "conversation-close": true } } as unknown as SessionState
  const working = new Set<BufferId>()
  const asked: BufferId[][] = []
  const closeChats = (chats: readonly ChatState[]) => {
    asked.push(chats.map(({ id }) => id))
    working.add(201)
    return Promise.resolve(chats.map(({ id }) => ({ id, outcome: "closed" as const })))
  }
  const closing = createClosing({ closeChats }, () => state, (change) => { state = { ...state, ...change } }, () => () => false, () => {}, (id) => working.has(id))
  closing.choose(buffers.map(({ id }) => id), true)
  await closing.close([])
  expect(asked.map((ids) => ids.length)).toEqual([200, 1])
  expect(asked[1]).toEqual([202])
  expect(state.closing.result).toEqual({ closed: 201, left: new Map([[201, "skipped"]]) })
})
