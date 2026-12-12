import type { Buffer, ListEntry, NetworkStatus, Topic } from "@/protocol"

import { relativeDay } from "./day"

export function memberButton(name: string, count: number | undefined) {
  const people = count === undefined ? "people" : `${count} ${count === 1 ? "person" : "people"}`
  return { show: `Show the ${people} in ${name}`, hide: "Hide the people list", count: String(count ?? "–") }
}

export function placeName(buffer: Pick<Buffer, "kind" | "name" | "network">, networks: ReadonlyArray<Pick<NetworkStatus, "id" | "name">>): string {
  return buffer.kind === "server" ? (networks.find((network) => network.id === buffer.network)?.name ?? "Server") : buffer.name
}

export const topicSettings = "Edit the topic and settings"
export const motdHint = "Click to read it."

export function topicFormat(clockTime: (at: number) => string, dayLabel: (at: number, now: number) => string) {
  function when(at: number, now: number): string {
    const day = relativeDay(at, now)?.toLowerCase() ?? `on ${dayLabel(at, now)}`
    return `${day} at ${clockTime(at)}`
  }

  function credit(verb: string, topic: Pick<Topic, "by" | "at">, now: number): string {
    const by = topic.by === undefined || topic.by === "" ? "" : ` by ${topic.by}`
    const at = topic.at === undefined || !Number.isFinite(topic.at) || topic.at <= 0 ? "" : ` ${when(topic.at, now)}`
    return by === "" && at === "" ? "" : `${verb}${by}${at}`
  }

  function entryCredit(entry: ListEntry, now: number): string {
    return credit("Set", { by: entry.by, at: entry.at === undefined ? undefined : Date.parse(entry.at) }, now)
  }

  function topicView(kind: Buffer["kind"], place: string, topic: Topic | undefined, now: number) {
    if (topic === undefined || topic.text.trim() === "" || kind === "query") return null
    if (kind === "server") {
      return { line: "Message of the day", title: `Message of the day on ${place}`, credit: credit("Sent", topic, now), motd: true }
    }
    return { line: topic.text.replace(/\s*\n\s*/g, " ").trim(), title: `Topic of ${place}`, credit: credit("Set", topic, now), motd: false }
  }

  return { entryCredit, topicView }
}
