import { expect, it } from "vitest"
import type { Message } from "@/protocol"
import { createTimeline, type Chunk } from "@/core/timeline"
import { buildRows } from "@/core/presentation"
import { createTranscript } from "./rows"

type Patch = ReturnType<ReturnType<typeof createTranscript>>
type Insert = Extract<NonNullable<Patch>[number], { insert: unknown }>["insert"]

function apply(patch: Patch, previous: Insert = { lines: [], rows: [] }): Insert {
  if (!patch) return previous
  const lines: Message[] = []
  const rows: Insert["rows"] = []
  for (const part of patch) {
    const base = lines.length
    if ("insert" in part) {
      lines.push(...part.insert.lines)
      rows.push(...part.insert.rows.map((row) => ({ ...row, first: base + row.first })))
    } else {
      const { start, count } = part.keep
      lines.push(...previous.lines.slice(start, start + count))
      for (const row of previous.rows) {
        if (row.first >= start && row.first < start + count) rows.push({ ...row, first: base + row.first - start })
      }
    }
  }
  return { lines, rows }
}

it("matches a fresh transcript across paging, activity, unread and nickname changes", () => {
  const project = createTranscript()
  const ts = Date.now()
  const chunks: Chunk[] = Array.from({ length: 20 }, (_, i) => ({
    key: String(i),
    messages: Array.from({ length: 12 }, (_, j): Message => ({
      id: i * 12 + j + 1, buffer: 1, ts, nick: "zeph", self: false, highlight: false,
      kind: j % 5 < 2 ? "join" : "message", text: j === 4 ? "[silt] and fox" : "hello",
    })),
  }))
  let previous: Insert | undefined
  const base = createTimeline(null, null)
  const modes = ["each", "hidden", "grouped"] as const
  const groups = [[], [{ nick: "Silt" }], [{ nick: "fox" }, { nick: "[silt]" }], [{ nick: "silt" }]]
  for (let step = 0; step < 240; step++) {
    const start = Math.abs(6 - (step % 12))
    const mode = modes[Math.floor(step / 80)]!
    const members = groups[Math.floor(step / 16) % groups.length]!
    const me = step % 13 < 6 ? "fox" : "silt"
    const window = chunks.slice(start, start + 12)
    const changed = window[step % window.length]!
    const offset = step % changed.messages.length
    const messages = changed.messages.map((m, i): Message => i === offset ? { ...m, text: `edited ${step}`, kind: "message", nick: "fox" } : m)
    chunks[start + step % window.length] = { ...changed, messages }

    const timeline = { ...base, chunks: window, divider: Math.floor(step / 3) + 65 }
    const actual = apply(project(timeline, mode, members, me), previous)
    const fresh = apply(createTranscript()(timeline, mode, members, me))
    expect(actual).toEqual(fresh)
    const rows = window.flatMap(({ messages }, i) => buildRows(messages, window[i - 1]?.messages.at(-1) ?? null, timeline.divider, mode))
    expect(actual.rows.filter((row) => row.unread).map((row) => row.unread))
      .toEqual(rows.flatMap((row) => row.kind === "unread" ? [row.text] : []))
    previous = actual
  }
  expect(project(undefined, "each", undefined, "")).toEqual([])
})

it("refreshes only the messages that gain or lose a nick match", () => {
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

it("removes a reply preview when paging brings its target next to it", () => {
  const project = createTranscript()
  const target: Message = { id: 1, buffer: 1, ts: 0, nick: "maple", kind: "message", text: "hello", self: false, highlight: false }
  const reply: Message = { ...target, id: 2, nick: "fox", text: "hi", reply: { to: 1, nick: "maple", snippet: "hello", certainty: "explicit" } }
  const block = { key: "m2", messages: [reply] }
  const timeline = { ...createTimeline(null, null), chunks: [block] }
  const old = apply(project(timeline, "each", undefined, "fox"))
  expect(old.rows[0]?.actions?.context?.to).toBe(1)
  const loaded = { ...timeline, chunks: [{ key: "m1", messages: [target] }, block] }
  const next = apply(project(loaded, "each", undefined, "fox"), old)
  expect(next.rows[1]?.author).toBe("fox")
  expect(next.rows[1]?.actions?.context).toBeUndefined()
})
