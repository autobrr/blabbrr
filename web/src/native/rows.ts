import { relativeDay, buildRows, messageActions, relayAction, messageBody, type Activity } from "@/core/presentation"
import { nickFinder, roleMark } from "@/core/roster"
import type { Timeline } from "@/core/timeline"
import type { Message, Member, StatusMode } from "@/protocol"

declare function dayLabel(at: number, now: number): string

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

export function rowsFor(timeline: Timeline, mode: StatusMode, members: readonly Member[], self: string) {
  const nicks = nickFinder(members.map((m) => m.nick), self)
  const rows: NativeRow[] = []
  let previous: Message | null = null
  const now = Date.now()
  let day: string | undefined
  let unread: string | undefined
  let base = 0
  for (const { messages } of timeline.chunks) {
    const indices = new Map(messages.map((message, i) => [message.id, base + i]))
    for (const row of buildRows(messages, previous, timeline.divider, mode)) {
      if (row.kind === "day") { day = relativeDay(row.ts, now) ?? dayLabel(row.ts, now); continue }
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
    previous = messages.at(-1) ?? previous
    base += messages.length
  }
  return rows
}
