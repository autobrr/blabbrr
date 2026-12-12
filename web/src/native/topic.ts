import { motdHint, shownText, topicFormat, topicSettings } from "@/core/presentation"
import type { Buffer } from "@/protocol"

declare function clockTime(at: number): string
declare function dayLabel(at: number, now: number): string

const { entryCredit, topicView } = topicFormat(clockTime, dayLabel)
export { entryCredit }

export function topicFor(room: Buffer, place: string) {
  const view = topicView(room.kind, place, room.topic, Date.now())
  if (!view || !room.topic) return null
  return {
    ...view,
    ...shownText(room.topic.text, room.topic.style),
    tooltip: [view.motd ? "" : view.line, view.credit, view.motd ? motdHint : ""].filter(Boolean).join("\n"),
    edit: room.kind === "channel" && !room.closed ? topicSettings : null,
  }
}
