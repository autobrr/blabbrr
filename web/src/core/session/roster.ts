import type { Buffer, BufferId, MemberList } from "@/protocol"

import type { Api } from "../transport"
import type { Cancel } from "./session"

export type Roster = { readonly state: "none" | "loading" | "failed"; readonly data?: never } | { readonly state: "ready"; readonly data: MemberList }

const freshMs = 30_000
const intervalMs = 1_000

export function createRoster(
  read: Api["members"],
  now: () => number,
  later: (run: () => void, delayMs: number) => Cancel,
  publish: (roster: Roster) => void,
) {
  const cache = new Map<BufferId, { data: MemberList; expires: number }>()
  let room: BufferId | null = null
  let flight: Promise<MemberList> | undefined
  let abort: AbortController | undefined
  let cancel: Cancel | undefined
  let dirty = false
  let nextRefresh = 0

  function load(id: BufferId) {
    dirty = false
    abort = typeof AbortController === "undefined" ? undefined : new AbortController()
    const request = read(id, abort?.signal)
    flight = request
    function finish(data?: MemberList) {
      if (flight !== request) return
      flight = undefined
      abort = undefined
      if (dirty) {
        if (data) publish({ state: "ready", data })
        schedule()
        return
      }
      if (!data) {
        publish({ state: "failed" })
        return
      }
      cache.set(id, { data, expires: now() + freshMs })
      const oldest = cache.keys().next()
      if (cache.size > 6 && !oldest.done) cache.delete(oldest.value)
      publish({ state: "ready", data })
    }
    void request.then(finish, () => finish())
  }

  function schedule() {
    if (room === null || flight || cancel) return
    const delay = nextRefresh - now()
    if (delay > 0) {
      cancel = later(() => {
        cancel = undefined
        if (room !== null) load(room)
        nextRefresh = now() + intervalMs
      }, delay)
    } else {
      nextRefresh = now() + intervalMs
      load(room)
    }
  }

  function cancelRefresh() {
    flight = undefined
    abort?.abort()
    abort = undefined
    cancel?.()
    cancel = undefined
    nextRefresh = 0
  }

  function select(buffer: Buffer | undefined, current: Roster): Roster {
    const id = buffer?.kind === "channel" && !buffer.closed ? buffer.id : null
    if (buffer?.closed) cache.delete(buffer.id)
    if (room === id) return current
    room = id
    cancelRefresh()
    if (id === null) return { state: "none" }
    const cached = cache.get(id)
    if (cached && cached.expires > now()) return { state: "ready", data: cached.data }
    load(id)
    return { state: "loading" }
  }

  function invalidate(id?: BufferId, refresh: "scheduled" | "now" = "scheduled") {
    if (id === undefined) cache.clear()
    else cache.delete(id)
    if (room !== null && (id === undefined || room === id)) {
      if (refresh === "now") cancelRefresh()
      dirty = true
      schedule()
    }
  }

  return {
    select,
    invalidate,
    clear() {
      cache.clear()
      return select(undefined, { state: "none" })
    },
    retry() {
      if (room !== null && !flight && !cancel) {
        load(room)
        publish({ state: "loading" })
      }
    },
    resume() {
      if (room !== null && (cache.get(room)?.expires ?? 0) <= now() && !flight) invalidate(room)
    },
  }
}
