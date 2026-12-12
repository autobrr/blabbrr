import { relativeDay, buildRows, messageActions, relayAction, quoteCut, shownOf, shownText, statusLine, statusSummary, type Piece } from "@/core/presentation"
import { nickFinder, roleMark } from "@/core/roster"
import type { Timeline } from "@/core/timeline"
import { isConversational, type Message, type Member, type StatusMode } from "@/protocol"

type NativeRow = {
  first: number
  day: boolean
  dayLabel?: string | null
  unread: boolean
  lead?: boolean
  author?: string
  actions?: ReturnType<typeof messageActions>
  relay?: ReturnType<typeof relayAction>
  summary?: string
  status?: string[]
  pieces?: readonly Piece[]
  links?: readonly string[]
  quote?: boolean
}

export function rowsFor(timeline: Timeline, mode: StatusMode, members: readonly Member[], self: string) {
  const nicks = nickFinder(members.map((m) => m.nick), self)
  const rows: NativeRow[] = []
  let previous: Message | null = null
  let day = false
  let unread = false
  let base = 0
  for (const { messages } of timeline.chunks) {
    const indices = new Map(messages.map((message, i) => [message.id, base + i]))
    for (const row of buildRows(messages, previous, timeline.divider, mode)) {
      if (row.kind === "day") { day = true; continue }
      if (row.kind === "unread") { unread = true; continue }
      const m = row.kind === "status" ? row.messages[0] : row.message
      const first = indices.get(m.id)
      if (first === undefined) throw new Error("Row outside its chunk")
      const item: NativeRow = { first, day, unread }
      if (day) item.dayLabel = relativeDay(m.ts, Date.now())
      if (row.kind === "status") {
        item.status = row.messages.map(statusLine)
        if (row.messages.length > 1) item.summary = statusSummary(row.messages)
      } else if (!isConversational(m.kind)) {
        item.status = [statusLine(m)]
      } else {
        item.lead = row.lead
        item.author = (roleMark(m.role)?.symbol ?? "") + m.nick
        item.actions = messageActions(m, row.showReply)
        item.relay = relayAction(m)
        const said = shownOf(m, row.showReply)
        const cut = quoteCut(said)
        item.quote = cut > 0
        const shown = shownText(m.text, m.style, said.slice(cut), nicks)
        item.pieces = shown.pieces
        item.links = shown.links
      }
      rows.push(item)
      day = false
      unread = false
    }
    previous = messages.at(-1) ?? previous
    base += messages.length
  }
  return rows
}
