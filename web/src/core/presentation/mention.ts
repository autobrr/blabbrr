import { roleMark } from "@/core/roster"
import type { Buffer, Member, Role } from "@/protocol"

import { commandSuggestions } from "./command"

export type MentionQuery = { readonly command?: true; readonly start: number; readonly end: number; readonly stem: string }

export type MentionHit = {
  readonly nick: string
  readonly role?: Role
  readonly active: boolean
  readonly match: { readonly start: number; readonly end: number } | null
}

export type Mentions = { readonly hits: readonly MentionHit[]; readonly total: number }

const shownLimit = 50
const activeSpeakers = 12

export function appendMention(text: string, nick: string): string {
  const draft = text.trimEnd()
  return draft === "" ? `${nick}: ` : `${draft} ${nick} `
}

export function mentionAt(text: string, caret: number): MentionQuery | null {
  if (text.startsWith("/") && caret > 0 && caret === text.length && !/[^a-z]/i.test(text.slice(1))) {
    return { start: 0, end: caret, stem: text, command: true }
  }
  let start = caret
  while (start > 0 && !/\s/.test(text[start - 1] ?? " ")) {
    start--
  }
  if (start >= caret || text[start] !== "@") {
    return null
  }
  let end = caret
  while (end < text.length && !/\s/.test(text[end] ?? " ")) {
    end++
  }
  return { start, end, stem: text.slice(start + 1, caret) }
}

type Scored = { readonly member: Member; readonly tier: number; readonly recent: number; readonly at: number }

function tierOf(nick: string, at: number): number {
  if (at === 0) {
    return 0
  }
  return /[^\p{L}\p{N}]/u.test(nick[at - 1] ?? "") ? 1 : 2
}

export function rankMentions(stem: string, people: readonly Member[], speakers: readonly string[], self: string): Mentions {
  const wanted = stem.toLowerCase()
  const recency = new Map<string, number>()
  for (const nick of speakers) {
    const key = nick.toLowerCase()
    if (!recency.has(key)) {
      recency.set(key, recency.size)
    }
  }
  const seen = new Set([self.toLowerCase()])
  const scored: Scored[] = []
  for (const member of people) {
    const key = member.nick.toLowerCase()
    if (seen.has(key)) {
      continue
    }
    seen.add(key)
    const at = key.indexOf(wanted)
    if (at >= 0) {
      scored.push({ member, tier: tierOf(key, at), recent: recency.get(key) ?? Number.POSITIVE_INFINITY, at })
    }
  }
  scored.sort((a, b) => a.tier - b.tier || a.recent - b.recent || a.member.nick.localeCompare(b.member.nick, undefined, { sensitivity: "base" }))
  return {
    hits: scored.slice(0, shownLimit).map(({ member, recent, at }) => ({
      nick: member.nick,
      ...(member.role === undefined ? {} : { role: member.role }),
      active: recent < activeSpeakers,
      match: wanted === "" ? null : { start: at, end: at + wanted.length },
    })),
    total: scored.length,
  }
}

export function insertMention(text: string, query: MentionQuery, nick: string): { readonly text: string; readonly caret: number } {
  if (query.command) return { text: nick + " ", caret: nick.length + 1 }
  const before = text.slice(0, query.start)
  const after = text.slice(query.end)
  const addressed = `${before}${nick}${query.start === 0 ? ":" : ""}`
  return { text: `${addressed}${after.startsWith(" ") ? after : ` ${after}`}`, caret: addressed.length + 1 }
}

export type MentionPoint = { readonly key: string; readonly index: number }

export function mentionPanel(
  room: Pick<Buffer, "kind" | "name">,
  query: MentionQuery | null,
  members: readonly Member[] | undefined,
  speakers: readonly string[],
  self: string,
  loading: boolean,
) {
  if (!query) return null
  if (query.command) {
    const { stem, start } = query
    const options = commandSuggestions(stem, room.kind).map(([nick, activity]) => ({
      nick, activity, mark: null,
      highlight: { before: "", text: nick.slice(0, stem.length), after: nick.slice(stem.length) },
    }))
    return options.length ? { start, key: stem.toLowerCase(), label: "Commands", options, note: null } : null
  }
  if (room.kind === "server") return null
  const people = room.kind === "query" ? [{ nick: room.name }] : members ?? speakers.map((nick) => ({ nick }))
  const { stem, start } = query
  const ranked = rankMentions(stem, people, speakers, self)
  const options = ranked.hits.map(({ nick, role, active, match }) => ({
    nick, mark: roleMark(role), activity: active ? "talked lately" : null,
    highlight: match && { before: nick.slice(0, match.start), text: nick.slice(match.start, match.end), after: nick.slice(match.end) },
  }))
  const rest = ranked.total - options.length
  let note = null
  if (options.length === 0) {
    note = loading && members === undefined ? "Finding the people here…" : stem === "" ? "No one else is here." : `No one here has “${stem}” in their nick.`
  } else if (rest > 0) {
    note = `${rest} ${rest === 1 ? "more nick matches" : "more nicks match"}. Type more letters to narrow it down.`
  }
  return { start, key: `${start}:${stem}`, label: "People to mention", options, note }
}

export type MentionPanel = NonNullable<ReturnType<typeof mentionPanel>>

export function activeMention(panel: MentionPanel | null, point: MentionPoint | null) {
  if (!panel || !panel.options.length) return -1
  return point?.key === panel.key ? Math.min(point.index, panel.options.length - 1) : 0
}

export function steerMention(panel: MentionPanel, active: number, key: string, plain: boolean) {
  if (key === "Escape") return { kind: "dismiss", start: panel.start } as const
  const count = panel.options.length
  if (!count || !plain) return null
  if (key === "ArrowDown" || key === "ArrowUp") {
    return { kind: "point", key: panel.key, index: (active + (key === "ArrowDown" ? 1 : count - 1)) % count } as const
  }
  const hit = panel.options[active]
  if (key === "Enter" && panel.key.startsWith("/") && panel.key === hit?.nick) return null
  if ((key === "Enter" || key === "Tab") && hit) return { kind: "pick", nick: hit.nick } as const
  return null
}
