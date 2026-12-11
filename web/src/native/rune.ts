import { createSession, rosterVersion, type Session, type SessionState } from "@/core/session"
import { messagesOf, type Timeline } from "@/core/timeline"
import { ApiError, createApi, openStream, type Api, type SignIn, type StreamFrame, type StreamPlatform } from "@/core/transport"
import type { Message, QuoteMode } from "@/protocol"
import { isCommand } from "@/core/presentation"

import type { DialogMethod } from "./calls"

declare function newTag(): string

let next = 0
const timers = new Map<number, { due: number; run: () => void }>()
const effects: unknown[] = []
const incoming: Message[] = []
let streamId = 0
const listeners = new Map<string, (event: StreamFrame) => void>()
let head = 0
const commands = new Map<number, string>()
let completed: { room: number; text: string } | undefined
let problem: string | undefined
let session: Session
let previous: SessionState | undefined
let lastTimeline: Timeline | undefined

class Query {
  private pairs: [string, string][]
  constructor(init: Record<string, string> | [string, string][]) {
    this.pairs = Array.isArray(init) ? init : Object.entries(init)
  }
  set(key: string, value: string) {
    this.pairs = this.pairs.filter(([name]) => name !== key)
    this.pairs.push([key, value])
  }
  toString() {
    return this.pairs.map(([key, value]) => encodeURIComponent(key) + "=" + encodeURIComponent(value)).join("&")
  }
}

Object.assign(globalThis, {
  URLSearchParams: Query,
  setTimeout(run: () => void, ms: number) {
    const id = ++next
    timers.set(id, { run, due: Date.now() + ms })
    return id
  },
  clearTimeout(id: number) { timers.delete(id) },
  console: { warn: () => { problem = "Couldn’t read a server event." } },
})

const stream: StreamPlatform = {
  visible: () => true,
  onShow: () => () => {},
  onNetworkChange: () => () => {},
  open(path) {
    streamId = ++next
    effects.push({ kind: "stream", id: streamId, path })
    return {
      addEventListener: (type, listener) => listeners.set(type, listener),
      close() {
        listeners.clear()
        streamId = 0
      },
    }
  },
}

type Response = { status: number; payload: unknown }
const outstanding = new Map<number, (response: Response) => void>()
const api = createApi({
  exchange: (method, path, { body }, timeoutMs) => new Promise((resolve, reject) => {
    const id = ++next
    effects.push({ kind: "http", id, method, path, body, timeoutMs })
    outstanding.set(id, (response) => {
      if (response.status === 0) reject(new ApiError("offline", "The server cannot be reached."))
      else if (response.status === -1) reject(new ApiError("timeout", "The server took too long to answer."))
      else resolve(response)
    })
  }),
})

type Input =
  | { op: "start"; login: SignIn; restore: boolean; setup: boolean; preferred: number | null }
  | { op: "tick" }
  | { op: "frame"; id: number; type: string; data: string }
  | ({ op: "response"; id: number } & Response)
  | { op: "call"; id: number; method: DialogMethod; args: unknown[] }
  | { op: "open"; room: number }
  | { op: "jump"; room: number; id: number }
  | { op: "latest" | "retry" | "dismiss" }
  | { op: "near"; older: boolean; newer: boolean }
  | { op: "read"; following: boolean; attending: boolean }
  | { op: "send"; text: string; reply: number | null; quote: QuoteMode }
  | { op: "discard" | "resend"; tag: string }

function failed(error: unknown): string {
  return error instanceof Error ? error.message : "Request failed"
}

async function call({ method, args, id }: Extract<Input, { op: "call" }>) {
  try {
    const handlers = {
      ...api,
      ...session,
      signOut: api.signOut,
      muteBuffer: (buffer, muted) => session.mute({ buffer }, muted),
      muteNetwork: (network, muted) => session.mute({ network }, muted),
      choosePreviews: (buffer, choice) => session.choosePreviews(buffer, choice || undefined),
    } satisfies { [K in DialogMethod]: (...params: Parameters<Api[K]>) => unknown }
    const data: unknown = await Reflect.apply(handlers[method], undefined, args)
    const value = method === "sojuNetworks" ? { networks: data } : method === "mentionWords" ? { words: data } : data
    effects.push({ kind: "result", id, value })
  } catch (error) {
    effects.push({ kind: "result", id, error: failed(error) })
  }
}

export function input(raw: string) {
  const event = JSON.parse(raw) as Input
  switch (event.op) {
    case "start": {
      session = createSession({
        api, newTag, preferred: event.preferred,
        openStream: (handlers) => openStream({
          ...handlers,
          onEvent(value) {
            if (value.type === "snapshot") head = Math.max(head, value.snapshot.head)
            if (value.type === "message" && value.message.id > head) {
              head = value.message.id
              incoming.push(value.message)
            }
            handlers.onEvent(value)
          },
        }, stream),
      })
      session.attend(false)
      if (event.restore) session.start()
      else {
        const login = event.setup ? session.setUp(event.login) : session.signIn(event.login)
        login.catch((error: unknown) => effects.push({ kind: "refused", error: failed(error) }))
      }
      return
    }
    case "tick":
      for (const [id, timer] of timers) {
        if (timer.due <= Date.now()) {
          timers.delete(id)
          timer.run()
        }
      }
      return
    case "frame":
      if (event.id === streamId) listeners.get(event.type)?.(event)
      return
    case "response":
      outstanding.get(event.id)?.(event)
      outstanding.delete(event.id)
      return
    case "call": return void call(event)
    case "open": { session.open(event.room); return; }
    case "jump": { session.jump(event.room, event.id); return; }
    case "dismiss": { session.dismissNotice(); return; }
    case "discard": case "latest": case "near": case "read": case "resend": case "retry": case "send": break
  }
  const state = session.getState()
  const room = state.active
  if (room === null) return
  const timeline = state.timelines.get(room)
  switch (event.op) {
    case "latest": { session.latest(room); return; }
    case "retry": { session.retry(room); return; }
    case "near":
      if (timeline?.want.older !== event.older) session.near(room, "older", event.older)
      if (timeline?.want.newer !== event.newer) session.near(room, "newer", event.newer)
      return
    case "read":
      session.attend(event.attending)
      if (timeline?.following !== event.following) session.follow(room, event.following)
      return
    case "send": {
      if (isCommand(event.text) || state.buffers.find((b) => b.id === room)?.kind === "server") {
        commands.set(room, event.text)
        void session.command(room, event.text).then(
          () => { completed = { room, text: event.text } },
          (error: unknown) => { problem = failed(error) },
        ).finally(() => commands.delete(room))
        return
      }
      const replyTo = event.reply !== null && timeline ? messagesOf(timeline).find((m) => m.id === event.reply) : undefined
      session.send(room, { text: event.text, quote: event.quote, replyTo })
      return
    }
    case "resend": { session.resend(room, event.tag); return; }
    case "discard": { session.discard(room, event.tag); return; }
  }
}

export function drain() {
  const state = session.getState()
  const { active, rosters, preferences, buffers, networks } = state
  const timeline = active === null ? undefined : state.timelines.get(active)
  const target = timeline?.target
  const changed = timeline?.chunks !== lastTimeline?.chunks || active !== previous?.active
  const due = Math.min(...Array.from(timers.values(), (timer) => timer.due))
  if (state.auth !== previous?.auth && ["unreachable", "locked", "setup"].includes(state.auth)) {
    effects.push({ kind: "refused", error: state.auth === "unreachable" ? "Couldn’t reach the server" : "Sign in again" })
  }
  const result = JSON.stringify({
    completed, running: active !== null && commands.has(active),
    effects: effects.splice(0), incoming: incoming.splice(0),
    delay: Number.isFinite(due) ? Math.max(0, Math.ceil(due - Date.now())) : null,
    notice: problem ?? state.preferencesProblem ?? (state.notice !== previous?.notice ? state.notice : undefined),
    lines: changed ? (timeline ? messagesOf(timeline) : []) : undefined,
    networks: networks !== previous?.networks ? networks : undefined,
    channels: buffers !== previous?.buffers ? buffers : undefined,
    preferences: preferences !== previous?.preferences ? preferences : undefined,
    target: target !== lastTimeline?.target && typeof target?.row === "number" ? target.row : undefined,
    view: state !== previous ? {
      active, link: state.link, synced: state.synced,
      roster: active === null ? "" : rosterVersion(rosters, active),
      divider: timeline?.divider,
      pending: timeline?.pending ?? [],
      loading: !!timeline && Object.values(timeline.inflight).some(Boolean),
      historyFailed: timeline?.status === "failed" || !!timeline?.failed.older || !!timeline?.failed.newer,
      hasNewer: timeline?.edge.kind === "detached",
      unseen: timeline?.unseen.count ?? 0,
    } : undefined,
  })
  completed = undefined
  previous = state
  lastTimeline = timeline
  problem = undefined
  return result
}
