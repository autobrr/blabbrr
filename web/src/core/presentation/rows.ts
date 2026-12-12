import { isConversational, type Message, type MessageId, type StatusMode } from "@/protocol"

import { sameDay } from "./day"

const groupWindowMs = 5 * 60_000
const nearbyReplies = 3

export type Row =
  | { readonly kind: "day"; readonly key: string; readonly ts: number }
  | { readonly kind: "unread"; readonly key: string }
  | { readonly kind: "message"; readonly key: string; readonly message: Message; readonly lead: boolean; readonly showReply: boolean }
  | { readonly kind: "status"; readonly key: string; readonly messages: readonly [Message, ...Message[]] }

const foldable = new Set<Message["kind"]>(["join", "part", "quit", "nick", "mode"])

export function buildRows(messages: readonly Message[], previous: Message | null, divider: MessageId | null, statusMode: StatusMode): Row[] {
  const rows: Row[] = []
  const recent: MessageId[] = previous !== null && isConversational(previous.kind) ? [previous.id] : []
  let before = previous
  let folding: [Message, ...Message[]] | null = null

  for (const message of messages) {
    const status = foldable.has(message.kind)
    if (status && statusMode === "hidden") {
      continue
    }
    if (before !== null && !sameDay(before.ts, message.ts)) {
      rows.push({ kind: "day", key: `day-${message.id}`, ts: message.ts })
      folding = null
    }
    if (divider !== null && before !== null && before.id <= divider && message.id > divider) {
      rows.push({ kind: "unread", key: `unread-${message.id}` })
      folding = null
    }
    if (status) {
      if (folding === null || statusMode === "each") {
        folding = [message]
        rows.push({ kind: "status", key: `s${message.id}`, messages: folding })
      } else {
        folding.push(message)
      }
      before = message
      continue
    }
    folding = null
    const grouped =
      before !== null &&
      before.kind === "message" &&
      message.kind === "message" &&
      before.nick === message.nick &&
      before.via === message.via &&
      message.ts - before.ts < groupWindowMs &&
      sameDay(before.ts, message.ts) &&
      rows.at(-1)?.kind === "message"
    const showReply = message.reply !== undefined && (message.reply.body !== undefined || !recent.slice(-nearbyReplies).includes(message.reply.to))
    rows.push({ kind: "message", key: `m${message.id}`, message, lead: !grouped || showReply, showReply })
    if (isConversational(message.kind)) {
      recent.push(message.id)
    }
    before = message
  }
  return rows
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

export function statusLine(message: Message): string {
  switch (message.kind) {
    case "join":
      return `${message.nick} joined`
    case "part":
      return message.text === "" ? `${message.nick} left` : `${message.nick} left (${message.text})`
    case "quit":
      return message.text === "" ? `${message.nick} quit` : `${message.nick} quit (${message.text})`
    case "nick":
      return `${message.nick} is now ${message.text}`
    case "mode":
      return `${message.nick} set ${message.text}`
    case "kick":
      return `${message.nick} kicked ${message.text}`
    case "topic":
      return `${message.nick} changed the topic to: ${message.text}`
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
    context: reply && {
      to: reply.to, nick: reply.nick, snippet: reply.snippet, certainty: reply.certainty,
      hint: reply.certainty === "addressed" ? "Probably a reply to this message. Jump to it." : "Jump to the message this replies to",
    },
  }
}
