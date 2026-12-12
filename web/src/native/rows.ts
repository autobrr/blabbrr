import { startOfDay, buildRows, messageActions, relayAction, messageBody, sameMessageLayout, type MessageLayout, type Activity } from "@/core/presentation"
import { nickIndex, roleMark, trackNicks, type RoleMark } from "@/core/roster"
import type { Chunk, Timeline } from "@/core/timeline"
import type { Message, Member, StatusMode } from "@/protocol"
import { dayLabel } from "./calendar"

type NativeRow = Partial<ReturnType<typeof messageBody>> & {
  first: number
  dayLabel?: string
  unread?: string
  lead?: boolean
  mark?: RoleMark | null
  actions?: ReturnType<typeof messageActions>
  relay?: ReturnType<typeof relayAction>
  activity?: Activity
}

type Segment =
  | { keep: { start: number; count: number } }
  | { insert: { lines: readonly Message[]; rows: NativeRow[] } }

type CachedMessage = {
  layout: MessageLayout
  day: string | undefined
  unread: string | undefined
  unchanged: ReturnType<typeof trackNicks>["unchanged"]
}

type Block = {
  chunk: Chunk
  start: number
  divider: Timeline["divider"]
  before: Message | null
}

type Retained = Block & { rows: Map<number, CachedMessage> }

type Snapshot = {
  index: ReturnType<typeof nickIndex>
  blocks: Map<string, Retained>
  timeline: Timeline
  mode: StatusMode
  members: readonly Member[] | undefined
  self: string
  day: number
}

export function createTranscript() {
  let last: Snapshot | undefined
  return (timeline: Timeline | undefined, mode: StatusMode, members: readonly Member[] | undefined, self: string) => {
    if (!timeline) {
      if (!last) return
      last = undefined
      return []
    }
    const now = Date.now()
    const day = startOfDay(now)
    const prior = last && last.mode === mode && last.day === day ? last : undefined
    const index = prior && prior.members === members ? prior.index : nickIndex(members?.map((m) => m.nick) ?? [])
    const sameNames = index === prior?.index && self === prior.self
    if (prior?.timeline.chunks === timeline.chunks && sameNames && prior.timeline.divider === timeline.divider) return
    const context = { index, self, sameNames, now, mode }
    const blocks = new Map<string, Retained>()
    const segments: Segment[] = []
    let previous: Message | null = null
    let start = 0
    let consumed = 0
    for (const chunk of timeline.chunks) {
      const { messages } = chunk
      const divider = timeline.divider !== null && timeline.divider >= (previous?.id ?? 0) &&
        timeline.divider < (messages.at(-1)?.id ?? 0) ? timeline.divider : null
      const old = prior?.blocks.get(chunk.key)
      const cached = old && old.start >= consumed ? old : undefined
      if (cached) consumed = cached.start + cached.chunk.messages.length
      if (cached?.chunk === chunk && cached.before === previous && cached.divider === divider && sameNames) {
        segments.push({ keep: { start: cached.start, count: messages.length } })
        blocks.set(chunk.key, { ...cached, start })
      } else {
        const block = { chunk, start, before: previous, divider }
        const rows = projectBlock(segments, block, context, cached)
        blocks.set(chunk.key, { ...block, rows })
      }
      start += messages.length
      previous = messages.at(-1) ?? previous
    }
    last = { timeline, mode, members, self, day, index, blocks }
    if (prior?.timeline.chunks !== timeline.chunks || segments.some((s) => "insert" in s)) return segments
  }
}

type Context = Pick<Snapshot, "index" | "self" | "mode"> & { now: number; sameNames: boolean }

function projectBlock(segments: Segment[], block: Block, context: Context, cached?: Retained) {
  const { messages } = block.chunk
  const { index, self, sameNames, now, mode } = context
  const next = new Map<number, CachedMessage>()
  const indices = new Map(messages.map((message, i) => [message.id, i]))
  let day: string | undefined
  let unread: string | undefined
  let rows: NativeRow[] = []
  let start = 0
  const insertUntil = (end: number) => {
    if (end === start) return
    segments.push({ insert: { lines: messages.slice(start, end), rows } })
    rows = []
  }
  for (const row of buildRows(messages, block.before, block.divider, mode)) {
    if (row.kind === "day") { day = dayLabel(row.ts, now); continue }
    if (row.kind === "unread") { unread = row.text; continue }
    const m = row.message
    const offset = indices.get(m.id)
    if (offset === undefined) throw new Error("Row outside its chunk")
    const item: NativeRow = { first: offset - start, dayLabel: day, unread }
    if (row.kind === "activity") {
      rows.push({ ...item, activity: row.activity })
    } else {
      const old = cached?.rows.get(offset)
      if (cached && old && sameMessageLayout(old.layout, row) && old.day === day && old.unread === unread &&
        (sameNames || old.unchanged(index, self))) {
        insertUntil(offset)
        const last = segments.at(-1)
        const source = cached.start + offset
        if (last && "keep" in last && last.keep.start + last.keep.count === source) last.keep.count++
        else segments.push({ keep: { start: source, count: 1 } })
        start = offset + 1
        next.set(offset, old)
      } else {
        const { find, unchanged } = trackNicks(index, self)
        next.set(offset, { layout: row, day, unread, unchanged })
        rows.push({
          ...item,
          lead: row.lead,
          mark: row.lead ? roleMark(m.role) : null,
          actions: messageActions(m, row.showReply),
          relay: relayAction(m),
          ...messageBody(m, row.showReply, find),
        })
      }
    }
    day = undefined
    unread = undefined
  }
  insertUntil(messages.length)
  return next
}
