import { describe, expect, it } from "vitest"

import type { Message, Page } from "@/protocol"

import { createTimeline, due, limits, messagesOf, newestId, pageLimit, reduce, type Cursor, type Fetch, type Timeline, type TimelineEvent } from "./model"

function message(id: number, extra: Partial<Message> = {}): Message {
  return { id, buffer: 1, ts: id * 1000, kind: "message", nick: "zeph", text: `line ${id}`, self: false, highlight: false, ...extra }
}

function pageFor(log: readonly Message[], cursor: Cursor, head: number, limit: number = limits.page): Page {
  const take = (messages: Message[]): Page => {
    const first = messages[0]
    const last = messages.at(-1)
    if (first === undefined || last === undefined) {
      return { messages: [], hasOlder: false, hasNewer: false, head }
    }
    return {
      messages,
      hasOlder: log.some((entry) => entry.id < first.id),
      hasNewer: log.some((entry) => entry.id > last.id),
      head,
    }
  }
  const older = (before: number, limit: number) => log.filter((entry) => entry.id < before).slice(-limit)
  const newer = (after: number, limit: number) => log.filter((entry) => entry.id > after).slice(0, limit)
  if ("latest" in cursor) {
    return take(older(Number.MAX_SAFE_INTEGER, limits.page))
  }
  if ("before" in cursor) {
    return take(older(cursor.before, limit))
  }
  if ("after" in cursor) {
    return take(newer(cursor.after, limit))
  }
  const half = limits.page / 2
  return take([...older(cursor.around + 1, half), ...newer(cursor.around, half)])
}

function run(timeline: Timeline, ...events: TimelineEvent[]): Timeline {
  return events.reduce(reduce, timeline)
}

function settle(timeline: Timeline, log: readonly Message[], head: number): Timeline {
  let current = timeline
  for (let round = 0; round < 200; round++) {
    const fetches = due(current)
    if (fetches.length === 0) {
      return current
    }
    for (const fetch of fetches) {
      current = run(current, { type: "requested", slot: fetch.slot }, { type: "page", fetch, page: pageFor(log, fetch.cursor, head, pageLimit(current, fetch)) })
    }
  }
  throw new Error("the timeline kept asking for pages")
}

function history(count: number, step = 1): Message[] {
  return Array.from({ length: count }, (_, index) => message((index + 1) * step))
}

function ids(timeline: Timeline): number[] {
  return messagesOf(timeline).map((entry) => entry.id)
}

function opened(log: readonly Message[], head: number): Timeline {
  return settle(createTimeline(head, null), log, head)
}

describe("timeline window", () => {
  it("keeps live lines and releases a cancelled jump without accepting its late page or failure", () => {
    const log = history(400)
    const loading = reduce(opened(log, 400), { type: "jump", id: 10 })
    const fetch = due(loading)[0]!
    const waiting = run(loading, { type: "requested", slot: "window" }, { type: "live", message: message(401) })
    expect(reduce(waiting, { type: "cancelJump", id: 9 })).toBe(waiting)
    const kept = reduce(waiting, { type: "cancelJump", id: 10 })
    expect(kept).toMatchObject({ status: "ready", edge: { kind: "attached" }, target: null })
    expect(ids(kept)).toEqual([...log.slice(-100).map(line => line.id), 401])
    expect(due(kept, "older")[0]?.cursor).toEqual({ before: 301 })
    expect(reduce(kept, { type: "page", fetch, page: pageFor(log, fetch.cursor, 400) })).toBe(kept)
    expect(reduce(kept, { type: "pageFailed", fetch })).toBe(kept)
  })

  it("keeps the first loaded line when a live message would displace it during cancellation", () => {
    const log = history(limits.chunks * limits.chunk + 200)
    const latest = run(opened(log, log.length), { type: "near", edge: "older", near: true })
    const full = settle(latest, log, log.length)
    const incoming = message(log.length + 1)
    const kept = run(full, { type: "jump", id: 10 }, { type: "live", message: incoming }, { type: "cancelJump", id: 10 })
    expect(ids(kept)[0]).toBe(201)
    expect(kept.chunks).toBe(full.chunks)
    expect(due(kept, "newer")[0]?.cursor).toEqual({ after: log.length })
    expect(newestId(reduce(kept, { type: "latest" }))).toBe(incoming.id)
  })

  it("resumes detached history without joining a gap when an unread jump is interrupted", () => {
    const log = history(600)
    const past = settle(reduce(opened(log, 600), { type: "jump", id: 100 }), log, 600)
    const same = run(past, { type: "jump", id: 250, marker: "missing" }, { type: "cancelJump", id: 250 })
    expect(ids(same)).toEqual(ids(past))
    expect(due(same, "newer")[0]?.cursor).toEqual({ after: 150 })
    expect(reduce(past, { type: "cancelJump", id: 100 })).toBe(past)
    const empty = reduce(createTimeline(600, null), { type: "jump", id: 250 })
    expect(reduce(empty, { type: "cancelJump", id: 250 })).toBe(empty)
  })

  it("reopens around a surviving line or the latest page when the jump target expires", () => {
    const log = history(300)
    const jumped = settle(reduce(opened(log, 300), { type: "jump", id: 50 }), log, 300)
    expect(jumped.target?.row).toBe(50)
    const retained = reduce(jumped, { type: "expired", head: 300, through: 50 })
    expect(due(retained)[0]?.cursor).toEqual({ around: 51 })
    expect(settle(retained, log.slice(50), 300).target?.row).toBe(51)
    const empty = reduce(jumped, { type: "expired", head: 300, through: 100 })
    expect(due(empty)[0]?.cursor).toEqual({ latest: true })
  })

  it("keeps a protected jump target even when nearby lines expire", () => {
    const log = history(300)
    log[24] = message(25, { self: true })
    log[49] = message(50, { bookmarked: true })
    const jumped = settle(reduce(opened(log, 300), { type: "jump", id: 50 }), log, 300)
    const refreshed = reduce(jumped, { type: "expired", head: 300, through: 100 })
    expect(due(refreshed)[0]?.cursor).toEqual({ around: 50 })
  })

  it("keeps an unread jump through expiry without accepting its stale page", () => {
    const log = history(300)
    const jumped = run(opened(log, 300), { type: "divider", at: 50 }, { type: "jump", id: 50, marker: "missing" })
    const [stale] = due(jumped)
    const refreshed = run(jumped, { type: "requested", slot: "window" }, { type: "expired", head: 300, through: 50 })
    expect(reduce(refreshed, { type: "page", fetch: stale!, page: pageFor(log, stale!.cursor, 300) })).toBe(refreshed)
    expect(settle(refreshed, log.slice(50), 300).target).toEqual({ row: 50, unread: true })
  })

  it("opens on the newest page and follows live messages", () => {
    const log = history(300)
    let timeline = opened(log, 300)
    expect(timeline.edge.kind).toBe("attached")
    expect(ids(timeline)).toEqual(log.slice(-limits.page).map((entry) => entry.id))
    timeline = run(timeline, { type: "live", message: message(301) })
    expect(newestId(timeline)).toBe(301)
    expect(timeline.target).toEqual({ row: "latest" })
  })

  it("opens an empty buffer as an attached empty window and takes its first message", () => {
    let timeline = opened([], 40)
    expect(timeline.status).toBe("ready")
    expect(timeline.edge.kind).toBe("attached")
    expect(ids(timeline)).toEqual([])
    expect(due(timeline)).toEqual([])
    timeline = run(timeline, { type: "live", message: message(41) })
    expect(ids(timeline)).toEqual([41])
  })

  it("keeps a live message that arrives while the first page is in flight", () => {
    const log = history(120)
    let timeline = createTimeline(120, null)
    const [fetch] = due(timeline)
    timeline = run(timeline, { type: "requested", slot: "window" }, { type: "live", message: message(121) })
    timeline = run(timeline, { type: "page", fetch: fetch!, page: pageFor(log, fetch!.cursor, 120) })
    expect(timeline.edge.kind).toBe("attached")
    expect(newestId(timeline)).toBe(121)
  })

  it("does not show a live message twice when the page already holds it", () => {
    const log = [...history(120), message(121)]
    let timeline = createTimeline(120, null)
    const [fetch] = due(timeline)
    timeline = run(timeline, { type: "requested", slot: "window" }, { type: "live", message: message(121) })
    timeline = run(timeline, { type: "page", fetch: fetch!, page: pageFor(log, fetch!.cursor, 121) })
    expect(ids(timeline).filter((id) => id === 121)).toEqual([121])
    timeline = run(timeline, { type: "live", message: message(121) })
    expect(ids(timeline).filter((id) => id === 121)).toEqual([121])
  })

  it("stays detached when the stream restarted after the page was read", () => {
    const log = history(120)
    let timeline = createTimeline(100, null)
    const [fetch] = due(timeline)
    timeline = run(timeline, { type: "requested", slot: "window" }, { type: "gap", head: 130 })
    timeline = run(timeline, { type: "page", fetch: fetch!, page: pageFor(log, fetch!.cursor, 120) })
    expect(timeline.edge.kind).toBe("detached")
    const caughtUp = settle(timeline, [...log, message(125), message(130)], 130)
    expect(caughtUp.edge.kind).toBe("attached")
    expect(newestId(caughtUp)).toBe(130)
  })

  it("drops a page that answers an older question", () => {
    const log = history(400)
    let timeline = opened(log, 400)
    timeline = run(timeline, { type: "near", edge: "older", near: true })
    const [stale] = due(timeline)
    timeline = run(timeline, { type: "requested", slot: "older" }, { type: "jump", id: 20 })
    const before = timeline
    timeline = run(timeline, { type: "page", fetch: stale!, page: pageFor(log, stale!.cursor, 400) })
    expect(timeline).toBe(before)
    timeline = settle(timeline, log, 400)
    expect(ids(timeline)).toContain(20)
    expect(timeline.target?.row).toBe(20)
    expect(timeline.following).toBe(false)
  })

  it("drops an older page whose edge moved while it was in flight", () => {
    const size = limits.chunk * limits.chunks
    const log = history(size + 200)
    let timeline = createTimeline(log.length, null)
    timeline = run(timeline, { type: "requested", slot: "window" }, {
      type: "page",
      fetch: { slot: "window", load: timeline.load, cursor: { latest: true } },
      page: { messages: log.slice(-size), hasOlder: true, hasNewer: false, head: log.length },
    })
    timeline = run(timeline, { type: "follow", following: false }, { type: "near", edge: "older", near: true })
    const [older] = due(timeline)
    expect(older?.cursor).toEqual({ before: 201 })
    timeline = run(timeline, { type: "requested", slot: "older" }, { type: "follow", following: true }, { type: "live", message: message(log.length + 1) })
    const shown = ids(timeline)
    expect(shown[0]).toBe(201 + limits.chunk)
    timeline = run(timeline, { type: "page", fetch: older!, page: pageFor(log, older!.cursor, log.length) })
    expect(ids(timeline)).toEqual(shown)
    expect(timeline.inflight.older).toBe(false)
  })

  it("settles when a full window is wanted at both ends", () => {
    const log = history(limits.chunk * limits.chunks * 3)
    let timeline = run(opened(log, log.length), { type: "near", edge: "older", near: true })
    timeline = settle(timeline, log, log.length)
    expect(timeline.edge.kind).toBe("attached")
    expect(newestId(timeline)).toBe(log.length)
    timeline = run(timeline, { type: "follow", following: false }, { type: "near", edge: "newer", near: true })
    timeline = settle(timeline, log, log.length)
    expect(timeline.chunks.length).toBeLessThanOrEqual(limits.chunks)
    expect(newestId(timeline)).toBe(log.length)
  })

  it("bounds the window while paging back and keeps a live tail for the way home", () => {
    const log = history(5000)
    let timeline = opened(log, 5000)
    timeline = run(timeline, { type: "follow", following: false })
    for (let pageIndex = 0; pageIndex < 30; pageIndex++) {
      timeline = settle(run(timeline, { type: "near", edge: "older", near: true }), log, 5000)
      expect(timeline.chunks.length).toBeLessThanOrEqual(limits.chunks)
    }
    expect(timeline.edge.kind).toBe("detached")
    timeline = run(timeline, { type: "near", edge: "older", near: false }, { type: "live", message: message(5001, { highlight: true }) })
    expect(timeline.unseen).toEqual({ count: 1, mentions: 1 })
    expect(ids(timeline)).not.toContain(5001)
    const load = timeline.load
    timeline = run(timeline, { type: "latest" })
    expect(timeline.load).not.toBe(load)
    expect(timeline.status).toBe("ready")
    expect(newestId(timeline)).toBe(5001)
    expect(timeline.unseen).toEqual({ count: 0, mentions: 0 })
    expect(due(timeline)).toEqual([])
  })

  it("reaches the talk behind a netsplit while it stays at the latest line", () => {
    const log = history(3000).map((line) => (line.id > 1000 ? { ...line, kind: line.id > 2000 ? "join" as const : "quit" as const } : line))
    let timeline = run(opened(log, log.length), { type: "near", edge: "older", near: true })
    let requests = 0
    while (!messagesOf(timeline).some((line) => line.kind === "message")) {
      const [older] = due(timeline)
      expect(older?.slot).toBe("older")
      timeline = run(timeline, { type: "requested", slot: "older" }, {
        type: "page", fetch: older!, page: pageFor(log, older!.cursor, log.length, pageLimit(timeline, older!)),
      })
      requests++
    }
    expect(requests).toBeLessThanOrEqual(6)
    expect(timeline.edge.kind).toBe("attached")
    expect(newestId(timeline)).toBe(log.length)
  })

  it("stays at the latest line when much talk precedes a few joins", () => {
    const log = history(1100).map((line) => (line.id > 400 && (line.id <= 500 || line.id % 50 >= 8) ? { ...line, kind: "join" as const } : line))
    let timeline = run(opened(log, log.length), { type: "near", edge: "older", near: true })
    for (let [older] = due(timeline); older !== undefined; [older] = due(timeline)) {
      timeline = run(timeline, { type: "requested", slot: "older" }, {
        type: "page", fetch: older, page: pageFor(log, older.cursor, log.length, pageLimit(timeline, older)),
      })
      expect(newestId(timeline)).toBe(log.length)
    }
    expect(messagesOf(timeline)[0]?.id).toBeLessThanOrEqual(401)
  })

  it("keeps no more talk than before behind many joins and drops the oldest first", () => {
    const joins = history(40_000).map((line) => ({ ...line, kind: "join" as const }))
    let timeline = settle(run(opened(joins, joins.length), { type: "near", edge: "older", near: true }), joins, joins.length)
    expect(messagesOf(timeline).length).toBeLessThanOrEqual(limits.chunk * limits.chunks * 8)
    for (let id = 40_001; id <= 42_000; id++) timeline = run(timeline, { type: "live", message: message(id) })
    const kept = messagesOf(timeline)
    expect(kept.at(-1)?.id).toBe(42_000)
    expect(kept.every((line) => line.kind === "message")).toBe(true)
    expect(kept.length).toBeLessThanOrEqual(limits.chunk * limits.chunks)
  })

  it("keeps the line being read when talk fills up a chunk of joins", () => {
    const size = limits.chunk * limits.chunks
    const log = history(size).map((line) => (line.id > size - 43 ? { ...line, kind: "join" as const } : line))
    let timeline = settle(run(opened(log, size), { type: "near", edge: "older", near: true }), log, size)
    timeline = run(timeline, { type: "near", edge: "older", near: false }, { type: "follow", following: false })
    const oldest = messagesOf(timeline)[0]?.id
    for (let id = size + 1; id <= size + 60; id++) timeline = run(timeline, { type: "live", message: message(id) })
    expect(oldest).toBe(1)
    expect(messagesOf(timeline)[0]?.id).toBe(1)
    expect(timeline.edge.kind).toBe("detached")
  })

  const reading = (log: readonly Message[], id: number) => {
    const load = { kind: "around", id } as const
    const start = { ...createTimeline(log.length, null), load, following: false }
    return run(start, { type: "requested", slot: "window" }, { type: "page", fetch: { slot: "window", load, cursor: { around: id } }, page: pageFor(log, { around: id }, log.length) })
  }
  const turn = (timeline: Timeline, log: readonly Message[], direction?: "older" | "newer") => {
    const fetch = due(timeline, direction)[0]!
    return run(timeline, { type: "requested", slot: fetch.slot }, { type: "page", fetch, page: pageFor(log, fetch.cursor, log.length, pageLimit(timeline, fetch)) })
  }
  const joinsWhere = (size: number, quiet: (id: number) => boolean) => history(size).map((line) => (quiet(line.id) ? { ...line, kind: "join" as const } : line))

  it.each([
    ["long", (id: number) => id <= 30 || id > 455 || (id > 350 && id <= 354) || (id > 50 && id <= 350 && id % 50 >= 10 && id % 50 <= 45 && id % 5 === 0)],
    ["regular", (id: number) => id <= 50 || [60, 65, 70, 75].includes(id) || (id >= 105 && id <= 140 && id % 5 === 0) || (id > 455 && (id <= 850 || (id > 855 && id <= 950) || id > 955))],
  ] as const)("keeps the line being read when a %s page of talk fills up the last joins", (_, talk) => {
    const log = joinsWhere(3000, (id) => !talk(id))
    let timeline = run(reading(log, 5), { type: "near", edge: "older", near: true }, { type: "near", edge: "newer", near: true })
    for (let i = 0; due(timeline).length > 0; i++) {
      expect(i).toBeLessThan(40)
      timeline = turn(timeline, log)
      expect(messagesOf(timeline)[0]?.id).toBe(1)
    }
    const ids = messagesOf(timeline).map((line) => line.id)
    expect(ids).toEqual(ids.map((_, i) => i + 1))
    expect(timeline.edge).toMatchObject({ kind: "detached", behind: true })
  })

  it("leaves room for the page asked for before the reader stops following", () => {
    const log = joinsWhere(3000, (id) => id > 30 && id <= 455 && (id > 350 || id % 5 !== 0))
    let timeline = run(reading(log, 5), { type: "follow", following: true })
    while (messagesOf(timeline).length <= 455) timeline = turn(timeline, log)
    timeline = turn(timeline, log)
    expect(messagesOf(timeline)[0]?.id).toBe(1)
  })

  it.each(["older", "newer"] as const)("pages %s from a full window without dropping more than a regular page would", (direction) => {
    const size = 6000
    const ordered = (id: number) => (direction === "newer" ? id : size + 1 - id)
    const log = joinsWhere(size, (id) => ordered(id) > 500 && ordered(id) <= 3500)
    let timeline = reading(log, direction === "newer" ? 5 : size - 5)
    let steps = 0
    while (!messagesOf(timeline).some((line) => ordered(line.id) > 3500)) {
      const before = messagesOf(timeline)
      timeline = turn(timeline, log, direction)
      const kept = new Set(messagesOf(timeline).map((line) => line.id))
      expect(before.filter((line) => line.kind === "message" && !kept.has(line.id)).length).toBeLessThanOrEqual(150)
      expect(++steps).toBeLessThanOrEqual(22)
    }
    const ids = messagesOf(timeline).map((line) => line.id)
    expect(ids).toEqual(ids.map((_, i) => ids[0]! + i))
  })

  it("stops growing when the reader is scrolled up and the room is busy", () => {
    const log = history(limits.chunk * limits.chunks)
    let timeline = createTimeline(log.length, null)
    timeline = run(timeline, { type: "requested", slot: "window" }, {
      type: "page",
      fetch: { slot: "window", load: timeline.load, cursor: { latest: true } },
      page: { messages: log, hasOlder: false, hasNewer: false, head: log.length },
    })
    timeline = run(timeline, { type: "follow", following: false })
    const shown = ids(timeline)
    for (let id = log.length + 1; id <= log.length + 500; id++) {
      timeline = run(timeline, { type: "live", message: message(id) })
    }
    expect(ids(timeline)).toEqual(shown)
    expect(timeline.unseen.count).toBe(500)
    if (timeline.edge.kind !== "detached") {
      throw new Error("expected a detached window")
    }
    expect(timeline.edge.tail.length).toBe(limits.tail)
    expect(timeline.edge.floor).toBe(log.length + 500 - limits.tail)
  })

  it("does not poll for newer pages without a live stream to attach to", () => {
    const log = history(150)
    const timeline = settle(createTimeline(null, null), log, 150)
    expect(timeline.status).toBe("ready")
    expect(timeline.edge.kind).toBe("detached")
    expect(due(run(timeline, { type: "near", edge: "newer", near: true }))).toEqual([])
    const live = settle(run(timeline, { type: "gap", head: 150 }), log, 150)
    expect(live.edge.kind).toBe("attached")
  })

  it("stops asking after a failed page until someone retries", () => {
    const log = history(400)
    let timeline = run(opened(log, 400), { type: "near", edge: "older", near: true })
    const [fetch] = due(timeline)
    timeline = run(timeline, { type: "requested", slot: "older" }, { type: "pageFailed", fetch: fetch! })
    expect(timeline.failed.older).toBe(true)
    expect(due(timeline)).toEqual([])
    expect(due(run(timeline, { type: "retry" })).map((entry) => entry.slot)).toEqual(["older"])
  })

  it.each(["older", "newer"] as const)("matches the pending tag on an accepted %s history page", (edge) => {
    const log = history(400)
    const id = edge === "older" ? 149 : 251
    log[id - 1] = message(id, { self: true, clientTag: "tag-a#2" })
    const middle = settle(run(opened(log, 400), { type: "jump", id: 200 }), log, 400)
    const pending = { tag: "tag-a", text: "hello", ts: 1, status: "waiting", quote: "auto" } as const
    const loading = run(middle, { type: "queued", pending }, { type: "near", edge, near: true })
    expect(ids(loading)).not.toContain(id)
    const found = settle(loading, log, 400)
    expect(ids(found)).toContain(id)
    expect(found.pending).toEqual([])
  })

  it("replaces an optimistic line with its echo and forgets confirmed lines after a gap", () => {
    let timeline = opened(history(10), 10)
    const pending = { tag: "tag-a", text: "hello", ts: 1, status: "sending", quote: "auto" } as const
    timeline = run(timeline, { type: "queued", pending }, { type: "queued", pending: { ...pending, tag: "tag-b" } })
    timeline = run(timeline, { type: "live", message: message(11, { self: true, clientTag: "tag-a#2" }) })
    expect(timeline.pending.map((entry) => entry.tag)).toEqual(["tag-b"])
    timeline = run(timeline, { type: "sendSettled", tag: "tag-b", status: "sent" }, { type: "gap", head: 12 })
    expect(timeline.pending).toEqual([])
  })
})

function generator(seed: number): () => number {
  let state = seed >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state)
    mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed
    return ((mixed ^ (mixed >>> 14)) >>> 0) / 4294967296
  }
}

type Flight = { fetch: Fetch; log: Message[]; head: number }

describe("timeline window under random interleaving", () => {
  it.each(Array.from({ length: 40 }, (_, index) => index + 1))("never shows a gap, a duplicate or an unbounded window (seed %i)", (seed) => {
    const random = generator(seed)
    const pick = (bound: number) => Math.floor(random() * bound)
    const log: Message[] = []
    let head = 0
    let covered: number | null = null
    let lastLive = 0
    const commit = (count: number) => {
      for (let index = 0; index < count; index++) {
        head += 1 + pick(3)
        log.push(message(head, { self: pick(9) === 0, highlight: pick(11) === 0 }))
      }
    }
    commit(200 + pick(1500))
    let delivered = log.length

    let timeline = createTimeline(covered, null)
    let flights: Flight[] = []

    const check = () => {
      const shown = ids(timeline)
      const first = shown[0]
      if (first !== undefined) {
        const start = log.findIndex((entry) => entry.id === first)
        expect(start).toBeGreaterThanOrEqual(0)
        expect(shown).toEqual(log.slice(start, start + shown.length).map((entry) => entry.id))
      }
      expect(timeline.chunks.length).toBeLessThanOrEqual(limits.chunks)
      expect(new Set(timeline.chunks.map((chunk) => chunk.key)).size).toBe(timeline.chunks.length)
      expect(timeline.chunks.every((chunk) => chunk.messages.length > 0 && chunk.messages.length <= limits.chunk)).toBe(true)
      const newest = newestId(timeline) ?? 0
      if (timeline.edge.kind === "attached") {
        expect(newest).toBeGreaterThanOrEqual(lastLive)
        return
      }
      const { floor, tail } = timeline.edge
      if (floor === null) {
        expect(tail).toEqual([])
        return
      }
      const lastTail = tail.at(-1)?.id ?? floor
      expect(tail.map((entry) => entry.id)).toEqual(log.filter((entry) => entry.id > floor && entry.id <= lastTail).map((entry) => entry.id))
      expect(tail.length).toBeLessThanOrEqual(limits.tail)
      if (lastLive > floor) {
        expect(lastTail).toBeGreaterThanOrEqual(lastLive)
      }
    }

    const issue = () => {
      for (const fetch of due(timeline)) {
        timeline = reduce(timeline, { type: "requested", slot: fetch.slot })
        flights.push({ fetch, log: [...log], head })
      }
    }

    for (let step = 0; step < 600; step++) {
      const roll = pick(100)
      if (roll < 22) {
        commit(1 + pick(4))
      } else if (roll < 50) {
        if (covered !== null && delivered < log.length) {
          const next = log[delivered]
          delivered++
          if (next !== undefined && next.id > covered) {
            lastLive = next.id
            timeline = reduce(timeline, { type: "live", message: next })
          }
        }
      } else if (roll < 72) {
        const index = pick(flights.length)
        const flight = flights[index]
        if (flight !== undefined) {
          flights = flights.filter((_, position) => position !== index)
          const event: TimelineEvent = pick(12) === 0
            ? { type: "pageFailed", fetch: flight.fetch }
            : { type: "page", fetch: flight.fetch, page: pageFor(flight.log, flight.fetch.cursor, flight.head) }
          timeline = reduce(timeline, event)
        }
      } else if (roll < 76) {
        covered = head
        delivered = log.length
        timeline = reduce(timeline, { type: "gap", head })
      } else if (roll < 82) {
        timeline = reduce(timeline, { type: "follow", following: pick(2) === 0 })
      } else if (roll < 90) {
        timeline = reduce(timeline, { type: "near", edge: pick(2) === 0 ? "older" : "newer", near: pick(3) !== 0 })
      } else if (roll < 94) {
        const target = log[pick(log.length)]
        if (target !== undefined) {
          timeline = reduce(timeline, { type: "jump", id: target.id })
        }
      } else if (roll < 97) {
        timeline = reduce(timeline, { type: "latest" })
      } else {
        timeline = reduce(timeline, { type: "retry" })
      }
      issue()
      check()
    }

    for (const flight of flights) {
      timeline = reduce(timeline, { type: "page", fetch: flight.fetch, page: pageFor(flight.log, flight.fetch.cursor, flight.head) })
      check()
    }
    timeline = run(timeline, { type: "gap", head }, { type: "retry" }, { type: "near", edge: "older", near: false }, { type: "latest" })
    timeline = settle(timeline, log, head)
    expect(timeline.status).toBe("ready")
    expect(timeline.edge.kind).toBe("attached")
    expect(newestId(timeline)).toBe(log.at(-1)?.id)
    check()
  })
})

it("keeps GIF presses on the loaded message and link until the message leaves history", () => {
  const log = history(1200)
  const pressed = run(opened(log, 1200),
    { type: "gif", id: 1200, link: "a", press: "pause" },
    { type: "gif", id: 1200, link: "b", press: "play" },
    { type: "gif", id: 1199, link: "a", press: "play" },
    { type: "revised", messages: [message(1200, { bookmarked: true })] },
  )
  expect(pressed.gifPresses.get(1200)).toEqual(new Map([["a", "pause"], ["b", "play"]]))
  expect(pressed.gifPresses.get(1199)?.get("a")).toBe("play")
  const earlier = settle(reduce(pressed, { type: "jump", id: 5 }), log, 1200)
  expect(earlier.gifPresses.size).toBe(0)
  const returned = settle(reduce(earlier, { type: "latest" }), log, 1200)
  expect(returned.gifPresses.size).toBe(0)
  expect(reduce(returned, { type: "gif", id: 5, link: "a", press: "play" })).toBe(returned)
})

describe("older messages that arrive below the oldest", () => {
  const added = { type: "olderAdded" } as const

  it("finds them again after the start was reached or an earlier page failed", () => {
    const start = settle(createTimeline(null, null), history(3), 3)
    expect(start.hasOlder).toBe(false)
    const grown = reduce({ ...start, failed: { older: true, newer: false } }, added)
    expect(grown).toMatchObject({ status: "ready", hasOlder: true, failed: { older: false } })
    expect(messagesOf(grown)).toEqual(messagesOf(start))
  })

  it("ignores a page that was read before they arrived", () => {
    const log = history(limits.page + 5)
    const near = reduce(settle(createTimeline(null, null), log, log.length), { type: "near", edge: "older", near: true })
    const [stale] = due(near)
    const grown = run(near, { type: "requested", slot: "older" }, added, { type: "page", fetch: stale!, page: { messages: [], hasOlder: false, hasNewer: true, head: log.length } })
    expect(grown.hasOlder).toBe(true)
    expect(messagesOf(settle(grown, log, log.length))).toHaveLength(log.length)
  })

  it.each(["empty", "loading"])("loads a room again that is %s", (state) => {
    const loading = createTimeline(7, null)
    const [stale] = due(loading)
    const asked = reduce(loading, { type: "requested", slot: "window" })
    const nothing = { messages: [], hasOlder: false, hasNewer: false, head: 7 }
    const before = state === "loading" ? asked : reduce(asked, { type: "page", fetch: stale!, page: nothing })
    const grown = run(before, added, { type: "page", fetch: stale!, page: nothing }, { type: "live", message: message(9) })
    expect(messagesOf(settle(grown, [message(2), message(3), message(9)], 9)).map((line) => line.id)).toEqual([2, 3, 9])
  })
})
