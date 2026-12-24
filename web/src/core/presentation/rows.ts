import { isFoldable, rowBlocks, setAside, type Timeline, type WindowRows } from "@/core/timeline"
import { isConversational, type Buffer, type Message, type MessageId, type StatusMode } from "@/protocol"

import { dayBounds } from "./day"
import { messageLabels } from "./layout"

const groupWindowMs = 5 * 60_000
const nearbyReplies = 3

export type MarginMark = "came" | "left" | "other"

export type MarginLine = { readonly id: MessageId; readonly ts: number; readonly mark: MarginMark; readonly text: string }

export type Activity =
  | { readonly kind: "margin"; readonly text: string; readonly lines: readonly MarginLine[] }
  | { readonly kind: "event" | "single"; readonly text: string }
  | { readonly kind: "group"; readonly text: string; readonly lines: readonly { readonly id: MessageId; readonly text: string }[] }

export type MessageLayout = {
  readonly message: Message
  readonly lead: boolean
  readonly showReply: boolean
}

export function sameMessageLayout(before: MessageLayout, after: MessageLayout) {
  return before.message === after.message && before.lead === after.lead && before.showReply === after.showReply
}

export type Row =
  | { readonly kind: "day"; readonly key: string; readonly ts: number }
  | { readonly kind: "unread"; readonly key: string; readonly text: string }
  | (MessageLayout & { readonly kind: "message"; readonly key: string })
  | { readonly kind: "activity"; readonly key: string; readonly message: Message; readonly activity: Activity }

export function timelineJumps(timeline: Pick<Timeline, "divider" | "status" | "edge" | "following" | "unseen">, kind: Buffer["kind"]) {
  const { divider, status, edge, following, unseen } = timeline
  const unread = status === "ready" && divider !== null && kind !== "server" ? { id: divider, text: "Jump to where you left off" } : null
  if (status !== "ready" || (following && edge.kind === "attached")) return { unread, latest: null }
  const mentions = unseen.mentions > 0
  const count = mentions ? unseen.mentions : unseen.count
  const noun = mentions ? "mention" : "message"
  const text = count === 0 ? messageLabels.latest : `${count} new ${noun}${count === 1 ? "" : "s"}`
  return { unread, latest: { text, mentions } }
}

export function landingRow(timeline: WindowRows, mode: StatusMode, id: MessageId, unread = false) {
  let previous: Extract<Row, { message: Message }> | undefined
  let marker: string | undefined
  for (const { chunk, before, divider } of rowBlocks(timeline, mode)) {
    for (const row of buildRows(chunk.messages, before, divider, mode)) {
      if (row.kind === "unread" && unread && divider === id) marker = row.key
      if (row.kind !== "message" && row.kind !== "activity") continue
      if (row.kind === "activity" && row.activity.kind === "margin" && (unread || !row.activity.lines.some(line => line.id === id))) continue
      if (marker) return { key: marker, id: row.message.id, flash: previous?.message.id ?? row.message.id }
      if (!unread && (row.message.id >= id ||
        (row.kind === "activity" && "lines" in row.activity && row.activity.lines.some(line => line.id === id)))) {
        return { key: row.key, id: row.message.id, flash: row.message.id }
      }
      previous = row
    }
  }
  if (!unread && previous) return { key: previous.key, id: previous.message.id, flash: previous.message.id }
  return undefined
}

export function buildRows(messages: readonly Message[], previous: Message | null, divider: MessageId | null, statusMode: StatusMode): Row[] {
  const rows: Row[] = []
  const recent: MessageId[] = previous !== null && isConversational(previous.kind) ? [previous.id] : []
  let before = previous
  let [dayStart, dayEnd] = before !== null ? dayBounds(before.ts) : [Number.NaN, Number.NaN]
  let folding: [Message, ...Message[]] | null = null
  let aside: [Message, ...Message[]] | null = null

  function flushMargin() {
    if (aside === null) return
    const message = aside[0]
    const lines = aside.map((m) => ({ id: m.id, ts: m.ts, mark: marginMarks[m.kind] ?? "other", text: statusLine(m) }))
    rows.push({ kind: "activity", key: `s${message.id}`, message, activity: { kind: "margin", text: marginSummary(lines), lines } })
    aside = null
  }

  function flush() {
    if (folding === null) return
    const message = folding[0]
    const activity: Activity = folding.length === 1
      ? { kind: "single", text: statusLine(message) }
      : { kind: "group", text: statusSummary(folding), lines: folding.map((m) => ({ id: m.id, text: statusLine(m) })) }
    rows.push({ kind: "activity", key: `s${message.id}`, message, activity })
    folding = null
  }

  for (const message of messages) {
    if (setAside(message.kind, statusMode)) {
      if (statusMode === "margin") {
        if (aside === null) aside = [message]
        else aside.push(message)
      }
      continue
    }
    const last = rows.at(-1)?.kind
    flushMargin()
    const status = isFoldable(message.kind)
    let day = false
    if (before === null) {
      ;[dayStart, dayEnd] = dayBounds(message.ts)
    } else if (message.ts < dayStart || message.ts >= dayEnd) {
      const [nextStart, nextEnd] = dayBounds(message.ts)
      day = nextStart !== dayStart
      dayStart = nextStart
      dayEnd = nextEnd
    }
    const unread = divider !== null && (before === null || before.id <= divider) && message.id > divider
    if (!status || statusMode === "each" || day || unread) flush()
    if (day) rows.push({ kind: "day", key: `day-${message.id}`, ts: message.ts })
    if (unread) rows.push({ kind: "unread", key: `unread-${message.id}`, text: "New since you were last here" })
    if (status) {
      if (folding === null) folding = [message]
      else folding.push(message)
      before = message
      continue
    }
    if (!isConversational(message.kind)) {
      rows.push({ kind: "activity", key: `m${message.id}`, message, activity: { kind: "event", text: statusLine(message) } })
      before = message
      continue
    }
    const grouped =
      before !== null &&
      before.kind === "message" &&
      message.kind === "message" &&
      before.nick === message.nick &&
      before.role === message.role &&
      before.via === message.via &&
      message.ts - before.ts < groupWindowMs &&
      !day &&
      !unread &&
      last === "message"
    const showReply = message.reply !== undefined && (message.reply.body !== undefined || !recent.slice(-nearbyReplies).includes(message.reply.to))
    rows.push({ kind: "message", key: `m${message.id}`, message, lead: !grouped || showReply, showReply })
    recent.push(message.id)
    before = message
  }
  flush()
  flushMargin()
  return rows
}

const marginMarks: Partial<Record<Message["kind"], MarginMark>> = { join: "came", part: "left", quit: "left" }

const spokenEvents = 7

function marginSummary(lines: readonly MarginLine[]) {
  const earlier = lines.length - spokenEvents
  const spoken = lines.slice(-spokenEvents).map((line) => line.text).join(", ")
  return earlier > 0 ? `${spoken}, and ${earlier} earlier` : spoken
}

function names(messages: readonly Message[]): string {
  const unique = [...new Set(messages.map((message) => message.nick))]
  const [first, second, ...rest] = unique
  if (first === undefined) {
    return ""
  }
  if (second === undefined) {
    return first
  }
  if (rest.length === 0) {
    return `${first} and ${second}`
  }
  return `${first}, ${second} and ${rest.length} more`
}

export function statusSummary(messages: readonly Message[]): string {
  const joined = messages.filter((message) => message.kind === "join")
  const left = messages.filter((message) => message.kind === "part" || message.kind === "quit")
  const renamed = messages.filter((message) => message.kind === "nick")
  const modes = messages.filter((message) => message.kind === "mode")
  const parts: string[] = []
  if (joined.length > 0) {
    parts.push(`${names(joined)} joined`)
  }
  if (left.length > 0) {
    parts.push(`${names(left)} left`)
  }
  if (renamed.length > 0) {
    parts.push(`${names(renamed)} changed nick`)
  }
  if (modes.length > 0) {
    parts.push(modes.length === 1 ? "1 mode change" : `${modes.length} mode changes`)
  }
  return parts.join("; ")
}

function statusLine(message: Message): string {
  switch (message.kind) {
    case "join":
      return `${message.nick} joined`
    case "part":
      return message.text === "" ? `${message.nick} left` : `${message.nick} left (${message.text})`
    case "quit":
      return message.text === "" ? `${message.nick} quit` : `${message.nick} quit (${message.text})`
    case "nick":
      if (message.self && message.nick === message.text) return `You are now known as ${message.text}`
      return `${message.nick} is now ${message.text}`
    case "mode":
      return `${message.nick} set ${message.text}`
    case "kick": {
      const [victim = "", ...reason] = message.text.split(" ")
      return `${message.nick} kicked ${victim}${reason.length === 0 ? "" : ` (${reason.join(" ")})`}`
    }
    case "topic":
      if (message.nick === "") return message.text
      return message.text === "" ? `${message.nick} removed the topic` : `${message.nick} changed the topic to: ${message.text}`
    case "error":
      return message.text
    case "message":
    case "action":
    case "notice":
      return message.text
    default:
      return message.kind satisfies never
  }
}

const relayedLook = /^(?:\[[^\]\s]{1,32}\] +(?:<[^>\s]{1,32}> +)?|<[^>\s]{1,32}> +|\([^)\s]{1,32}\) +)\S/

export function relayAction(message: Message) {
  if (message.via !== undefined) {
    return { nick: message.via, enable: false, label: `${message.via} is not a relay` }
  }
  if (message.kind !== "message" || message.self || !relayedLook.test(message.text)) return null
  return { nick: message.nick, enable: true, label: `Treat ${message.nick} as a relay` }
}

export function messageActions(message: Message, showReply: boolean) {
  const reply = showReply ? message.reply : undefined
  return {
    replyLabel: `Reply to ${message.nick}`,
    bookmark: message.bookmarked ? "Remove bookmark" : "Bookmark message",
    save: !message.bookmarked,
    unread: !message.self && isConversational(message.kind) ? "Mark as unread" : null,
    link: `?buffer=${message.buffer}&message=${message.id}`,
    context: reply && {
      to: reply.to, nick: reply.nick, snippet: reply.unavailable ? "Original message unavailable" : reply.snippet, certainty: reply.certainty,
      unavailable: reply.unavailable,
      hint: reply.unavailable ? "The original message is no longer available." : reply.certainty === "addressed" ? "Probably a reply to this message. Jump to it." : "Jump to the message this replies to",
    },
  }
}
