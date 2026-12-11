import type { Buffer, Topic } from "@/protocol"

import { clockTime, dayLabel, sameDay } from "../kit"

export type TopicView = { readonly line: string; readonly title: string; readonly credit: string; readonly motd: boolean }

const dayMs = 86_400_000

function when(at: number, now: number): string {
  const day = sameDay(at, now) ? "today" : sameDay(at, now - dayMs) ? "yesterday" : `on ${dayLabel(at, now)}`
  return `${day} at ${clockTime(at)}`
}

export function credit(verb: string, topic: Pick<Topic, "by" | "at">, now: number): string {
  const by = topic.by === undefined || topic.by === "" ? "" : ` by ${topic.by}`
  const at = topic.at === undefined || topic.at <= 0 ? "" : ` ${when(topic.at, now)}`
  return by === "" && at === "" ? "" : `${verb}${by}${at}`
}

export function topicView(kind: Buffer["kind"], place: string, topic: Topic | undefined, now: number): TopicView | null {
  if (topic === undefined || topic.text.trim() === "" || kind === "query") {
    return null
  }
  if (kind === "server") {
    return { line: "Message of the day", title: `Message of the day on ${place}`, credit: credit("Sent", topic, now), motd: true }
  }
  return { line: topic.text.replace(/\s*\n\s*/g, " ").trim(), title: `Topic of ${place}`, credit: credit("Set", topic, now), motd: false }
}
