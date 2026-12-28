import type { Message, MessageId, StatusMode } from "@/protocol"

import type { Chunk, Timeline } from "./model"

const foldable: ReadonlySet<Message["kind"]> = new Set<Message["kind"]>(["join", "part", "quit", "nick", "mode"])

export function isFoldable(kind: Message["kind"]) {
  return foldable.has(kind)
}

export function setAside(kind: Message["kind"], mode: StatusMode) {
  return (mode === "hidden" || mode === "margin") && foldable.has(kind)
}

export type RowBlock = {
  readonly chunk: Chunk
  readonly before: Message | null
  readonly divider: MessageId | null
}

export type WindowRows = Pick<Timeline, "chunks" | "divider" | "hasOlder">

type Joined = { readonly start: number; readonly from: readonly Chunk[]; readonly chunk: Chunk }

const joined = new WeakMap<Chunk, Joined>()

function join(chunk: Chunk, start: number, from: readonly Chunk[]): Chunk {
  const known = joined.get(chunk)
  if (known && known.start === start && known.from.length === from.length && known.from.every((part, i) => part === from[i])) return known.chunk
  const next = { key: chunk.key, messages: [chunk.messages.slice(start), ...from.map(part => part.messages.slice(0, leading(part)))].flat() }
  joined.set(chunk, { start, from, chunk: next })
  return next
}

function leading(chunk: Chunk) {
  const first = chunk.messages.findIndex(m => !foldable.has(m.kind))
  return first < 0 ? chunk.messages.length : first
}

function wholeMargins(chunks: readonly Chunk[]): readonly Chunk[] {
  const kept: { chunk: Chunk; start: number; from: Chunk[] }[] = []
  for (const chunk of chunks) {
    const last = kept.at(-1)
    const start = last ? leading(chunk) : 0
    if (start > 0) last?.from.push(chunk)
    if (start === 0 || start < chunk.messages.length) kept.push({ chunk, start, from: [] })
  }
  return kept.map(({ chunk, start, from }) => start === 0 && from.length === 0 ? chunk : join(chunk, start, from))
}

export function rowBlocks({ chunks, divider, hasOlder }: WindowRows, mode: StatusMode): RowBlock[] {
  const known = divider !== null && (!hasOlder || (chunks[0]?.messages[0]?.id ?? Infinity) <= divider)
  let previous: Message | null = null
  return (mode === "margin" ? wholeMargins(chunks) : chunks).map(chunk => {
    const before = previous
    const last = chunk.messages.findLast(m => !setAside(m.kind, mode))
    if (last) previous = last
    const crosses = known && last && (before === null || before.id <= divider) && last.id > divider
    return { chunk, before, divider: crosses ? divider : null }
  })
}
