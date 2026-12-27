import { messagesOf, type Draft, type PendingReply, type Timeline } from "@/core/timeline"
import { isConversational, operatorCommand, operatorHint, type Buffer, type BufferId, type ImageMode, type Member, type Message, type NetworkId, type NetworkStatus, type QuoteMode } from "@/protocol"

import { isCommand, recallable } from "./command"
import { attachment, nextImage, uploadNote, type UploadProgress } from "./upload"

export function recentSpeakers(timeline: Timeline | null) {
  return timeline === null ? [] : messagesOf(timeline).filter((message) => isConversational(message.kind) && !message.self).reverse()
}

export function draftReply(message: Message): PendingReply {
  return { to: message.id, nick: message.nick, snippet: message.reply?.body ?? message.text, audienceUnknown: message.audienceUnknown }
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

export function replyBar(reply: PendingReply | null = null) {
  return {
    target: reply?.audienceUnknown ? "Message from" : "Replying to",
    label: "How to point at the message",
    cancel: "Stop replying",
    cancelHint: "Stop replying (Esc)",
    choices: quoteChoices,
  }
}

export function replyExplanation(value: string | undefined) {
  const prefix = value?.trim()
  return prefix ? { before: "Recipients see ", prefix, after: " before your text." } : null
}

const blockedReply = "You can’t reply because soju didn’t save who could read this message. Close this bar to send a new message."

export type ComposerUploads = { readonly access: "ready" | "setup" | "off"; readonly progress: UploadProgress | null; readonly mode?: ImageMode | null }

export function composerPanel(
  buffer: Pick<Buffer, "kind" | "name" | "closed">,
  network: Pick<NetworkStatus, "name" | "phase"> | null,
  text: string,
  running: boolean,
  uploads: ComposerUploads = { access: "off", progress: null },
  reply: PendingReply | null = null,
) {
  const phase = network?.phase ?? "connecting"
  const name = network?.name ?? "This network"
  const progress = uploads.progress
  const ready = uploads.access === "ready"
  const transfer = progress === null ? null : "failure" in progress
    ? {
        note: uploadNote(progress), stop: "Dismiss", attempt: progress.attempt,
        retry: ready && phase !== "stopped" ? "Choose again" : null,
        compact: progress.failure === "unconfirmed" ? uploadNote(progress, true) : null,
      }
    : { note: uploadNote(progress), stop: "Cancel upload", attempt: null, retry: null, compact: null }
  if (phase === "stopped") {
    return { kind: "connect", transfer, note: `${name} is disconnected.`, action: "Connect", disabled: running } as const
  }
  if (buffer.closed && buffer.kind === "query") {
    return { kind: "rejoin", transfer: null, note: `Your chat with ${buffer.name} is closed.`, action: "Reopen chat", command: "/query", disabled: running } as const
  }
  if (buffer.closed) {
    return { kind: "rejoin", transfer: null, note: `You left ${buffer.name}.`, action: "Join again", command: `/join ${buffer.name}`, disabled: running } as const
  }
  const server = buffer.kind === "server"
  const operator = operatorCommand(text)
  const command = server || isCommand(text) || operator !== null
  const delivery = command ? "Commands won’t be retried." : "What you send now goes out when it is back."
  const message = `Message ${buffer.name}`
  const blocked = reply?.audienceUnknown ? blockedReply : null
  return {
    kind: "write",
    server,
    command,
    placeholder: server ? "Type a command, like /join" : message,
    label: server ? `Command for ${name}` : message,
    action: server ? "Run command" : "Send message",
    hint: "Send (Enter)",
    blocked,
    disabled: running || blocked !== null || text.trim() === "",
    override: uploads.mode ? nextImage(uploads.mode) : null,
    attach: server ? null : ready ? attachment : uploads.access === "setup" ? { label: "Set up uploads", hint: "Add an upload destination in Settings", setup: true } : null,
    transfer,
    note: transfer !== null ? transfer.note
      : phase !== "ready" ? `${network?.name ?? "The network"} ${waitingPhases[phase]}. ${delivery}`
      : operator ? operatorHint : null,
  } as const
}

type ComposerPort = {
  send(room: BufferId, draft: Draft): boolean
  command(room: BufferId, text: string): Promise<boolean>
  setConnected(network: NetworkId, connected: boolean): Promise<void>
  drafting(room: BufferId): void
}
type CommandState =
  | { running: true; refusal: null }
  | { running: false; refusal: string | null }

const idle = { running: false, refusal: null } as const
const editedWhileRunning = { running: true, refusal: null } as const

export function createComposer(port: ComposerPort) {
  type Recent = { lines: string[]; position: number; draft: string }
  const history = new Map<BufferId, Recent>()
  function remember(buffer: Buffer, text: string) {
    if (operatorCommand(text) || !recallable(text, buffer.kind)) return
    const room = buffer.id
    const recent = history.get(room) ?? { lines: [], position: 0, draft: "" }
    if (text !== recent.lines.at(-1)) recent.lines.push(text)
    if (recent.lines.length > 50) recent.lines.shift()
    recent.position = recent.lines.length
    recent.draft = ""
    history.set(room, recent)
  }

  function recall(room: BufferId, text: string, direction: -1 | 1) {
    const recent = history.get(room)
    if (!recent || /[\r\n]/.test(text) || operatorCommand(text) || state(room).running) return null
    if (recent.lines[recent.position] !== text) recent.position = recent.lines.length
    const next = recent.position + direction
    if (next < 0 || next > recent.lines.length) return null
    if (recent.position === recent.lines.length) recent.draft = text
    recent.position = next
    return recent.lines[next] ?? recent.draft
  }

  const states = new Map<BufferId, CommandState>()
  const listeners = new Set<() => void>()
  const state = (room: BufferId) => states.get(room) ?? idle

  function publish(room: BufferId, next: CommandState) {
    if (next === idle) states.delete(room)
    else states.set(room, next)
    listeners.forEach((listener) => listener())
  }

  function edited(room: BufferId, recalling = false) {
    port.drafting(room)
    const recent = history.get(room)
    if (recent && !recalling) {
      recent.position = recent.lines.length
      recent.draft = ""
    }
    const current = state(room)
    if (current === idle || current === editedWhileRunning) return
    publish(room, current.running ? editedWhileRunning : idle)
  }

  async function submit(buffer: Buffer, network: NetworkStatus | null, draft: Draft | null, clear: () => void) {
    const room = buffer.id
    const text = draft?.text ?? ""
    const panel = composerPanel(buffer, network, text, state(room).running, undefined, draft?.replyTo)
    if (panel.disabled) return
    if (panel.kind === "write") {
      if (!draft) return
      if (!panel.command) {
        edited(room)
        if (!port.send(room, draft)) return
        remember(buffer, text)
        clear()
        return
      }
    } else if (draft) return

    const pending = { running: true, refusal: null } as const
    publish(room, pending)
    try {
      if (panel.kind === "connect") await port.setConnected(buffer.network, true)
      else if (!await port.command(room, panel.kind === "rejoin" ? panel.command : text)) {
        publish(room, idle)
        return
      }
    } catch (error) {
      const refusal = error instanceof Error ? error.message : "That did not work."
      publish(room, state(room) === pending ? { running: false, refusal } : idle)
      return
    }
    if (draft) remember(buffer, text)
    const sent = draft && state(room) === pending
    publish(room, idle)
    if (sent) clear()
  }

  return {
    state, edited, submit, recall,
    running: () => [...states.values()].some(({ running }) => running),
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
  }
}
