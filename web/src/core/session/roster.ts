import type { Buffer, BufferId, MemberList, MembersChanged } from "@/protocol"

import { ChannelNames, type NickIndex } from "../roster"
import type { Api } from "../transport"
import type { Cancel } from "./session"

export type Roster =
  | { readonly state: "none" | "loading" | "failed"; readonly data?: never; readonly names?: NickIndex }
  | { readonly state: "ready"; readonly data: MemberList; readonly names: NickIndex }

type Cached = { names: ChannelNames; data?: MemberList; expires: number }

const freshMs = 30_000
const intervalMs = 1_000

export function createRoster(
  read: Api["members"],
  now: () => number,
  later: (run: () => void, delayMs: number) => Cancel,
  publish: (roster: Roster) => void,
) {
  const cache = new Map<BufferId, Cached>()
  let room: BufferId | null = null
  let flight: Promise<MemberList> | undefined
  let abort: AbortController | undefined
  let cancel: Cancel | undefined
  const duringRead: MembersChanged[] = []
  let dirty = false
  let nextRefresh = 0

  function remember(id: BufferId, entry: Cached) {
    cache.set(id, entry)
    if (cache.size > 6) {
      for (const oldest of cache.keys()) {
        if (oldest !== room) {
          cache.delete(oldest)
          break
        }
      }
    }
  }

  function load(id: BufferId) {
    dirty = false
    duringRead.length = 0
    abort = typeof AbortController === "undefined" ? undefined : new AbortController()
    const request = read(id, abort?.signal)
    flight = request
    function finish(data?: MemberList) {
      if (flight !== request) return
      flight = undefined
      abort = undefined
      if (!data) {
        if (dirty) {
          schedule()
          return
        }
        if (cache.get(id)?.names.complete) cache.delete(id)
        publish({ state: "failed", names: cache.get(id)?.names })
        return
      }
      const names = ChannelNames.listed(data.members, duringRead)
      remember(id, dirty ? { names, expires: 0 } : { data, names, expires: now() + freshMs })
      publish({ state: "ready", data, names })
      if (dirty) schedule()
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
    duringRead.length = 0
    abort?.abort()
    abort = undefined
    cancel?.()
    cancel = undefined
    nextRefresh = 0
  }

  function select(buffer: Buffer | undefined, current: Roster): Roster {
    const id = buffer?.kind === "channel" && !buffer.closed ? buffer.id : null
    if (room === id) return current
    room = id
    cancelRefresh()
    if (id === null) return { state: "none" }
    const cached = cache.get(id)
    if (cached?.data && cached.expires > now()) return { state: "ready", data: cached.data, names: cached.names }
    load(id)
    return { state: "loading", names: cached?.names }
  }

  function invalidate(id?: BufferId, refresh: "scheduled" | "now" = "scheduled") {
    for (const [key, entry] of cache) {
      if (entry.data && (id === undefined || id === key)) cache.set(key, { names: entry.names, expires: 0 })
    }
    if (room !== null && (id === undefined || room === id)) {
      if (refresh === "now") cancelRefresh()
      dirty = true
      schedule()
    }
  }

  return {
    select,
    invalidate,
    preload(id: BufferId) {
      if (!cache.has(id)) remember(id, { names: new ChannelNames(), expires: 0 })
    },
    forget(id: BufferId) {
      cache.delete(id)
    },
    page(id: BufferId, nicks: readonly string[], current: Roster): Roster {
      if (!nicks.length) return current
      const previous = cache.get(id)?.names
      const names = (previous ?? new ChannelNames()).withPage(nicks)
      if (previous === names) return current
      remember(id, { names, expires: 0 })
      return room === id && current.state !== "ready" ? { ...current, names } : current
    },
    changed(change: MembersChanged, current: Roster) {
      const { buffer } = change
      const entry = cache.get(buffer)
      if ((change.added || change.removed) && (entry || buffer === room)) {
        const names = (entry?.names ?? new ChannelNames()).changed(change)
        remember(buffer, { names, expires: 0 })
        if (buffer === room) {
          if (flight) duringRead.push(change)
          publish({ ...current, names })
        }
      }
      invalidate(buffer)
    },
    clear() {
      cache.clear()
      return select(undefined, { state: "none" })
    },
    retry() {
      if (room !== null && !flight && !cancel) {
        load(room)
        publish({ state: "loading", names: cache.get(room)?.names })
      }
    },
    resume() {
      if (room !== null && (cache.get(room)?.expires ?? 0) <= now() && !flight) invalidate(room)
    },
  }
}
