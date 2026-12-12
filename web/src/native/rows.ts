import { startOfDay, buildRows, messageActions, relayAction, messageBody, type Activity } from "@/core/presentation"
import { nickIndex, roleMark, trackNicks, type NickFinder } from "@/core/roster"
import type { Chunk, Timeline } from "@/core/timeline"
import type { Message, Member, StatusMode } from "@/protocol"
import { dayLabel } from "./calendar"

type NativeRow = Partial<ReturnType<typeof messageBody>> & {
  first: number
  dayLabel?: string
  unread?: string
  lead?: boolean
  author?: string
  actions?: ReturnType<typeof messageActions>
  relay?: ReturnType<typeof relayAction>
  activity?: Activity
}

type Segment =
  | { keep: { start: number; count: number } }
  | { insert: { lines: readonly Message[]; rows: NativeRow[] } }

type Retained = {
  start: number
  divider: Timeline["divider"]
  before: Message | null
  unchanged: ReturnType<typeof trackNicks>["unchanged"]
}

type Snapshot = {
  index: ReturnType<typeof nickIndex>
  blocks: Map<Chunk, Retained>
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
    const blocks = new Map<Chunk, Retained>()
    const segments: Segment[] = []
    let previous: Message | null = null
    let start = 0
    for (const chunk of timeline.chunks) {
      const { messages } = chunk
      const divider = timeline.divider !== null && timeline.divider >= (previous?.id ?? 0) &&
        timeline.divider < (messages.at(-1)?.id ?? 0) ? timeline.divider : null
      const cached = prior?.blocks.get(chunk)
      if (cached && cached.before === previous && cached.divider === divider && (sameNames || cached.unchanged(index, self))) {
        segments.push({ keep: { start: cached.start, count: messages.length } })
        blocks.set(chunk, { ...cached, start })
      } else {
        const { find, unchanged } = trackNicks(index, self)
        const rows = rowsFor(messages, previous, divider, mode, find, now)
        segments.push({ insert: { lines: messages, rows } })
        blocks.set(chunk, { start, before: previous, divider, unchanged })
      }
      start += messages.length
      previous = messages.at(-1) ?? previous
    }
    last = { timeline, mode, members, self, day, index, blocks }
    if (prior?.timeline.chunks !== timeline.chunks || segments.some((s) => "insert" in s)) return segments
  }
}

function rowsFor(messages: readonly Message[], previous: Message | null, divider: Timeline["divider"], mode: StatusMode, nicks: NickFinder, now: number) {
  let day: string | undefined
  let unread: string | undefined
  const rows: NativeRow[] = []
  const indices = new Map(messages.map((message, i) => [message.id, i]))
  for (const row of buildRows(messages, previous, divider, mode)) {
    if (row.kind === "day") { day = dayLabel(row.ts, now); continue }
    if (row.kind === "unread") { unread = row.text; continue }
    const m = row.message
    const first = indices.get(m.id)
    if (first === undefined) throw new Error("Row outside its chunk")
    const item: NativeRow = { first, dayLabel: day, unread }
    if (row.kind === "activity") {
      item.activity = row.activity
    } else {
      item.lead = row.lead
      item.author = (roleMark(m.role)?.symbol ?? "") + m.nick
      item.actions = messageActions(m, row.showReply)
      item.relay = relayAction(m)
      Object.assign(item, messageBody(m, row.showReply, nicks))
    }
    rows.push(item)
    day = undefined
    unread = undefined
  }
  return rows
}
