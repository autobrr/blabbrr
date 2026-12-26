import type { Buffer, BufferId, MemberList, MembersChanged } from "@/protocol"

import { ChannelNames, folded, type NickIndex } from "../roster"
import type { Fetch } from "../timeline"
import type { Api } from "../transport"
import type { Cancel } from "./session"

export type Roster =
  | { readonly state: "none" | "loading" | "failed"; readonly data?: never; readonly names?: NickIndex }
  | { readonly state: "ready"; readonly data: MemberList; readonly names: NickIndex }

type PendingPage = { fetch: Fetch; departed: Set<string> }
type Cached = { names: ChannelNames; data?: MemberList; expires: number; pages?: Map<Fetch["slot"], PendingPage> }

export const keptRooms = 20
const freshMs = 30_000
const intervalMs = 1_000
const maxDepartures = 128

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
    if (cache.size > keptRooms) {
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

  function invalidate(id: BufferId, refresh: "scheduled" | "now" = "scheduled") {
    const entry = cache.get(id)
    if (entry?.data) cache.set(id, { names: entry.names, expires: 0 })
    if (room === id) {
      if (refresh === "now") cancelRefresh()
      dirty = true
      schedule()
    }
  }

  function known(id: BufferId, change: MembersChanged, own: boolean) {
    const data = cache.get(id)?.data
    if (!data || own || (room === id && flight) || !(change.added || change.removed) || (change.added && !change.member)) return
    const moved = new Set([change.added, change.removed].map((nick) => nick && folded(nick)))
    const members = data.members.filter(({ nick }) => !moved.has(folded(nick)))
    return { ...data, members: change.member ? [...members, change.member] : members }
  }

  return {
    select,
    invalidate,
    forget(id: BufferId) {
      cache.delete(id)
    },
    requestPage(id: BufferId, fetch: Fetch) {
      const entry: Cached = cache.get(id) ?? { names: new ChannelNames(), expires: 0 }
      if (entry.names.complete) return
      entry.pages ??= new Map()
      entry.pages.set(fetch.slot, { fetch, departed: new Set() })
      remember(id, entry)
    },
    page(id: BufferId, fetch: Fetch, nicks: readonly string[] | undefined, current: Roster): Roster {
      const entry = cache.get(id)
      const page = entry?.pages?.get(fetch.slot)
      if (!entry || page?.fetch !== fetch) return current
      entry.pages?.delete(fetch.slot)
      if (!nicks?.length) return current
      const names = entry.names.withPage(nicks, page.departed)
      entry.names = names
      return room === id && current.state !== "ready" ? { ...current, names } : current
    },
    changed(change: MembersChanged, current: Roster, own: boolean) {
      const { buffer } = change
      const entry = cache.get(buffer)
      const data = known(buffer, change, own)
      if (entry && data) {
        const names = entry.names.changed(change)
        remember(buffer, { ...entry, data, names })
        if (buffer === room) publish({ state: "ready", data, names })
        return
      }
      if (change.added || change.removed) {
        const names = (entry?.names ?? new ChannelNames()).changed(change)
        if (entry?.pages && change.removed) {
          for (const [slot, page] of entry.pages) {
            page.departed.add(change.removed)
            if (page.departed.size > maxDepartures) entry.pages.delete(slot)
          }
        }
        remember(buffer, { names, expires: 0, pages: entry?.pages })
        if (buffer === room) {
          if (flight) duringRead.push(change)
          publish({ ...current, names })
        }
      }
      invalidate(buffer)
    },
    clear(buffer?: Buffer) {
      cache.clear()
      room = null
      cancelRefresh()
      return select(buffer, { state: "none" })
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
