import type { Message, MessageId, StatusMode } from "@/protocol"

import type { Chunk, Timeline } from "./model"

const foldable: ReadonlySet<Message["kind"]> = new Set<Message["kind"]>(["join", "part", "quit", "nick", "mode"])

export function isFoldable(kind: Message["kind"]) {
  return foldable.has(kind)
}

export type RowBlock = {
  readonly chunk: Chunk
  readonly before: Message | null
  readonly divider: MessageId | null
}

export type WindowRows = Pick<Timeline, "chunks" | "divider" | "hasOlder">

export function rowBlocks({ chunks, divider, hasOlder }: WindowRows, mode: StatusMode): RowBlock[] {
  const known = divider !== null && (!hasOlder || (chunks[0]?.messages[0]?.id ?? Infinity) <= divider)
  let previous: Message | null = null
  return chunks.map(chunk => {
    const before = previous
    const last = mode === "hidden" ? chunk.messages.findLast(m => !foldable.has(m.kind)) : chunk.messages.at(-1)
    if (last) previous = last
    const crosses = known && last && (before === null || before.id <= divider) && last.id > divider
    return { chunk, before, divider: crosses ? divider : null }
  })
}
