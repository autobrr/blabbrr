import { describe, expect, it } from "vitest"

import { createTimeline, reduce, type Timeline } from "@/core/timeline"
import type { Message } from "@/protocol"

import { historyPanel } from "./history"
import { targetMemory } from "./target"

const initial = createTimeline(1, null)
const line: Message = { id: 1, ts: 1, buffer: 3, nick: "maple", kind: "message", text: "hello", self: false, highlight: false }
const chunks = [{ key: "first", messages: [line] }]
const pending = [{ tag: "tag-a", text: "hello", ts: 1, status: "sending", quote: "auto" }] as const
const ready: Timeline = { ...initial, status: "ready", edge: { kind: "attached" } }

it("takes the first reply jump once on each visit after the timeline is evicted", () => {
  const take = targetMemory()
  for (let visit = 0; visit < 2; visit++) {
    const opened: Timeline = { ...createTimeline(1, null), status: "ready", chunks }
    const jumped = reduce(opened, { type: "jump", id: line.id })
    expect(take({ ...jumped, status: "loading" }, "grouped")).toBeNull()
    expect(take(jumped, "grouped")?.hit?.id).toBe(line.id)
    expect(take(jumped, "grouped")).toBeNull()
    const repeated = reduce(jumped, { type: "jump", id: line.id })
    expect(take(repeated, "grouped")?.hit?.id).toBe(line.id)
  }
})

it("waits for the first visible unread line after paging through hidden joins", () => {
  const take = targetMemory()
  const first = { ...line, kind: "join" as const }
  const hidden: Timeline = {
    ...ready, divider: 0, target: { row: 0, unread: true },
    chunks: [{ key: "first", messages: [first] }],
  }
  expect(take(hidden, "hidden")).toBeNull()
  const next = { ...hidden, chunks: [...hidden.chunks, { key: "second", messages: [{ ...line, id: 3 }] }] }
  expect(take(next, "hidden")?.hit).toEqual({ key: "unread-3", id: 3, flash: 3 })
  expect(take(next, "hidden")).toBeNull()
})

describe("history notices", () => {
  it("shows the empty message only after a successful load with no pending lines", () => {
    expect(historyPanel(undefined, "").before).toBeNull()
    expect(historyPanel(initial, "maple").before?.kind).toBe("skeleton")
    expect(historyPanel({ ...initial, pending }, "maple").before?.kind).toBe("skeleton")
    expect(historyPanel(ready, "maple").before?.kind).toBe("empty")
    expect(historyPanel({ ...ready, pending }, "maple").before).toBeNull()
  })

  it("keeps existing messages during replacement and offers a single retry after a failed jump", () => {
    for (const loaded of [[], chunks]) {
      const waiting = historyPanel({ ...initial, chunks: loaded }, "maple")
      expect(waiting.settling).toBe(loaded.length > 0)
      expect(waiting.after).toBeNull()
      const failed = historyPanel({ ...initial, status: "failed", chunks: loaded }, "maple")
      expect(failed).toEqual({
        before: { kind: "error", text: "This conversation could not be loaded.", action: "Try again" },
        after: null,
        settling: false,
      })
    }
  })

  it("only calls an edge busy while a request is running", () => {
    const detached = { ...ready, chunks, edge: initial.edge, hasOlder: true }
    const panel = historyPanel(detached, "maple")
    expect(panel.before).toEqual({ kind: "quiet", text: "Scroll up for earlier messages" })
    expect(panel.after).toEqual({ kind: "quiet", text: "Scroll down for newer messages" })
    const waiting = historyPanel({ ...detached, inflight: { ...ready.inflight, older: true } }, "maple")
    expect(waiting.before?.kind).toBe("busy")
    expect(waiting.after).toEqual(panel.after)
  })

  it("shows the failed and loading directions independently, including simultaneous failures", () => {
    const flags = [{ older: false, newer: false }, { older: true, newer: false }, { older: false, newer: true }, { older: true, newer: true }]
    for (const failed of flags) {
      for (const { older, newer } of flags) {
        const edge = newer ? initial.edge : ready.edge
        const inflight = { older: older && !failed.older, newer: newer && !failed.newer, window: false }
        const panel = historyPanel({ ...ready, chunks, edge, hasOlder: older, failed, inflight }, "maple")
        expect(panel.settling).toBe(false)
        expect(panel.before).toEqual(failed.older
          ? { kind: "error", text: "Earlier messages could not be loaded.", action: "Try again" }
          : older ? { kind: "busy", text: "Loading earlier messages" } : { kind: "quiet", text: "This is where maple begins." })
        expect(panel.after).toEqual(!newer ? null : failed.newer
          ? { kind: "error", text: "Newer messages could not be loaded.", action: "Try again" }
          : { kind: "busy", text: "Loading newer messages" })
      }
    }
  })
})
