import type { Buffer, BufferId, ChatState } from "@/protocol"

import { ApiError, type Api } from "../transport"
import type { SessionState } from "./session"

export type ChatClosing = {
  readonly stage: "choosing" | "closing" | "checking"
  readonly chosen: ReadonlyMap<BufferId, ChatState>
  readonly result: { readonly closed: number; readonly left: ReadonlyMap<BufferId, "skipped" | "failed"> } | null
}

export const closingHint = "This chat is closing. Try again in a moment."
export const choosing: ChatClosing = { stage: "choosing", chosen: new Map(), result: null }

const chatsPerRequest = 200

function stateOf(room: Buffer): ChatState {
  return {
    id: room.id, newest: room.newest, historyVersion: room.historyVersion ?? 0, readUpTo: room.readUpTo, readVersion: room.readVersion ?? 0,
    unread: room.unread, mentions: room.mentions, pinned: !!room.pinned, stateVersion: room.stateVersion ?? 0,
  }
}

function unchanged(room: Buffer, chat: ChatState) {
  const now = stateOf(room)
  return (Object.keys(now) as (keyof ChatState)[]).every((key) => now[key] === chat[key])
}

export function createClosing(
  api: Pick<Api, "closeChats">,
  state: () => SessionState,
  patch: (change: Partial<SessionState>) => void,
  requestFailure: () => (error: unknown) => boolean,
  reconnect: () => void,
  busy: (id: BufferId) => boolean,
) {
  const held = new Map<BufferId, { readonly chat: ChatState; closed: boolean }>()
  let turn = 0
  let heard: (() => void) | null = null
  let keepUnsent: ((id: BufferId) => void) | null = null
  let allowedDrafts: ReadonlySet<BufferId> = new Set()
  const chosenWhileOpen = new Set<BufferId>()
  const roomOf = (id: BufferId) => state().buffers.find((room) => room.id === id)
  const publish = (change: Partial<ChatClosing>) => patch({ closing: { ...state().closing, ...change } })

  function reconcile() {
    for (const [id, { chat, closed }] of held) {
      const room = roomOf(id)
      if (closed && (!room || (room.stateVersion ?? 0) !== chat.stateVersion)) held.delete(id)
    }
  }

  function choose(ids: readonly BufferId[], chosen: boolean) {
    const { closing, active } = state()
    if (closing.stage !== "choosing") return
    const next = new Map(closing.chosen)
    for (const id of ids) {
      const room = roomOf(id)
      if (!chosen) next.delete(id)
      else if (room?.kind === "query" && !room.closed && !next.has(id) && !busy(id)) {
        next.set(id, stateOf(room))
        if (id === active) chosenWhileOpen.add(id)
        else chosenWhileOpen.delete(id)
      }
    }
    publish({ chosen: next })
  }

  async function close(drafted: readonly BufferId[], accepted: readonly BufferId[] = []) {
    const { closing, active, support } = state()
    if (closing.stage !== "choosing" || !support["conversation-close"]) return
    allowedDrafts = new Set(accepted)
    const unconfirmed = (id: BufferId) => id === active && !chosenWhileOpen.has(id) || drafted.includes(id) && !allowedDrafts.has(id)
    let closed = 0
    const left = new Map<BufferId, "skipped" | "failed">()
    const waiting: ChatState[] = []
    const again = new Map<BufferId, ChatState>()
    for (const [id, chat] of closing.chosen) {
      const room = roomOf(id)
      if (!room || room.closed) continue
      if (unconfirmed(id) || busy(id)) left.set(id, "skipped")
      else waiting.push(chat)
    }
    const own = ++turn
    for (const chat of waiting) held.set(chat.id, { chat, closed: false })
    const settle = (chat: ChatState, outcome: "closed" | "skipped" | "failed") => {
      if (outcome === "closed") closed++
      else left.set(chat.id, outcome)
      const entry = held.get(chat.id)
      if (entry && outcome === "closed") entry.closed = true
      else held.delete(chat.id)
      if (outcome === "failed") again.set(chat.id, chat)
    }
    const keep = (id: BufferId) => {
      const at = waiting.findIndex((chat) => chat.id === id)
      if (at >= 0) waiting.splice(at, 1).forEach((chat) => settle(chat, "skipped"))
    }
    keepUnsent = keep
    publish({ stage: "closing", result: null })
    while (waiting.length) {
      for (const { id } of waiting.filter((chat) => busy(chat.id))) keep(id)
      if (!waiting.length) break
      const batch = waiting.splice(0, chatsPerRequest)
      const refused = requestFailure()
      try {
        const answers = new Map((await api.closeChats(batch)).map(({ id, outcome }) => [id, outcome]))
        if (own !== turn) return
        for (const chat of batch) {
          const outcome = answers.get(chat.id) ?? "failed"
          settle(chat, outcome === "changed" || outcome === "invalid" ? "skipped" : outcome)
        }
      } catch (error) {
        if (own !== turn || refused(error)) return
        if (!(error instanceof ApiError && error.failure === "rejected")) {
          const snapshot = new Promise<void>((resolve) => { heard = resolve })
          publish({ stage: "checking" })
          reconnect()
          await snapshot
          if (own !== turn) return
          for (const chat of batch.splice(0)) {
            const room = roomOf(chat.id)
            settle(chat, room?.closed ? "closed" : room && unchanged(room, chat) ? "failed" : "skipped")
          }
        }
        for (const chat of [...batch, ...waiting.splice(0)]) settle(chat, "failed")
      }
    }
    keepUnsent = null
    reconcile()
    publish({ stage: "choosing", chosen: again, result: { closed, left } })
  }

  return {
    choose,
    close,
    reconcile,
    holds: (id: BufferId) => held.has(id),
    opened: (id: BufferId) => keepUnsent?.(id),
    drafting: (id: BufferId) => {
      if (!allowedDrafts.has(id)) keepUnsent?.(id)
    },
    snapshot() {
      heard?.()
      heard = null
    },
    begin: () => {
      if (state().closing.stage === "choosing") patch({ closing: choosing })
    },
    reset() {
      turn++
      heard = null
      keepUnsent = null
      held.clear()
      if (state().closing !== choosing) patch({ closing: choosing })
    },
  }
}
