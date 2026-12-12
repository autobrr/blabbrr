import { expect, it } from "vitest"
import type { Message } from "@/protocol"
import { createTimeline, type Chunk } from "@/core/timeline"
import { buildRows } from "@/core/presentation"
import { createTranscript } from "./rows"

it("matches a fresh transcript across paging, activity, unread and nickname changes", () => {
  const project = createTranscript()
  type Insert = Extract<NonNullable<ReturnType<typeof project>>[number], { insert: unknown }>["insert"]
  const ts = Date.now()
  const chunks: Chunk[] = Array.from({ length: 20 }, (_, i) => ({
    key: String(i),
    messages: Array.from({ length: 12 }, (_, j): Message => ({
      id: i * 12 + j + 1, buffer: 1, ts, nick: "zeph", self: false, highlight: false,
      kind: j % 5 < 2 ? "join" : "message", text: j === 4 ? "[silt] and fox" : "hello",
    })),
  }))
  let previous = new Map<number, Insert>()
  const base = createTimeline(null, null)
  const modes = ["each", "hidden", "grouped"] as const
  const groups = [[], [{ nick: "Silt" }], [{ nick: "fox" }, { nick: "[silt]" }], [{ nick: "silt" }]]
  for (let step = 0; step < 240; step++) {
    const start = Math.abs(6 - (step % 12))
    const mode = modes[Math.floor(step / 80)]!
    const members = groups[Math.floor(step / 16) % groups.length]!
    const me = step % 13 < 6 ? "fox" : "silt"
    const window = chunks.slice(start, start + 12)
    const timeline = { ...base, chunks: window, divider: Math.floor(step / 3) + 65 }
    const patch = project(timeline, mode, members, me)
    const actual = patch?.map((part) => {
      if ("insert" in part) return part.insert
      const block = previous.get(part.keep.start)
      expect(block?.lines.length).toBe(part.keep.count)
      return block
    })
    const fresh = createTranscript()(timeline, mode, members, me)?.map((part) => "insert" in part ? part.insert : undefined)
    expect(actual).toEqual(fresh)
    const rows = window.flatMap(({ messages }, i) => buildRows(messages, window[i - 1]?.messages.at(-1) ?? null, timeline.divider, mode))
    expect(actual?.flatMap((block) => block?.rows.filter((row) => row.unread).map((row) => row.unread)))
      .toEqual(rows.flatMap((row) => row.kind === "unread" ? [row.text] : []))
    previous = new Map()
    let offset = 0
    for (const block of actual ?? []) {
      if (!block) throw new Error("Retained block missing")
      previous.set(offset, block)
      offset += block.lines.length
    }
  }
  expect(project(undefined, "each", undefined, "")).toEqual([])
})

it("refreshes only the blocks that gain or lose a nick match", () => {
  const project = createTranscript()
  const timeline = { ...createTimeline(null, null), chunks: ["hello", "[silt]", "fox"].map((text, index): Chunk => ({
    key: text,
    messages: [{ id: index + 1, buffer: 1, ts: 0, nick: "zeph", kind: "message", text, self: false, highlight: false }],
  })) }
  const refresh = (...nicks: string[]) => project(timeline, "each", nicks.map((nick) => ({ nick })), "fox")
    ?.map((part) => "insert" in part ? part.insert.rows[0]?.pieces?.find((p) => p.nick)?.nick?.name ?? "plain" : "keep")
  expect(refresh()).toEqual(["plain", "plain", "plain"])
  expect(refresh("other")).toBeUndefined()
  expect(refresh("silt")).toEqual(["keep", "silt", "keep"])
  expect(refresh("[Silt]", "fox")).toEqual(["keep", "[Silt]", "fox"])
  expect(refresh("fox")).toEqual(["keep", "plain", "keep"])
})
