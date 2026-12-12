import type { Member, Role } from "@/protocol"

export type MentionQuery = { readonly start: number; readonly end: number; readonly stem: string }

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
  const before = text.slice(0, query.start)
  const after = text.slice(query.end)
  const addressed = `${before}${nick}${query.start === 0 ? ":" : ""}`
  return { text: `${addressed}${after.startsWith(" ") ? after : ` ${after}`}`, caret: addressed.length + 1 }
}
