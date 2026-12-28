import {
  listedBuffer,
  uploadDestinations, type DestinationList,
  membersChanged,
  message,
  messagesRevised,
  networkOrder,
  bufferOrder,
  conversationOrder,
  networkRemoved,
  sojuJob,
  sojuMove,
  type SojuJob,
  type SojuMove,
  bufferRemoved,
  networkStatus,
  notification,
  type ChatNotification,
  preferences,
  readState,
  resetNotice,
  snapshot,
  type Buffer,
  type BufferId,
  type ConversationOrder,
  type Message,
  type MessageId,
  type MembersChanged,
  type NetworkId,
  type NetworkStatus,
  type Preferences,
  type ReadState,
  type Snapshot,
} from "@/protocol"

const silenceLimitMs = 40_000
const resumeProbeMs = 20_000
const firstRetryMs = 500
const maxRetryMs = 15_000

export type StreamEvent =
  | { type: "destinations"; list: DestinationList | null }
  | { type: "snapshot"; snapshot: Snapshot; resumed: boolean }
  | { type: "message"; message: Message }
  | { type: "buffer"; buffer: Buffer }
  | { type: "read"; state: ReadState }
  | { type: "network"; status: NetworkStatus }
  | { type: "networkRemoved"; network: number }
  | { type: "sojuJob"; job: SojuJob }
  | { type: "sojuMove"; move: SojuMove }
  | { type: "bufferRemoved"; buffer: number; network: number }
  | { type: "buffersOrdered"; buffers: BufferId[]; pinned: boolean }
  | { type: "conversationsOrdered"; order: ConversationOrder }
  | { type: "networksOrdered"; networks: NetworkId[] }
  | { type: "reset"; head: MessageId }
  | ({ type: "members" } & MembersChanged)
  | { type: "revised"; buffer: BufferId; messages: Message[] }
  | { type: "preferences"; preferences: Preferences }

export type StreamStatus = "connecting" | "live" | "reconnecting"

export type StreamHandlers = {
  hold?: () => Promise<unknown> | undefined
  onNotification?: (note: ChatNotification) => void
  onEvent(event: StreamEvent): void
  onStatus(status: StreamStatus): void
}

export type Stream = { close(): void; probe(): void }

export type StreamFrame = { readonly type: string; readonly data: unknown }

export type EventSourceLike = {
  addEventListener(type: string, listener: (frame: StreamFrame) => void): void
  close(): void
}

export type StreamPlatform = {
  readonly open: (path: string) => EventSourceLike
  readonly visible: () => boolean
  readonly onShow: (listener: () => void) => () => void
  readonly onNetworkChange: (listener: () => void) => () => void
}

type Parser<T> = { parse(input: unknown): T }

export function openStream(handlers: StreamHandlers, platform: StreamPlatform): Stream {
  let source: EventSourceLike | null = null
  let lastSeen: MessageId | null = null
  let lastEventAt = 0
  let retryMs = firstRetryMs
  let retryTimer: ReturnType<typeof setTimeout> | undefined
  let silenceTimer: ReturnType<typeof setTimeout> | undefined
  let closed = false

  const armSilenceTimer = () => {
    clearTimeout(silenceTimer)
    lastEventAt = Date.now()
    silenceTimer = setTimeout(() => reconnect(0), silenceLimitMs)
  }

  const read = <T>(parser: Parser<T>, raw: StreamFrame, apply: (value: T) => void, damaged?: () => void) => {
    armSilenceTimer()
    let value: T
    try {
      value = parser.parse(typeof raw.data === "string" ? JSON.parse(raw.data) : raw.data)
    } catch {
      console.warn("blabbrr: dropped an event this client cannot read", raw.type)
      damaged?.()
      return
    }
    apply(value)
  }

  const connect = () => {
    if (closed || source !== null) return
    const held = handlers.hold?.()
    if (held) {
      void held.then(connect, connect)
      return
    }
    const resumed = lastSeen !== null
    const params = new URLSearchParams()
    if (lastSeen !== null) params.set("after", String(lastSeen))
    const notify = handlers.onNotification
    if (notify) params.set("notifications", "1")
    const query = params.toString()
    const opened = platform.open(query ? `/api/events?${query}` : "/api/events")
    source = opened
    armSilenceTimer()

    opened.addEventListener("snapshot", (raw) =>
      read(snapshot, raw, (value) => {
        retryMs = firstRetryMs
        lastSeen ??= value.head
        handlers.onStatus("live")
        handlers.onEvent({ type: "snapshot", snapshot: value, resumed })
      }),
    )
    if (notify) opened.addEventListener("notification", (raw) => read(notification, raw, notify))
    opened.addEventListener("message", (raw) =>
      read(message, raw, (value) => {
        lastSeen = Math.max(lastSeen ?? 0, value.id)
        handlers.onEvent({ type: "message", message: value })
      }),
    )
    opened.addEventListener("reset", (raw) =>
      read(resetNotice, raw, (value) => {
        lastSeen = value.head
        handlers.onEvent({ type: "reset", head: value.head })
      }),
    )
    opened.addEventListener("buffer", (raw) => read(listedBuffer, raw, (value) => {
      if (value !== null) handlers.onEvent({ type: "buffer", buffer: value })
      else read(bufferRemoved, raw, gone => handlers.onEvent({ type: "bufferRemoved", buffer: gone.id, network: gone.network }))
    }))
    opened.addEventListener("read", (raw) => read(readState, raw, (value) => handlers.onEvent({ type: "read", state: value })))
    opened.addEventListener("network", (raw) => read(networkStatus, raw, (value) => handlers.onEvent({ type: "network", status: value })))
    opened.addEventListener("soju-job", (raw) => read(sojuJob, raw, (value) => handlers.onEvent({ type: "sojuJob", job: value })))
    opened.addEventListener("soju-move", (raw) => read(sojuMove, raw, (value) => handlers.onEvent({ type: "sojuMove", move: value })))
    opened.addEventListener("network-removed", (raw) => read(networkRemoved, raw, (value) => handlers.onEvent({ type: "networkRemoved", network: value.id })))
    opened.addEventListener("buffer-removed", (raw) => read(bufferRemoved, raw, (value) => handlers.onEvent({ type: "bufferRemoved", buffer: value.id, network: value.network })))
    opened.addEventListener("buffers-ordered", (raw) => read(bufferOrder, raw, (value) => handlers.onEvent({ type: "buffersOrdered", ...value })))
    opened.addEventListener("conversations-ordered", (raw) => read(conversationOrder, raw, (order) => handlers.onEvent({ type: "conversationsOrdered", order })))
    opened.addEventListener("networks-ordered", (raw) => read(networkOrder, raw, (value) => handlers.onEvent({ type: "networksOrdered", networks: value.networks })))
    opened.addEventListener("members", (raw) => read(membersChanged, raw, (value) => handlers.onEvent({ type: "members", ...value })))
    opened.addEventListener("revised", (raw) => read(messagesRevised, raw, (value) => handlers.onEvent({ type: "revised", buffer: value.buffer, messages: value.messages })))
    opened.addEventListener("upload-destinations", raw => {
      const change = (list: DestinationList | null) => handlers.onEvent({ type: "destinations", list })
      read(uploadDestinations, raw, change, () => change(null))
    })
    opened.addEventListener("preferences", (raw) => read(preferences, raw, (value) => handlers.onEvent({ type: "preferences", preferences: value })))
    opened.addEventListener("ping", armSilenceTimer)
    opened.addEventListener("error", () => {
      if (source === opened) {
        reconnect(retryMs)
        retryMs = Math.min(retryMs * 2, maxRetryMs)
      }
    })
  }

  const reconnect = (delayMs: number) => {
    if (closed) {
      return
    }
    source?.close()
    source = null
    clearTimeout(silenceTimer)
    clearTimeout(retryTimer)
    handlers.onStatus("reconnecting")
    retryTimer = setTimeout(connect, delayMs + Math.random() * (delayMs / 4))
  }

  const probe = () => {
    if (!platform.visible()) {
      return
    }
    if (source === null || Date.now() - lastEventAt > resumeProbeMs) {
      reconnect(0)
    }
  }
  const wake = () => reconnect(0)

  const stopShow = platform.onShow(probe)
  const stopNetwork = platform.onNetworkChange(wake)
  handlers.onStatus("connecting")
  connect()

  return {
    close() {
      closed = true
      source?.close()
      clearTimeout(silenceTimer)
      clearTimeout(retryTimer)
      stopShow()
      stopNetwork()
    },
    probe() {
      if (source !== null) {
        reconnect(0)
      }
    },
  }
}
