import { describe, expect, it, vi } from "vitest"

import { buffer, type SearchResult } from "@/protocol"

import { appendSearchFilter, searchPage, searchTips, searchPanel, searchPlan, searchRevision, type SearchStatus } from "./search"

const page: SearchStatus = { count: 0, empty: false, more: false, loadingMore: false, failed: false, query: null }

const room = buffer.parse({ id: 4, network: 1, name: "#garden", kind: "channel", readUpTo: 2, newest: 9, unread: 5, mentions: 3 })

describe("history and mentions", () => {
  it("searches again after a history change or when the server stops leaving a room out of Mentions", () => {
    const revision = (historyVersion: number | undefined, mentionsExcluded: boolean | undefined) => searchRevision({ ...room, historyVersion, mentionsExcluded })
    expect(new Set([revision(1, true), revision(1, false), revision(2, true), revision(2, false)]).size).toBe(4)
    expect(revision(1, undefined)).toBe(revision(1, false))
    expect(revision(undefined, undefined)).toBe(revision(0, false))
  })

  it("marks only highlighted results past both read positions in rooms counted by the badge", () => {
    const rooms = [{ ...room, mentionsUpTo: 5 }, { ...room, id: 6, muted: true }, { ...room, id: 7, readUpTo: 8 }]
    const hits = [9, 8, 7, 6, 5, 4].map(id => ({ id, buffer: id === 6 ? 6 : id === 7 ? 7 : 4, highlight: id !== 8 }))
    const panel = (place: string) => searchPanel(searchPlan("owl", 4, place), "", true, rooms, String, { ...page, hits })
    expect(panel("mentions").unread).toEqual([9])
    expect(panel("mentions").markMentions?.label).toBe("Mark all mentions as read")
    expect(panel("everywhere").unread).toEqual([9])
    rooms[0] = { ...room, readMentions: [9] }
    expect(panel("mentions").unread).toEqual([5, 4])
    expect(panel("everywhere").markMentions).toBeNull()
  })

  it("keeps the exact query and separates a filter from the preceding word and the next keystroke", () => {
    for (const { example } of searchTips) {
      for (const text of ["", "owl", "🦉", '"an owl"', "in:#help"]) {
        for (const space of ["", " ", "   ", "\t", "\u00a0"]) {
          const query = text + space
          const gap = text && !space ? " " : ""
          expect(appendSearchFilter(query, example)).toBe(query + gap + example + " ")
        }
      }
    }
  })

  it("omits the local scope without a room and cycles in both directions", () => {
    const noRoom = searchPlan("owl", null, "here")
    expect(noRoom.where).toBe("everywhere")
    expect(noRoom.inside).toBeNull()
    expect(searchPanel(noRoom, "", false, [room], String, page).tabs.map((tab) => tab.label)).toEqual(["Everywhere", "Mentions"])
    expect(searchPlan("", null, "everywhere", -1).where).toBe("mentions")
    expect(searchPlan("", 4, "mentions", 1).where).toBe("here")
  })

  it("distinguishes no mentions yet from a filter that matches none", () => {
    const all = searchPlan("  ", 4, "mentions")
    const some = searchPlan("  owl ", 4, "mentions")
    expect(all.asked).toBe("is:mention")
    expect(some.asked).toBe("is:mention owl")
    const view = searchPanel(all, "#garden", true, [room], String, page)
    expect(view.tabs.at(-1)?.count).toBe(3)
    expect(view.body).toEqual({ kind: "message", text: "No one has mentioned you yet." })
    expect(searchPanel(some, "#garden", true, [room], String, page).body).toEqual({ kind: "message", text: "No mention of you has those words." })
  })

  it("formats both date filters with the client calendar", () => {
    const plan = searchPlan("owl", 4, "here")
    const query = { terms: [], words: [], excluded: [], from: [], in: [], hasLink: false, mentions: false, after: 0, before: 42 }
    const view = searchPanel(plan, "#garden", true, [], (ts) => `day ${ts}`, { ...page, query })
    expect(view.chips).toEqual(["after day 0", "before day 42"])
  })

  it("hides the previous filters when a new search fails", () => {
    const plan = searchPlan("owl", 4, "here")
    const query = { terms: [], words: [], excluded: [], from: ["zeph"], in: [], hasLink: false, mentions: false }
    const chips = (failed: boolean) => searchPanel(plan, "#garden", true, [], String, { ...page, query, failed }).chips
    expect(chips(false)).toEqual(["from zeph"])
    expect(chips(true)).toEqual([])
  })

  it("offers a wider search only for a valid local query that found no matches", () => {
    const plan = searchPlan("owl", 4, "here")
    const result = (status: Partial<SearchStatus>) => searchPanel(plan, "#garden", true, [], String, { ...page, ...status }).body
    expect(plan.inside).toBe(4)
    expect(result({ count: null })).toEqual({ kind: "message", text: "Searching" })
    expect(result({ empty: true })).toEqual({ kind: "message", text: "Add a word to look for, or a filter such as from:nick." })
    expect(result({ more: true })).toEqual({ kind: "message", text: "No matches so far.", action: { kind: "continue", label: "Search older messages" } })
    expect(result({ more: true, loadingMore: true })).toEqual({ kind: "message", text: "Searching older messages…" })
    expect(result({})).toMatchObject({ action: { kind: "expand" } })
    expect(result({ failed: true, count: 2 })).toMatchObject({ action: { kind: "retry" } })
    expect(result({ count: 2 })).toEqual({ kind: "hits", button: null })
    expect(result({ count: 2, more: true })).toEqual({ kind: "hits", button: "Show older results" })
    expect(result({ count: 2, more: true, loadingMore: true })).toEqual({ kind: "hits", button: "Loading older results" })
  })
})

function progress(next?: number): SearchResult {
  return {
    hits: [], next, empty: false,
    query: { terms: ["xx"], words: [], excluded: [], from: [], in: [], mentions: false, hasLink: false },
  }
}

const rooms = () => [{ ...room, id: 3 }]

it("returns the first progress response while typing and looks through empty pages on request", async () => {
  const match = progress(1)
  match.hits.push({ id: 2, buffer: 3, kind: "message", nick: "ivy", text: "xx", ts: 1, self: false, highlight: false })
  const read = vi.fn<(before: number | null) => Promise<SearchResult>>()
    .mockResolvedValueOnce(progress(10)).mockResolvedValueOnce(progress(6))
    .mockResolvedValueOnce(progress(4)).mockResolvedValueOnce(match)
  expect((await searchPage(null, read, rooms, () => false)).next).toBe(10)
  expect(read).toHaveBeenCalledTimes(1)
  expect(await searchPage(10, read, rooms, () => false)).toEqual(match)
  expect(read.mock.calls).toEqual([[null], [10], [6], [4]])
})

it("stops at the oldest row, on cancellation and on a cursor that makes no progress", async () => {
  const read = vi.fn((before: number | null) => Promise.resolve(progress(before !== null && before > 1 ? before - 1 : undefined)))
  expect(await searchPage(3, read, rooms, () => false)).toEqual(progress())
  expect(read.mock.calls).toEqual([[3], [2], [1]])
  read.mockClear()
  expect(await searchPage(30, read, rooms, () => read.mock.calls.length >= 2)).toEqual(progress(28))
  expect(read.mock.calls).toEqual([[30], [29]])
  await expect(searchPage(4, () => Promise.resolve(progress(4)), rooms, () => false)).rejects.toThrow("same search range")
})

it("refreshes the loaded pages together and stops before the next page", async () => {
  const result = (id: number) => ({
    ...progress(id), hits: [{ id, buffer: 3, kind: "message" as const, nick: "ivy", text: "xx", ts: 1, self: false, highlight: false }],
  })
  const read = vi.fn<(before: number | null) => Promise<SearchResult>>()
    .mockResolvedValueOnce(result(9)).mockResolvedValueOnce(progress(6)).mockResolvedValueOnce(result(3))
  const page = await searchPage(null, read, rooms, () => false, 3)
  expect(page.hits.map(hit => hit.id)).toEqual([9, 3])
  expect(page.next).toBe(3)
  expect(read.mock.calls).toEqual([[null], [9], [6]])
})

it("stops a refresh at the loaded range when all older matches were deleted", async () => {
  const read = vi.fn<(before: number | null) => Promise<SearchResult>>()
    .mockResolvedValueOnce(progress(9)).mockResolvedValueOnce(progress(6)).mockResolvedValueOnce(progress())
  const page = await searchPage(null, read, rooms, () => false, 2)
  expect(page.next).toBe(6)
  expect(read.mock.calls).toEqual([[null], [9]])
})

it("leaves out earlier matches when their conversation goes away during a refresh", async () => {
  const hit = (id: number, buffer: number) => ({ id, buffer, kind: "message" as const, nick: "ivy", text: "xx", ts: 1, self: false, highlight: false })
  let listed = [...rooms(), ...rooms().map(room => ({ ...room, id: 8 }))]
  const read = vi.fn<(before: number | null) => Promise<SearchResult>>()
    .mockResolvedValueOnce({ ...progress(9), hits: [hit(9, 8)] })
    .mockImplementationOnce(() => {
      listed = rooms()
      return Promise.resolve({ ...progress(4), hits: [hit(5, 3)] })
    })
  const page = await searchPage(null, read, () => listed, () => false, 2)
  expect(page.hits.map(({ id }) => id)).toEqual([5])
})

it("leaves out matches in a conversation this client does not show and keeps looking for older ones", async () => {
  const hit = (id: number, buffer: number) => ({ id, buffer, kind: "message" as const, nick: "ivy", text: "xx", ts: 1, self: false, highlight: false })
  const read = vi.fn<(before: number | null) => Promise<SearchResult>>()
    .mockResolvedValueOnce({ ...progress(9), hits: [hit(9, 8)] })
    .mockResolvedValueOnce({ ...progress(4), hits: [hit(6, 8), hit(5, 3), hit(4, 8)] })
  const page = await searchPage(12, read, rooms, () => false)
  expect(page.hits.map(({ id }) => id)).toEqual([5])
  expect(page.next).toBe(4)
  expect(read.mock.calls).toEqual([[12], [9]])
})
