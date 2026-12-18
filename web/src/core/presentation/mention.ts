import type { EmojiCatalog } from "@/core/emoji"
import { roleMark } from "@/core/roster"
import type { Timeline } from "@/core/timeline"
import type { Buffer, Member, Role } from "@/protocol"

import { commandSuggestions } from "./command"
import { emojiAt, emojiSuggestions } from "./emoji"
import { recentSpeakers } from "./composer"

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

const compareNames = typeof Intl === "undefined"
  ? (left: string, right: string) => left.localeCompare(right)
  : new Intl.Collator(undefined, { sensitivity: "base" }).compare

function byRank(left: Scored, right: Scored) {
  return left.tier - right.tier || left.recent - right.recent || compareNames(left.member.nick, right.member.nick)
}

function keepBest(best: Scored[], candidate: Scored) {
  const last = best[shownLimit - 1]
  if (last && byRank(candidate, last) >= 0) return
  let low = 0
  let high = best.length
  while (low < high) {
    const middle = (low + high) >>> 1
    const other = best[middle]
    if (other && byRank(candidate, other) < 0) high = middle
    else low = middle + 1
  }
  best.splice(low, 0, candidate)
  if (best.length > shownLimit) best.pop()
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
  let total = 0
  for (const member of people) {
    const key = member.nick.toLowerCase()
    if (seen.has(key)) {
      continue
    }
    seen.add(key)
    const at = key.indexOf(wanted)
    if (at >= 0) {
      total++
      keepBest(scored, { member, tier: tierOf(key, at), recent: recency.get(key) ?? Number.POSITIVE_INFINITY, at })
    }
  }
  return {
    hits: scored.map(({ member, recent, at }) => ({
      nick: member.nick,
      ...(member.role === undefined ? {} : { role: member.role }),
      active: recent < activeSpeakers,
      match: wanted === "" ? null : { start: at, end: at + wanted.length },
    })),
    total,
  }
}

export function insertMention(text: string, query: MentionQuery, nick: string): { readonly text: string; readonly caret: number } {
  if (query.command) return { text: nick + " ", caret: nick.length + 1 }
  const before = text.slice(0, query.start)
  const after = text.slice(query.end)
  const addressed = `${before}${nick}${query.start === 0 ? ":" : ""}`
  return { text: `${addressed}${after.startsWith(" ") ? after : ` ${after}`}`, caret: addressed.length + 1 }
}

export type MentionPoint = { readonly key: string; readonly index: number; readonly keyboard?: boolean }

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
    const options = commandSuggestions(stem, room.kind).map(([nick, activity, hint]) => ({
      nick, activity, hint, mark: null,
      highlight: { before: "", text: nick.slice(0, stem.length), after: nick.slice(stem.length) },
    }))
    return options.length ? { start, key: stem.toLowerCase(), command: true, label: "Commands", options, note: null } : null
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
  return { start, key: `${start}:${stem}`, command: false, label: "People to mention", options, note }
}

export type MentionPanel = NonNullable<ReturnType<typeof mentionPanel | typeof emojiSuggestions>>

export function activeMention(panel: MentionPanel | null, point: MentionPoint | null) {
  if (!panel || !panel.options.length) return -1
  return point?.key === panel.key ? Math.min(point.index, panel.options.length - 1) : 0
}

export function mentionNote(panel: MentionPanel, active: number) {
  const hit = panel.options[active]
  return hit && "hint" in hit && typeof hit.hint === "string" ? hit.hint : panel.note
}

export function steerMention(panel: MentionPanel, active: number, key: string, plain: boolean, point?: MentionPoint | null) {
  if (key === "Escape") return { kind: "dismiss" } as const
  const count = panel.options.length
  if (!count || !plain) return null
  if (key === "ArrowDown" || key === "ArrowUp") {
    return { kind: "point", key: panel.key, keyboard: true, index: (active + (key === "ArrowDown" ? 1 : count - 1)) % count } as const
  }
  const hit = panel.options[active]
  if (key === "Enter" && panel.key.startsWith("/") && !(point?.keyboard && point.key === panel.key && point.index === active)) return null
  if ((key === "Enter" || key === "Tab") && hit) {
    return "base" in hit ? { kind: "emoji", base: hit.base } as const : { kind: "pick", nick: hit.nick } as const
  }
  return null
}

type Room = Pick<Buffer, "id" | "kind" | "name">
type Draft = { text: string; caret: number; dismissed: string | null }

function trigger(text: string, start: number) {
  return text.charAt(start) + String(start)
}

export function mentionTrigger(text: string, caret: number) {
  const token = mentionAt(text, caret) ?? emojiAt(text, caret)
  return token && trigger(text, token.start)
}

export function createMentionPicker() {
  let emoji: { key: string; panel: ReturnType<typeof emojiSuggestions> } | undefined
  let last: {
    chunks: Timeline["chunks"] | undefined
    speakers: string[]
    members: readonly Member[] | undefined
    room: Room
    self: string
    loading: boolean
    start: number
    stem: string
    panel: ReturnType<typeof mentionPanel>
  } | undefined
  return (room: Room, draft: Draft, timeline: Timeline | null, members: readonly Member[] | undefined, self: string, loading: boolean,
    recent: readonly string[] = [], tone = 0, entries?: EmojiCatalog) => {
    const token = room.kind !== "server" && emojiAt(draft.text, draft.caret)
    if (token) {
      if (!entries || trigger(draft.text, token.start) === draft.dismissed) return null
      const key = JSON.stringify([token.start, token.stem, tone, recent])
      if (emoji?.key !== key) emoji = { key, panel: emojiSuggestions(entries, draft.text, draft.caret, recent, tone) }
      return emoji.panel
    }
    const mention = mentionAt(draft.text, draft.caret)
    if (!mention || trigger(draft.text, mention.start) === draft.dismissed) return null
    if (mention.command) return mentionPanel(room, mention, undefined, [], self, false)
    const { start, stem } = mention
    const chunks = timeline?.chunks
    if (last && last.chunks === chunks && last.members === members && last.self === self && last.loading === loading &&
        last.room.id === room.id && last.room.kind === room.kind && last.room.name === room.name && last.start === start && last.stem === stem) {
      return last.panel
    }
    const speakers = last && last.chunks === chunks ? last.speakers : recentSpeakers(timeline).map((m) => m.nick)
    const panel = mentionPanel(room, mention, members, speakers, self, loading)
    last = { chunks, speakers, members, room, self, loading, start, stem, panel }
    return panel
  }
}
