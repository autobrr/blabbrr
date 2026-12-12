import { messagesOf, type PendingReply, type Timeline } from "@/core/timeline"
import { isConversational, type Buffer, type Member, type Message, type NetworkStatus, type QuoteMode } from "@/protocol"

import { isCommand } from "./command"

export function recentSpeakers(timeline: Timeline | null) {
  return timeline === null ? [] : messagesOf(timeline).filter((message) => isConversational(message.kind) && !message.self).reverse()
}

export function draftReply(message: Message): PendingReply {
  return { to: message.id, nick: message.nick, snippet: message.reply?.body ?? message.text }
}

export function replyTarget(speakers: readonly Message[], reply: number | null, direction: -1 | 1) {
  const current = speakers.findIndex((message) => message.id === reply)
  if (direction === 1 && current <= 0) return null
  return speakers[Math.max(current - direction, 0)]
}

export function completionNames(speakers: readonly Message[], members: readonly Member[] | undefined) {
  return [...speakers.map((message) => message.nick), ...(members ?? []).map((member) => member.nick)]
}

const quoteChoices: ReadonlyArray<{ mode: QuoteMode; label: string; hint: string }> = [
  { mode: "auto", label: "Auto", hint: "Quote only when the message is far up" },
  { mode: "always", label: "Quote", hint: "Always include a short quote" },
  { mode: "never", label: "Name only", hint: "Only put the nick in front" },
]

const waitingPhases = {
  connecting: "is connecting",
  authenticating: "is signing in",
  joining: "is joining channels",
  waiting: "is reconnecting",
} as const

export const replyBar = {
  target: "Replying to",
  before: "The channel sees",
  after: "before your text.",
  label: "How to point at the message",
  cancel: "Stop replying",
  cancelHint: "Stop replying (Esc)",
  choices: quoteChoices,
}

export function composerPanel(
  buffer: Pick<Buffer, "kind" | "name" | "closed">,
  network: Pick<NetworkStatus, "name" | "phase"> | null,
  text: string,
  running: boolean,
) {
  const phase = network?.phase ?? "connecting"
  const name = network?.name ?? "This network"
  if (phase === "stopped") {
    return { kind: "connect", note: `${name} is disconnected.`, action: "Connect", disabled: running } as const
  }
  if (buffer.closed) {
    return { kind: "rejoin", note: `You left ${buffer.name}.`, action: "Join again", command: `/join ${buffer.name}`, disabled: running } as const
  }
  const server = buffer.kind === "server"
  const message = `Message ${buffer.name}`
  return {
    kind: "write",
    server,
    command: server || isCommand(text),
    placeholder: server ? "Type a command, like /join" : message,
    label: server ? `Command for ${name}` : message,
    action: server ? "Run command" : "Send message",
    hint: "Send (Enter)",
    disabled: running || text.trim() === "",
    note: phase === "ready" ? null : `${network?.name ?? "The network"} ${waitingPhases[phase]}. What you send now goes out when it is back.`,
  } as const
}
