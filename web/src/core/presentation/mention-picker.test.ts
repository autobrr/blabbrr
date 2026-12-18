import { expect, it } from "vitest"

import { createMentionPicker, mentionTrigger, activeMention, steerMention, type MentionPoint } from "./mention"
import { createTimeline, type Chunk } from "@/core/timeline"
import type { Message } from "@/protocol"

const channel = { id: 1, kind: "channel", name: "#chat" } as const
const at = (text: string) => ({ text, caret: text.length, dismissed: null })

function history(nick: string) {
  let reads = 0
  const chunks: Chunk[] = Array.from({ length: 16 }, (_, i) => {
    const messages = Array.from({ length: 50 }, (_, j): Message => ({
      id: i * 50 + j + 1, buffer: 1, ts: 0, nick, self: false, highlight: false, kind: "message", text: "hello",
    }))
    return { key: String(i), get messages() { reads++; return messages } }
  })
  return { timeline: { ...createTimeline(null, null), chunks }, reads: () => reads }
}

it("skips history after finishing or dismissing a mention", () => {
  const picker = createMentionPicker()
  const { timeline, reads } = history("silt")
  expect(picker(channel, at("hi @silt and"), timeline, undefined, "fox", false)).toBeNull()
  expect(picker(channel, { ...at("@s"), dismissed: mentionTrigger("@", 1) }, timeline, undefined, "fox", false)).toBeNull()
  expect(reads()).toBe(0)
})

it("navigates 100 times without reranking 5000 members or rereading 800 messages", () => {
  const picker = createMentionPicker()
  const { timeline, reads } = history("guest4999")
  let visits = 0
  const members = Array.from({ length: 5000 }, (_, i) => ({ get nick() { visits++; return `guest${i}` } }))
  const draw = () => picker({ ...channel }, at("@g"), { ...timeline }, members, "fox", false)
  const first = draw()
  expect(first?.options[0]?.nick).toBe("guest4999")
  const initial = { visits, reads: reads() }
  expect(picker(channel, { ...at("@g"), dismissed: mentionTrigger("@", 1) }, timeline, members, "fox", false)).toBeNull()
  let point: MentionPoint | null = null
  for (let i = 0; i < 100; i++) {
    const panel = draw()
    if (!panel) throw new Error("Missing mention panel")
    const action = steerMention(panel, activeMention(panel, point), "ArrowDown", true)
    if (action?.kind !== "point") throw new Error("ArrowDown did not move the selection")
    point = action
    expect(activeMention(draw(), point)).toBe((i + 1) % 50)
  }
  expect({ visits, reads: reads() }).toEqual(initial)
  expect(draw()).toEqual(first)
  expect(picker(channel, at("@guest44"), timeline, members, "fox", false)?.options[0]?.nick).toBe("guest44")
  expect(reads()).toBe(initial.reads)
})

it("updates matches when the room, members, loading state, own nick, history or query changes", () => {
  const picker = createMentionPicker()
  const draft = at("@")
  const list = [{ nick: "silt" }, { nick: "zeph" }]
  const { timeline } = history("zeph")
  expect(picker(channel, draft, timeline, list, "fox", false)?.options[0]?.nick).toBe("zeph")
  expect(picker(channel, draft, timeline, list, "zeph", false)?.options[0]?.nick).toBe("silt")
  expect(picker(channel, draft, timeline, [{ nick: "ash" }], "zeph", false)?.options[0]?.nick).toBe("ash")
  expect(picker(channel, draft, timeline, undefined, "fox", false)?.options[0]?.nick).toBe("zeph")
  expect(picker(channel, draft, history("ash").timeline, undefined, "fox", false)?.options[0]?.nick).toBe("ash")
  const dm = { id: 2, kind: "query", name: "silt" } as const
  expect(picker(dm, draft, null, undefined, "fox", false)?.options[0]?.nick).toBe("silt")
  expect(picker({ ...dm, name: "leaf" }, draft, null, undefined, "fox", false)?.options[0]?.nick).toBe("leaf")
  expect(picker(channel, draft, null, undefined, "fox", true)?.note).toContain("Finding")
  expect(picker(channel, draft, null, undefined, "fox", false)?.note).toContain("No one")
  expect(picker(channel, at("hi @"), null, undefined, "fox", false)?.start).toBe(3)
})
