import { expect, it } from "vitest"
import { nickIndex } from "@/core/roster"
import type { Message } from "@/protocol"
import { createTimeline, type Chunk } from "@/core/timeline"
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

it("sends the first preview to older mobile hosts alongside the ordered list", () => {
  const first = "https://trail.test/map"
  const next = "https://pic.test/mark.png"
  const messages = ["plain", first, `#help ${first} ${first} ${next}`].map((text, i): Message => ({
    id: i + 1, buffer: 1, ts: 0, nick: "zeph", kind: "message", text, self: false, highlight: false,
  }))
  const timeline = { ...createTimeline(null, null), chunks: [{ key: "links", messages }] }
  const { rows } = apply(createTranscript()(timeline, "each", undefined, "fox"))
  expect(rows[0]?.preview).toBeUndefined()
  expect(rows[1]).toMatchObject({ preview: first, previews: [first] })
  expect(rows[2]).toMatchObject({ preview: first, previews: [first, next] })
})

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
  const groups = [[], ["Silt"], ["fox", "[silt]"], ["silt"]].map(nickIndex)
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
    const expected = window.flatMap(chunk => chunk.messages).find(message =>
      message.id > timeline.divider && (mode !== "hidden" || message.kind !== "join"))
    expect(actual.rows.filter(row => row.unread).map(row => actual.lines[row.first]?.id))
      .toEqual(expected ? [expected.id] : [])
    previous = actual
  }
  expect(project(undefined, "each", undefined, "")).toEqual([])
})

it("colors a cached line on the first pass when only display names are available", () => {
  const line: Message = { id: 1, buffer: 1, ts: 0, nick: "zeph", kind: "message", text: "Thanks maple!", self: false, highlight: false }
  const timeline = { ...createTimeline(null, null), chunks: [{ key: "m1", messages: [line] }] }
  const project = createTranscript()
  const names = new Map([["maple", "Maple"]])
  const first = apply(project(timeline, "each", names, "silt"))
  expect(first.rows[0]?.pieces?.find(piece => piece.nick)?.nick?.name).toBe("Maple")
  expect(project(timeline, "each", new Map(names), "silt")).toBeUndefined()
})

it("refreshes only the messages that gain or lose a nick match", () => {
  const project = createTranscript()
  const timeline = { ...createTimeline(null, null), chunks: ["hello", "[silt]", "fox"].map((text, index): Chunk => ({
    key: text,
    messages: [{ id: index + 1, buffer: 1, ts: 0, nick: "zeph", kind: "message", text, self: false, highlight: false }],
  })) }
  const refresh = (...nicks: string[]) => project(timeline, "each", nickIndex(nicks), "fox")
    ?.map((part) => "insert" in part ? part.insert.rows[0]?.pieces?.find((p) => p.nick)?.nick?.name ?? "plain" : "keep")
  expect(refresh()).toEqual(["plain", "plain", "plain"])
  expect(refresh("other")).toBeUndefined()
  expect(refresh("silt")).toEqual(["keep", "silt", "keep"])
  expect(refresh("[Silt]", "fox")).toEqual(["keep", "[Silt]", "fox"])
  expect(refresh("fox")).toEqual(["keep", "plain", "keep"])
})

it("tracks the current DM recipient across renames without colouring unrelated names", () => {
  const project = createTranscript()
  const text = "hey [coppercomet], hello Spruce"
  const message: Message = { id: 1, buffer: 3, ts: 0, nick: "fox", kind: "message", text, self: true, highlight: false }
  const timeline = { ...createTimeline(null, null), chunks: [{ key: "m1", messages: [message, { ...message, id: 2, text: "unrelated" }] }] }
  const show = (name: string) => project(timeline, "each", undefined, "fox", { kind: "query", name })
  const initial = apply(show("CopperComet"))
  const spans = ({ rows }: Insert) => rows[0]?.pieces?.map(piece => [piece.text, piece.nick?.name])
  expect(spans(initial)).toEqual([["hey [", undefined], ["coppercomet", "CopperComet"], ["], hello Spruce", undefined]])
  expect(show("CopperComet")).toBeUndefined()
  const renamed = show("Spruce")
  expect(renamed?.at(-1)).toEqual({ keep: { start: 1, count: 1 } })
  expect(spans(apply(renamed, initial))).toEqual([["hey [coppercomet], hello ", undefined], ["Spruce", "Spruce"]])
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
  expect(next.lines[1]?.nick).toBe("fox")
  expect(next.rows[1]?.actions?.context).toBeUndefined()
})

it("waits for the history boundary before placing a divider above the first available line", () => {
  const project = createTranscript()
  const message: Message = { id: 9, buffer: 1, ts: 10, nick: "zeph", kind: "message", text: "hello", self: false, highlight: false }
  const timeline = { ...createTimeline(null, 0), chunks: [{ key: "a", messages: [message] }] }
  let previous: Insert | undefined
  for (const hasOlder of [true, false, true]) {
    previous = apply(project({ ...timeline, hasOlder }, "hidden", undefined, ""), previous)
    expect(previous.rows.map(row => row.unread)).toEqual([hasOlder ? undefined : "New since you were last here"])
  }
})

it("keeps the divider across chunks of hidden activity while paging", () => {
  const message: Message = { id: 1, buffer: 1, ts: 10, nick: "zeph", kind: "message", text: "hello", self: false, highlight: false }
  const chunks = [message, { ...message, id: 2, kind: "join" as const }, { ...message, id: 3, kind: "part" as const }, { ...message, id: 4 }]
    .map(line => ({ key: String(line.id), messages: [line] }))
  const timeline = { ...createTimeline(null, 2), chunks }
  const project = createTranscript()
  const previous = apply(project({ ...timeline, chunks: chunks.slice(0, 3) }, "hidden", undefined, ""))
  const visible = apply(project(timeline, "hidden", undefined, ""), previous)
  expect(visible.rows.map(row => [visible.lines[row.first]?.id, row.unread])).toEqual([[1, undefined], [4, "New since you were last here"]])
})

it("keeps grouped activity through roster updates and rebuilds a group when any member line changes", () => {
  const project = createTranscript()
  const messages = [1, 2, 3, 4].map((id): Message => ({
    id, buffer: 1, ts: 0, nick: "Silt", kind: id < 4 ? "join" : "message", text: "hello fox", self: false, highlight: false,
  }))
  const show = () => ({ ...createTimeline(null, null), chunks: [{ key: "room", messages: [...messages] }] })
  const first = show()
  const previous = apply(project(first, "grouped", undefined, "me"))
  expect(previous.rows[0]?.activity?.kind).toBe("group")
  expect(project(first, "grouped", nickIndex(["Silt"]), "me")).toBeUndefined()
  const names = nickIndex(["fox"])
  const patch = project(first, "grouped", names, "me")
  expect(patch?.[0]).toEqual({ keep: { start: 0, count: 3 } })
  const updated = apply(patch, previous)
  messages[1] = { ...messages[1]!, nick: "Fern" }
  const next = show()
  const edit = project(next, "grouped", names, "me")
  expect(edit?.at(-1)).toEqual({ keep: { start: 3, count: 1 } })
  expect(apply(edit, updated)).toEqual(apply(createTranscript()(next, "grouped", names, "me")))
})
