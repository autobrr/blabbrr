import type { Buffer, BufferId, CleanupStatus, MessageId, SearchQuery, SearchResult } from "@/protocol"

import { unreadMentions } from "../../protocol/index.ts"
import { removing } from "./eventLogging.ts"

export type SearchScope = "here" | "everywhere" | "mentions"

export async function searchCleanupRunning(status: () => Promise<CleanupStatus>) {
  return removing(await status().catch(() => undefined))
}

export function searchRevision(room: Buffer) {
  return (room.historyVersion ?? 0) * 2 + Number(room.mentionsExcluded ?? false)
}

export function searchHistory(buffers: readonly Buffer[], inside: BufferId | null) {
  const versions: Record<BufferId, number> = {}
  for (const room of buffers) {
    if (inside === null || inside === room.id) versions[room.id] = searchRevision(room)
  }
  return versions
}

export function searchPlan(text: string, room: BufferId | null, wanted: string, move = 0) {
  const places: readonly SearchScope[] = room === null ? ["everywhere", "mentions"] : ["here", "everywhere", "mentions"]
  const current = places.find((place) => place === wanted) ?? "everywhere"
  const where = places[(places.indexOf(current) + move + places.length) % places.length] ?? "everywhere"
  const asked = (where === "mentions" ? "is:mention " + text.trim() : text).trim()
  return { places, where, asked, blank: text.trim() === "", inside: where === "here" ? room : null }
}

function filters(query: SearchQuery, place: SearchScope, format: (ts: number) => string): string[] {
  return [
    ...query.from.map((nick) => `from ${nick}`),
    ...query.in.map((name) => `in ${name}`),
    ...query.excluded.map((term) => `without "${term}"`),
    ...(query.bookmarked ? ["bookmarked"] : []),
    ...(query.hasLink ? ["with a link"] : []),
    ...(query.mentions && place !== "mentions" ? ["mentions you"] : []),
    ...(query.after === undefined ? [] : [`after ${format(query.after)}`]),
    ...(query.before === undefined ? [] : [`before ${format(query.before)}`]),
  ]
}

export function appendSearchFilter(text: string, example: string) {
  const separator = text === "" || /\s$/.test(text) ? "" : " "
  return `${text}${separator}${example} `
}

export const searchTips: ReadonlyArray<{ example: string; meaning: string }> = [
  { example: "from:zeph", meaning: "what one nick said" },
  { example: "in:#help", meaning: "one channel" },
  { example: '"whole words"', meaning: "only those words, in that order" },
  { example: "-word", meaning: "leave out a word" },
  { example: "has:link", meaning: "lines with a link" },
  { example: "is:bookmark", meaning: "messages you bookmarked" },
  { example: "after:7d", meaning: "the last 7 days, or a date" },
]

export type SearchStatus = {
  readonly hits?: readonly { id: MessageId; buffer: BufferId; highlight: boolean }[]
  readonly failed: boolean
  readonly empty: boolean
  readonly count: number | null
  readonly more: boolean
  readonly loadingMore: boolean
  readonly query: SearchQuery | null
}

type SearchBody =
  | { kind: "tips"; text: string }
  | { kind: "message"; text: string; action?: { kind: "retry" | "expand" | "continue"; label: string } }
  | { kind: "hits"; button: string | null }

export const searchKeys = [
  { keys: ["↑", "↓"], meaning: "move" },
  { keys: ["Enter"], meaning: "open" },
  { keys: ["Tab"], meaning: "where" },
  { keys: ["Esc"], meaning: "close" },
] as const

function searchBody(plan: ReturnType<typeof searchPlan>, name: string, status: SearchStatus): SearchBody {
  const local = plan.where === "here"
  if (plan.asked === "") {
    return { kind: "tips", text: local ? `Words or parts of words in ${name}, newest first.` : "Words or parts of words, newest first, from every channel and chat." }
  }
  if (status.failed) return { kind: "message", text: "The search did not finish.", action: { kind: "retry", label: "Search again" } }
  if (status.count === null) return { kind: "message", text: "Searching" }
  if (status.empty) return { kind: "message", text: "Add a word to look for, or a filter such as from:nick." }
  if (status.count === 0 && status.more) {
    if (status.loadingMore) return { kind: "message", text: "Searching older messages…" }
    return { kind: "message", text: "No matches so far.", action: { kind: "continue", label: "Search older messages" } }
  }
  if (status.count > 0) return { kind: "hits", button: status.more ? (status.loadingMore ? "Loading older results" : "Show older results") : null }
  if (local) return { kind: "message", text: `Nothing matches in ${name}.`, action: { kind: "expand", label: "Search everywhere" } }
  if (plan.where === "mentions") return { kind: "message", text: plan.blank ? "No one has mentioned you yet." : "No mention of you has those words." }
  return { kind: "message", text: "Nothing matches." }
}

export function mentionCount(buffers: readonly Buffer[]) {
  return buffers.reduce((sum, room) => sum + (room.muted ? 0 : room.mentions), 0)
}

export function searchPanel(plan: ReturnType<typeof searchPlan>, name: string, channel: boolean, buffers: readonly Buffer[], format: (ts: number) => string, status: SearchStatus, marking = false) {
  const waiting = mentionCount(buffers)
  const waitingIn = new Map(buffers.filter(room => !room.muted && room.mentions > 0)
    .map(room => [room.id, unreadMentions(room)]))
  const unread = (status.hits ?? []).filter(hit => hit.highlight && waitingIn.get(hit.buffer)?.(hit.id)).map(hit => hit.id)
  const { where } = plan
  const tabs = plan.places.map((place) => {
    if (place === "here") return { place, label: channel ? name.replace(/^#/, "") : name, icon: channel ? "hash" : "search", count: 0 } as const
    if (place === "mentions") return { place, label: "Mentions", icon: "at", count: waiting } as const
    return { place, label: "Everywhere", icon: "globe", count: 0 } as const
  })
  return {
    tabs,
    unread,
    unreadLabel: "Unread",
    markMentions: where === "mentions" && waiting > 0 ? {
      label: marking ? "Marking mentions as read…" : "Mark all mentions as read",
      disabled: marking,
    } : null,
    placeholder: where === "mentions" ? "Search the lines that mention you" : where === "here" ? `Search ${name}` : "Search every channel and chat",
    chips: status.failed || status.query === null || plan.asked === "" ? [] : filters(status.query, where, format),
    showPlace: where !== "here",
    body: searchBody(plan, name, status),
  }
}

export async function searchPage(
  before: MessageId | null,
  search: (before: MessageId | null) => Promise<SearchResult>,
  buffers: () => readonly Buffer[],
  canceled: () => boolean,
  refreshReads = 0,
): Promise<SearchResult> {
  const listed = (hits: SearchResult["hits"]) => {
    const rooms = new Set(buffers().map(room => room.id))
    return hits.filter(hit => rooms.has(hit.buffer))
  }
  const read = async (from: MessageId | null) => {
    const found = await search(from)
    return { ...found, hits: listed(found.hits) }
  }
  let page = await read(before)
  const earlier: SearchResult["hits"] = []
  let cursor = before
  let reads = 1
  while (page.next !== undefined && !canceled()) {
    if (refreshReads ? reads >= refreshReads : cursor === null || page.hits.length > 0) break
    if (cursor !== null && page.next >= cursor) throw new Error("The server returned the same search range again.")
    earlier.push(...page.hits)
    cursor = page.next
    page = await read(cursor)
    reads++
  }
  return earlier.length ? { ...page, hits: listed(earlier.concat(page.hits)) } : page
}
