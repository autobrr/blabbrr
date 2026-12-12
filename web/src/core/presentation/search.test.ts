import { describe, expect, it } from "vitest"

import { appendSearchFilter, searchTips, searchPanel, searchPlan, type SearchStatus } from "./search"

const page: SearchStatus = { count: 0, empty: false, more: false, loadingMore: false, failed: false, query: null }

describe("history and mentions", () => {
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
    expect(searchPanel(noRoom, "", false, 2, String, page).tabs.map((tab) => tab.label)).toEqual(["Everywhere", "Mentions"])
    expect(searchPlan("", null, "everywhere", -1).where).toBe("mentions")
    expect(searchPlan("", 4, "mentions", 1).where).toBe("here")
  })

  it("distinguishes no mentions yet from a filter that matches none", () => {
    const all = searchPlan("  ", 4, "mentions")
    const some = searchPlan("  owl ", 4, "mentions")
    expect(all.asked).toBe("is:mention")
    expect(some.asked).toBe("is:mention owl")
    const view = searchPanel(all, "#garden", true, 3, String, page)
    expect(view.tabs.at(-1)?.count).toBe(3)
    expect(view.body).toEqual({ kind: "message", text: "No one has mentioned you yet." })
    expect(searchPanel(some, "#garden", true, 3, String, page).body).toEqual({ kind: "message", text: "No mention of you has those words." })
  })

  it("formats both date filters with the client calendar", () => {
    const plan = searchPlan("owl", 4, "here")
    const query = { terms: [], words: [], excluded: [], from: [], in: [], hasLink: false, mentions: false, after: 0, before: 42 }
    const view = searchPanel(plan, "#garden", true, 0, (ts) => `day ${ts}`, { ...page, query })
    expect(view.chips).toEqual(["after day 0", "before day 42"])
  })

  it("hides the previous filters when a new search fails", () => {
    const plan = searchPlan("owl", 4, "here")
    const query = { terms: [], words: [], excluded: [], from: ["zeph"], in: [], hasLink: false, mentions: false }
    const chips = (failed: boolean) => searchPanel(plan, "#garden", true, 0, String, { ...page, query, failed }).chips
    expect(chips(false)).toEqual(["from zeph"])
    expect(chips(true)).toEqual([])
  })

  it("offers a wider search only for a valid local query that found no matches", () => {
    const plan = searchPlan("owl", 4, "here")
    const result = (status: Partial<SearchStatus>) => searchPanel(plan, "#garden", true, 0, String, { ...page, ...status }).body
    expect(plan.inside).toBe(4)
    expect(result({ count: null })).toEqual({ kind: "message", text: "Searching" })
    expect(result({ empty: true })).toEqual({ kind: "message", text: "Add a word to look for, or a filter such as from:nick." })
    expect(result({})).toMatchObject({ action: { kind: "expand" } })
    expect(result({ failed: true, count: 2 })).toMatchObject({ action: { kind: "retry" } })
    expect(result({ count: 2 })).toEqual({ kind: "hits", button: null })
    expect(result({ count: 2, more: true })).toEqual({ kind: "hits", button: "Show older results" })
    expect(result({ count: 2, more: true, loadingMore: true })).toEqual({ kind: "hits", button: "Loading older results" })
  })
})
