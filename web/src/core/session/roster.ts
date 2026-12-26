import type { Buffer, BufferId, Member, MemberList, MembersChanged } from "@/protocol"

import { byRankAndNick, ChannelNames, folded, type NickIndex } from "../roster"
import type { Fetch } from "../timeline"
import type { Api } from "../transport"
import type { Cancel } from "./session"

export type Roster =
  | { readonly state: "none" | "loading" | "failed"; readonly data?: never; readonly names?: NickIndex }
  | { readonly state: "ready"; readonly data: MemberList; readonly names: NickIndex }

type PendingPage = { fetch: Fetch; departed: Set<string> }
type Cached = { names: ChannelNames; data?: MemberList; moves?: Map<string, Member | undefined>; expires: number; pages?: Map<Fetch["slot"], PendingPage> }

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

  function track(entry: Cached, { added, removed, member }: MembersChanged) {
    entry.moves ??= new Map()
    if (removed) entry.moves.set(folded(removed), undefined)
    if (added) entry.moves.set(folded(added), member)
  }

  function listed(entry: Cached | undefined) {
    if (!entry?.data || !entry.moves) return entry?.data
    const { data, moves } = entry
    const arrivals = [...moves.values()].filter((member) => member !== undefined).sort(byRankAndNick)
    const members: Member[] = []
    let next = arrivals.shift()
    for (const member of data.members) {
      if (moves.has(folded(member.nick))) continue
      while (next && byRankAndNick(next, member) < 0) {
        members.push(next)
        next = arrivals.shift()
      }
      members.push(member)
    }
    entry.data = { ...data, members: next ? [...members, next, ...arrivals] : members }
    entry.moves = undefined
    return entry.data
  }

  function refresh(id: BufferId) {
    const entry = cache.get(id)
    const data = listed(entry)
    if (entry && data) publish({ state: "ready", data, names: entry.names })
    else load(id)
  }

  function schedule() {
    if (room === null || flight || cancel) return
    const delay = nextRefresh - now()
    if (delay > 0) {
      cancel = later(() => {
        cancel = undefined
        if (room !== null) refresh(room)
        nextRefresh = now() + intervalMs
      }, delay)
    } else {
      nextRefresh = now() + intervalMs
      refresh(room)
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
    const data = cached && cached.expires > now() ? listed(cached) : undefined
    if (cached && data) return { state: "ready", data, names: cached.names }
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
      const described = change.added ? change.member : change.removed
      const usable = buffer === room ? !flight : entry && entry.expires > now()
      if (entry?.data && usable && described && !own) {
        entry.names = entry.names.changed(change)
        track(entry, change)
        if (buffer === room) {
          publish({ ...current, names: entry.names })
          schedule()
        }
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
