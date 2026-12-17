import { startOfDay, buildRows, messageActions, relayAction, messageBody, sameMessageLayout, secrecyTag, type MessageLayout, type Activity } from "@/core/presentation"
import { nickIndex, roleMark, trackNicks, transcriptNames, type RoleMark } from "@/core/roster"
import { rowBlocks, type RowBlock, type Timeline } from "@/core/timeline"
import type { Buffer, Message, Member, StatusMode } from "@/protocol"
import { dayLabel } from "./calendar"

type NativeRow = Partial<ReturnType<typeof messageBody>> & {
  first: number
  dayLabel?: string
  unread?: string
  lead?: boolean
  mark?: RoleMark | null
  actions?: ReturnType<typeof messageActions>
  relay?: ReturnType<typeof relayAction>
  secrecy?: ReturnType<typeof secrecyTag>
  activity?: Activity
}

type Segment =
  | { keep: { start: number; count: number } }
  | { insert: { lines: readonly Message[]; rows: NativeRow[] } }

type CachedRow = {
  day: string | undefined
  unread: string | undefined
} & (
  | { layout: MessageLayout; unchanged: ReturnType<typeof trackNicks>["unchanged"] }
  | { activity: number }
)

type Block = RowBlock & { start: number }

type Retained = Block & { rows: Map<number, CachedRow> }

type Room = Pick<Buffer, "kind" | "name">

type Snapshot = {
  room: Room | undefined
  index: ReturnType<typeof nickIndex>
  blocks: Map<string, Retained>
  timeline: Timeline
  mode: StatusMode
  members: readonly Member[] | undefined
  self: string
  day: number
}

function keep(segments: Segment[], start: number, count: number) {
  const last = segments.at(-1)
  if (last && "keep" in last && last.keep.start + last.keep.count === start) last.keep.count += count
  else segments.push({ keep: { start, count } })
}

export function createTranscript() {
  let last: Snapshot | undefined
  return (timeline: Timeline | undefined, mode: StatusMode, members: readonly Member[] | undefined, self: string, room?: Room) => {
    if (!timeline) {
      if (!last) return
      last = undefined
      return []
    }
    const now = Date.now()
    const day = startOfDay(now)
    const prior = last && last.mode === mode && last.day === day ? last : undefined
    const index = prior && prior.members === members && prior.room?.kind === room?.kind && prior.room?.name === room?.name
      ? prior.index
      : nickIndex(transcriptNames(room, members))
    const sameNames = index === prior?.index && self === prior.self
    if (prior?.timeline.chunks === timeline.chunks && sameNames && prior.timeline.divider === timeline.divider && prior.timeline.hasOlder === timeline.hasOlder) return
    const context = { index, self, sameNames, now, mode }
    const blocks = new Map<string, Retained>()
    const segments: Segment[] = []
    let start = 0
    let consumed = 0
    for (const { chunk, before, divider } of rowBlocks(timeline, mode)) {
      const { messages } = chunk
      const old = prior?.blocks.get(chunk.key)
      const cached = old && old.start >= consumed ? old : undefined
      if (cached) consumed = cached.start + cached.chunk.messages.length
      if (cached?.chunk === chunk && cached.before === before && cached.divider === divider &&
        (sameNames || matchesNames(cached, context))) {
        keep(segments, cached.start, messages.length)
        blocks.set(chunk.key, { ...cached, start })
      } else {
        const block = { chunk, start, before, divider }
        const rows = projectBlock(segments, block, context, cached)
        blocks.set(chunk.key, { ...block, rows })
      }
      start += messages.length
    }
    last = { timeline, mode, members, self, day, index, blocks, room }
    if (prior?.timeline.chunks !== timeline.chunks || segments.some((s) => "insert" in s)) return segments
  }
}

type Context = Pick<Snapshot, "index" | "self" | "mode"> & { now: number; sameNames: boolean }

function matchesNames(block: Retained, { index, self }: Context) {
  for (const row of block.rows.values()) {
    if ("layout" in row && !row.unchanged(index, self)) return false
  }
  return true
}

function projectBlock(segments: Segment[], block: Block, context: Context, cached?: Retained) {
  const { messages } = block.chunk
  const { index, self, sameNames, now, mode } = context
  const next = new Map<number, CachedRow>()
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
    const old = cached?.rows.get(offset)
    const count = row.kind === "activity" && row.activity.kind === "group" ? row.activity.lines.length : 1
    if (cached && old && old.day === day && old.unread === unread &&
      (row.kind === "activity"
        ? "activity" in old && old.activity === count && sameActivity(messages, cached.chunk.messages, offset, count)
        : "layout" in old && sameMessageLayout(old.layout, row) && (sameNames || old.unchanged(index, self)))) {
      insertUntil(offset)
      keep(segments, cached.start + offset, count)
      start = offset + count
      next.set(offset, old)
    } else if (row.kind === "activity") {
      next.set(offset, { day, unread, activity: count })
      rows.push({ ...item, activity: row.activity })
    } else {
      const { find, unchanged } = trackNicks(index, self)
      next.set(offset, { layout: row, day, unread, unchanged })
      rows.push({
        ...item,
        lead: row.lead,
        mark: row.lead ? roleMark(m.role) : null,
        actions: messageActions(m, row.showReply),
        relay: relayAction(m),
        secrecy: secrecyTag(m),
        ...messageBody(m, row.showReply, find),
      })
    }
    day = undefined
    unread = undefined
  }
  insertUntil(messages.length)
  return next
}

function sameActivity(messages: readonly Message[], previous: readonly Message[], offset: number, count: number) {
  for (let i = offset; i < offset + count; i++) {
    if (messages[i] !== previous[i]) return false
  }
  return true
}
