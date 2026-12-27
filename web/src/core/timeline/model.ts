import { isConversational, type Message, type MessageId, type Page, type PageCursor, type QuoteMode } from "@/protocol"

import { isFoldable } from "./blocks"

export const limits = { chunk: 50, chunks: 16, page: 100, longPage: 400, tail: 200, instantTail: 40 } as const

export type Chunk = { readonly key: string; readonly messages: readonly Message[] }

export type Edge = { readonly kind: "attached" } | { readonly kind: "detached"; readonly floor: MessageId | null; readonly tail: readonly Message[]; readonly behind: boolean }

export type Load = { readonly kind: "latest" } | { readonly kind: "around"; readonly id: MessageId; readonly unread?: boolean }

export type Target = { readonly row: MessageId | "latest"; readonly unread?: boolean }

export type PendingStatus = "sending" | "waiting" | "sent" | "failed"

export type PendingReply = { readonly to: MessageId; readonly nick: string; readonly snippet: string; readonly audienceUnknown?: boolean }

export type Draft = { readonly text: string; readonly quote: QuoteMode; readonly replyTo?: PendingReply }

export type Pending = {
  readonly tag: string
  readonly text: string
  readonly ts: number
  readonly status: PendingStatus
  readonly quote: QuoteMode
  readonly reply?: PendingReply
  readonly error?: string
}

export type Slot = "window" | "older" | "newer"

export type Cursor = PageCursor

export type Fetch = { readonly slot: Slot; readonly load: Load; readonly cursor: Cursor }

type Flags = { readonly older: boolean; readonly newer: boolean }

export type GifPress = "play" | "pause"

export type Timeline = {
  readonly gifPresses: ReadonlyMap<MessageId, ReadonlyMap<string, GifPress>>
  readonly status: "loading" | "ready" | "failed"
  readonly load: Load
  readonly chunks: readonly Chunk[]
  readonly hasOlder: boolean
  readonly edge: Edge
  readonly following: boolean
  readonly unseen: { readonly count: number; readonly mentions: number }
  readonly want: Flags
  readonly inflight: Flags & { readonly window: boolean }
  readonly failed: Flags
  readonly target: Target | null
  readonly divider: MessageId | null
  readonly pending: readonly Pending[]
}

export type TimelineEvent =
  | { type: "gif"; id: MessageId; link: string; press: GifPress }
  | { type: "near"; edge: "older" | "newer"; near: boolean }
  | { type: "retry" }
  | { type: "requested"; slot: Slot }
  | { type: "page"; fetch: Fetch; page: Page }
  | { type: "pageFailed"; fetch: Fetch }
  | { type: "live"; message: Message }
  | { type: "gap"; head: MessageId }
  | { type: "expired"; head: MessageId; through: MessageId; mention?: MessageId }
  | { type: "olderAdded" }
  | { type: "revised"; messages: readonly Message[] }
  | { type: "follow"; following: boolean }
  | { type: "jump"; id: MessageId; marker?: "visible" | "missing" }
  | { type: "cancelJump"; id: MessageId }
  | { type: "latest" }
  | { type: "divider"; at: MessageId | null }
  | { type: "queued"; pending: Pending }
  | { type: "sendSettled"; tag: string; status: Exclude<PendingStatus, "sending">; error?: string }
  | { type: "resend"; tag: string }
  | { type: "discard"; tag: string }

const pageChunks = limits.page / limits.chunk
const smallestShare = 1 / 8
const shares = new WeakMap<Chunk, number>()
const noFlags: Flags = { older: false, newer: false }
const idle = { window: false, older: false, newer: false } as const
const nothingUnseen = { count: 0, mentions: 0 } as const

export function createTimeline(floor: MessageId | null, divider: MessageId | null): Timeline {
  return {
    status: "loading",
    load: { kind: "latest" },
    chunks: [],
    gifPresses: new Map(),
    hasOlder: false,
    edge: { kind: "detached", floor, tail: [], behind: true },
    following: true,
    unseen: nothingUnseen,
    want: noFlags,
    inflight: idle,
    failed: noFlags,
    target: null,
    divider,
    pending: [],
  }
}

export function oldestId(timeline: Timeline): MessageId | null {
  return timeline.chunks[0]?.messages[0]?.id ?? null
}

export function newestId(timeline: Timeline): MessageId | null {
  return timeline.chunks.at(-1)?.messages.at(-1)?.id ?? null
}

export function messagesOf(timeline: Timeline): Message[] {
  return timeline.chunks.flatMap((chunk) => chunk.messages)
}

export function contains(timeline: Timeline, id: MessageId): boolean {
  return timeline.chunks.some((chunk) => {
    const first = chunk.messages[0]
    const last = chunk.messages.at(-1)
    if (first === undefined || last === undefined || id < first.id || id > last.id) {
      return false
    }
    return chunk.messages.some((message) => message.id === id)
  })
}

function windowShare(chunk: Chunk): number {
  const known = shares.get(chunk)
  if (known !== undefined) return known
  const talk = chunk.messages.filter((message) => !isFoldable(message.kind)).length
  const share = talk === chunk.messages.length ? 1 : Math.min(1, Math.max(smallestShare, talk * smallestShare))
  shares.set(chunk, share)
  return share
}

function windowUsed(chunks: readonly Chunk[]): number {
  return chunks.reduce((sum, chunk) => sum + windowShare(chunk), 0)
}

function regularPageShare({ chunks, edge }: Timeline, slot: "older" | "newer"): number {
  const last = chunks.at(-1)
  const refills = slot === "newer" && edge.kind === "detached" && last !== undefined && last.messages.length < limits.chunk
  return pageChunks + (refills ? 1 - windowShare(last) : 0)
}

export function wouldTrim(timeline: Timeline) {
  return windowUsed(timeline.chunks) + regularPageShare(timeline, "newer") > limits.chunks
}

function withPage({ chunks }: Timeline, slot: "older" | "newer", messages: readonly Message[]): readonly Chunk[] {
  return slot === "older" ? [...chunked(messages), ...chunks] : appended(chunks, messages)
}

function fittingPage(timeline: Timeline, slot: "older" | "newer", page: Page): Page {
  const regular = windowUsed(timeline.chunks) + regularPageShare(timeline, slot)
  const crowds = (messages: readonly Message[]) => {
    const chunks = withPage(timeline, slot, messages)
    return windowUsed(chunks) > regular && wouldTrim({ ...timeline, chunks })
  }
  let { messages } = page
  while (messages.length > limits.page && crowds(messages)) {
    const kept = Math.max(messages.length - limits.chunk, limits.page)
    messages = slot === "older" ? messages.slice(-kept) : messages.slice(0, kept)
  }
  if (messages === page.messages) return page
  return { ...page, messages, ...(slot === "older" ? { hasOlder: true } : { hasNewer: true }) }
}

export function pageLimit(timeline: Timeline | undefined, { slot }: Fetch): number {
  if (timeline === undefined || slot === "window") return limits.page
  const edge = slot === "older" ? timeline.chunks[0] : timeline.chunks.at(-1)
  const fits = windowUsed(timeline.chunks) + limits.longPage / limits.chunk <= limits.chunks || wouldTrim(timeline)
  return fits && edge !== undefined && windowShare(edge) === smallestShare ? limits.longPage : limits.page
}

export function due(timeline: Timeline, direction?: "older" | "newer"): Fetch[] {
  const { load } = timeline
  if (timeline.status === "loading") {
    if (timeline.inflight.window) {
      return []
    }
    const cursor: Cursor = load.kind === "latest" ? { latest: true }
      : load.unread ? { around: load.id, unread: true } : { around: load.id }
    return [{ slot: "window", load, cursor }]
  }
  if (timeline.status === "failed") {
    return []
  }
  const fetches: Fetch[] = []
  const tight = wouldTrim(timeline)
  const oldest = oldestId(timeline)
  const { edge } = timeline
  const olderWanted = direction ? direction === "older" : timeline.want.older && !(tight && (timeline.want.newer || timeline.following))
  if (olderWanted && timeline.hasOlder && oldest !== null && !timeline.inflight.older && !timeline.failed.older) {
    fetches.push({ slot: "older", load, cursor: { before: oldest } })
  }
  if (edge.kind === "detached" && !timeline.inflight.newer && !timeline.failed.newer) {
    const wanted = direction ? direction === "newer" : timeline.following || (timeline.want.newer && !(tight && timeline.want.older))
    const useful = edge.behind || edge.floor !== null
    if (wanted && useful) {
      fetches.push({ slot: "newer", load, cursor: { after: newestId(timeline) ?? 0 } })
    }
  }
  return fetches
}

export function reduce(timeline: Timeline, event: TimelineEvent): Timeline {
  switch (event.type) {
    case "gif": {
      if (!contains(timeline, event.id)) return timeline
      const links = new Map(timeline.gifPresses.get(event.id)).set(event.link, event.press)
      return { ...timeline, gifPresses: new Map(timeline.gifPresses).set(event.id, links) }
    }
    case "near":
      if (timeline.want[event.edge] === event.near) {
        return timeline
      }
      return { ...timeline, want: { ...timeline.want, [event.edge]: event.near } }
    case "retry":
      if (timeline.status === "failed") {
        return { ...timeline, status: "loading", failed: noFlags }
      }
      return timeline.failed.older || timeline.failed.newer ? { ...timeline, failed: noFlags } : timeline
    case "requested":
      return { ...timeline, inflight: { ...timeline.inflight, [event.slot]: true } }
    case "page":
      return event.fetch.load === timeline.load ? applyPage(timeline, event.fetch, event.page) : timeline
    case "pageFailed":
      return event.fetch.load === timeline.load ? applyFailure(timeline, event.fetch.slot) : timeline
    case "live":
      return applyLive(timeline, event.message)
    case "expired": {
      const loaded = messagesOf(timeline)
      const affected = (line: Message) => line.id <= event.through || (line.reply !== undefined && !line.reply.unavailable && line.reply.to <= event.through)
      if (timeline.status === "ready" && !Object.values(timeline.inflight).some(Boolean) &&
        !loaded.some(affected) && (timeline.edge.kind === "attached" || !timeline.edge.tail.some(affected))) return timeline
      const fresh = createTimeline(event.head, timeline.divider)
      const kept = { ...fresh, pending: timeline.pending.filter((line) => line.status !== "sent") }
      if (event.mention !== undefined) return { ...kept, load: { kind: "around", id: event.mention }, following: false }
      if (timeline.following) return kept
      const { load } = timeline
      const retained = (line: Message) => line.id > event.through || line.self || line.highlight || line.bookmarked
      if (load.kind === "around" && (load.unread || load.id > event.through || loaded.some(line => line.id === load.id && retained(line)))) {
        return { ...kept, load: { ...load }, following: false }
      }
      const anchor = loaded.find(retained)?.id
      return anchor === undefined ? kept : { ...kept, load: { kind: "around", id: anchor }, following: false }
    }
    case "olderAdded":
      if (timeline.status !== "ready" || oldestId(timeline) === null) {
        return replaceWindow(timeline, { ...timeline.load })
      }
      return { ...timeline, load: { ...timeline.load }, hasOlder: true, inflight: idle, failed: { ...timeline.failed, older: false } }
    case "gap":
      return {
        ...timeline,
        edge: { kind: "detached", floor: event.head, tail: [], behind: true },
        failed: noFlags,
        pending: timeline.pending.filter((pending) => pending.status !== "sent"),
      }
    case "revised":
      return revised(timeline, event.messages)
    case "follow":
      if (timeline.following === event.following || (timeline.load.kind === "around" && timeline.status !== "ready")) {
        return timeline
      }
      return { ...timeline, following: event.following, unseen: event.following ? nothingUnseen : timeline.unseen }
    case "jump": {
      const unread = event.marker !== undefined
      const loaded = unread ? event.marker === "visible" : contains(timeline, event.id)
      if (timeline.status === "ready" && loaded) {
        return { ...timeline, following: false, target: { row: event.id, unread } }
      }
      return { ...replaceWindow(timeline, { kind: "around", id: event.id, unread }), following: false }
    }
    case "cancelJump": {
      const { load } = timeline
      if (timeline.status !== "loading" || load.kind !== "around" || load.id !== event.id) return timeline
      const head = newestId(timeline)
      if (head === null) return timeline
      const kept: Timeline = { ...timeline, status: "ready", load: { kind: "latest" }, inflight: idle, target: null }
      const joined = attach(kept, head)
      return oldestId(joined) === oldestId(kept) ? joined : kept
    }
    case "latest":
      return showLatest(timeline)
    case "divider":
      return timeline.divider === event.at ? timeline : { ...timeline, divider: event.at }
    case "queued":
      return { ...timeline, pending: [...timeline.pending, event.pending] }
    case "sendSettled":
      return mapPending(timeline, event.tag, (pending) => ({ ...pending, status: event.status, error: event.error }))
    case "resend":
      return mapPending(timeline, event.tag, (pending) => ({ ...pending, status: "sending", error: undefined }))
    case "discard":
      return { ...timeline, pending: timeline.pending.filter((pending) => pending.tag !== event.tag) }
    default:
      return event satisfies never
  }
}

function applyPage(timeline: Timeline, fetch: Fetch, answer: Page): Timeline {
  const { slot, cursor } = fetch
  const page = slot === "window" ? answer : fittingPage(timeline, slot, answer)
  const settled = { ...timeline, inflight: { ...timeline.inflight, [slot]: false } }
  const accepted = () => timeline.pending.length === 0 ? settled : page.messages.reduce(acknowledge, settled)
  switch (slot) {
    case "window": {
      if (timeline.status !== "loading") {
        return settled
      }
      const shown: Timeline = {
        ...replaceChunks(accepted(), chunked(page.messages)),
        status: "ready",
        hasOlder: page.hasOlder,
        edge: { ...detachedEdge(timeline), behind: page.hasNewer },
        following: timeline.load.kind === "latest",
        unseen: timeline.load.kind === "latest" ? nothingUnseen : timeline.unseen,
        target: timeline.load.kind === "latest" ? { row: "latest" } : { row: timeline.load.id, unread: timeline.load.unread },
        want: noFlags,
        failed: noFlags,
      }
      return page.hasNewer ? shown : attach(shown, page.head)
    }
    case "older": {
      if (!("before" in cursor) || cursor.before !== oldestId(timeline)) {
        return settled
      }
      if (page.messages.length === 0) {
        return { ...accepted(), hasOlder: false }
      }
      return trimNewest({ ...accepted(), chunks: withPage(timeline, slot, page.messages), hasOlder: page.hasOlder })
    }
    case "newer": {
      if (timeline.edge.kind === "attached" || !("after" in cursor) || cursor.after !== (newestId(timeline) ?? 0)) {
        return settled
      }
      const grown: Timeline = {
        ...accepted(),
        chunks: withPage(timeline, slot, page.messages),
        edge: { ...timeline.edge, behind: page.hasNewer },
      }
      return trimOldest(page.hasNewer ? grown : attach(grown, page.head))
    }
    default:
      return slot satisfies never
  }
}

function applyFailure(timeline: Timeline, slot: Slot): Timeline {
  const inflight = { ...timeline.inflight, [slot]: false }
  if (slot === "window") {
    return { ...timeline, inflight, status: timeline.status === "loading" ? "failed" : timeline.status }
  }
  return { ...timeline, inflight, failed: { ...timeline.failed, [slot]: true } }
}

function applyLive(timeline: Timeline, message: Message): Timeline {
  const echoed = acknowledge(timeline, message)
  const counted =
    echoed.following || message.self || !isConversational(message.kind)
      ? echoed
      : { ...echoed, unseen: { count: echoed.unseen.count + 1, mentions: echoed.unseen.mentions + (message.highlight ? 1 : 0) } }
  const { edge } = counted
  if (edge.kind === "detached") {
    const last = edge.tail.at(-1)?.id ?? 0
    if (edge.floor === null || message.id <= edge.floor || message.id <= last) {
      return counted
    }
    return { ...counted, edge: cappedTail({ ...edge, tail: [...edge.tail, message] }) }
  }
  if (message.id <= (newestId(counted) ?? 0)) {
    return counted
  }
  const chunks = appended(counted.chunks, [message])
  if (!counted.following && windowUsed(chunks) > limits.chunks) {
    const detached = detachedEdge(counted)
    return { ...counted, edge: cappedTail({ ...detached, tail: [...detached.tail, message], behind: true }) }
  }
  return trimOldest({ ...counted, chunks })
}

function revised(timeline: Timeline, messages: readonly Message[]): Timeline {
  const fresh = new Map(messages.map((message) => [message.id, message]))
  const swap = (list: readonly Message[]): readonly Message[] => (list.some((message) => fresh.has(message.id)) ? list.map((message) => fresh.get(message.id) ?? message) : list)
  const chunks = timeline.chunks.map((chunk) => {
    const swapped = swap(chunk.messages)
    return swapped === chunk.messages ? chunk : { ...chunk, messages: swapped }
  })
  const { edge } = timeline
  const tail = edge.kind === "detached" ? swap(edge.tail) : null
  const tailChanged = edge.kind === "detached" && tail !== edge.tail
  if (!tailChanged && chunks.every((chunk, index) => chunk === timeline.chunks[index])) {
    return timeline
  }
  const next = { ...timeline, chunks, edge: edge.kind === "detached" && tail !== null ? { ...edge, tail } : edge }
  const change = unseenMentions(next) - unseenMentions(timeline)
  return change === 0 ? next : { ...next, unseen: { ...next.unseen, mentions: Math.max(0, next.unseen.mentions + change) } }
}

function unseenMentions(timeline: Timeline): number {
  const { edge, unseen } = timeline
  if (unseen.count === 0) return 0
  const lines = messagesOf(timeline)
  const newest = lines.at(-1)?.id ?? 0
  if (edge.kind === "detached") lines.push(...edge.tail.filter((message) => message.id > newest))
  return lines.filter((message) => !message.self && isConversational(message.kind)).slice(-unseen.count).filter((message) => message.highlight).length
}

function showLatest(timeline: Timeline): Timeline {
  const { edge } = timeline
  if (edge.kind === "attached") {
    if (timeline.status !== "ready") {
      return timeline
    }
    return { ...timeline, following: true, unseen: nothingUnseen, target: { row: "latest" } }
  }
  if (edge.floor !== null && edge.tail.length >= limits.instantTail) {
    return {
      ...replaceChunks(timeline, chunked(edge.tail)),
      status: "ready",
      load: { kind: "latest" },
      hasOlder: true,
      edge: { kind: "attached" },
      following: true,
      unseen: nothingUnseen,
      want: noFlags,
      inflight: idle,
      failed: noFlags,
      target: { row: "latest" },
    }
  }
  if (timeline.status === "loading" && timeline.load.kind === "latest") {
    return timeline.following ? timeline : { ...timeline, following: true }
  }
  return { ...replaceWindow(timeline, { kind: "latest" }), following: true }
}

function replaceWindow(timeline: Timeline, load: Load): Timeline {
  return {
    ...timeline,
    status: "loading",
    load,
    edge: detachedEdge(timeline),
    want: noFlags,
    inflight: idle,
    failed: noFlags,
  }
}

function attach(timeline: Timeline, head: MessageId): Timeline {
  const { edge } = timeline
  if (edge.kind === "attached" || edge.floor === null || edge.floor > head) {
    return timeline
  }
  const newest = newestId(timeline) ?? 0
  const fresh = edge.tail.filter((message) => message.id > newest)
  return trimOldest({ ...timeline, chunks: appended(timeline.chunks, fresh), edge: { kind: "attached" } })
}

function detachedEdge(timeline: Timeline): Extract<Edge, { kind: "detached" }> {
  if (timeline.edge.kind === "detached") {
    return timeline.edge
  }
  const tail = messagesOf(timeline).slice(-limits.tail)
  const first = tail[0]
  return { kind: "detached", floor: first === undefined ? (newestId(timeline) ?? 0) : first.id - 1, tail, behind: true }
}

function cappedTail(edge: Extract<Edge, { kind: "detached" }>): Edge {
  const overflow = edge.tail.length - limits.tail
  if (overflow <= 0) {
    return edge
  }
  const dropped = edge.tail[overflow - 1]
  return { ...edge, floor: dropped?.id ?? edge.floor, tail: edge.tail.slice(overflow) }
}

function replaceChunks(timeline: Timeline, chunks: readonly Chunk[]): Timeline {
  const next = { ...timeline, chunks }
  if (timeline.gifPresses.size === 0) return next
  const gifPresses = new Map([...timeline.gifPresses].filter(([id]) => contains(next, id)))
  return { ...next, gifPresses }
}

function trimOldest(timeline: Timeline): Timeline {
  let excess = windowUsed(timeline.chunks) - limits.chunks
  if (excess <= 0) {
    return timeline
  }
  const start = timeline.chunks.findIndex((chunk) => {
    excess -= windowShare(chunk)
    return excess <= 0
  })
  return { ...replaceChunks(timeline, timeline.chunks.slice(start + 1)), hasOlder: true }
}

function trimNewest(timeline: Timeline): Timeline {
  let room: number = limits.chunks
  const end = timeline.chunks.findIndex((chunk) => {
    room -= windowShare(chunk)
    return room < 0
  })
  if (end < 0) {
    return timeline
  }
  return { ...replaceChunks(timeline, timeline.chunks.slice(0, end)), edge: { ...detachedEdge(timeline), behind: true } }
}

function chunked(messages: readonly Message[]): Chunk[] {
  const chunks: Chunk[] = []
  for (let start = 0; start < messages.length; start += limits.chunk) {
    chunks.push(chunkOf(messages.slice(start, start + limits.chunk)))
  }
  return chunks
}

function appended(chunks: readonly Chunk[], fresh: readonly Message[]): readonly Chunk[] {
  if (fresh.length === 0) {
    return chunks
  }
  const last = chunks.at(-1)
  const room = last === undefined ? 0 : limits.chunk - last.messages.length
  if (last === undefined || room <= 0) {
    return [...chunks, ...chunked(fresh)]
  }
  const filled = chunkOf([...last.messages, ...fresh.slice(0, room)])
  return [...chunks.slice(0, -1), filled, ...chunked(fresh.slice(room))]
}

function chunkOf(messages: readonly Message[]): Chunk {
  return { key: `m${messages[0]?.id ?? 0}`, messages }
}

function mapPending(timeline: Timeline, tag: string, change: (pending: Pending) => Pending): Timeline {
  if (!timeline.pending.some((pending) => pending.tag === tag)) {
    return timeline
  }
  return { ...timeline, pending: timeline.pending.map((pending) => (pending.tag === tag ? change(pending) : pending)) }
}

function acknowledge(timeline: Timeline, { clientTag }: Message): Timeline {
  const pending = withoutEcho(timeline.pending, clientTag)
  return pending === timeline.pending ? timeline : { ...timeline, pending }
}

export function withoutEcho(lines: readonly Pending[], clientTag: string | undefined): readonly Pending[] {
  if (!clientTag || !lines.length) return lines
  const base = clientTag.split("#")[0]
  if (!lines.some(line => line.tag === base)) return lines
  return lines.filter(line => line.tag !== base)
}
