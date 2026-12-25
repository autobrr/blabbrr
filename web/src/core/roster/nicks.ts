import type { Buffer, Member, MembersChanged } from "@/protocol"
import { folded, sameNick } from "./roster"

export type NickHit = { readonly from: number; readonly to: number; readonly nick: string; readonly self: boolean }

export type NickIndex = Pick<ReadonlyMap<string, string>, "get">
export type TranscriptNames = { readonly index: NickIndex; readonly self: string }

export type NickFinder = (text: string) => readonly NickHit[]

const word = /[\p{L}\p{N}_\-[\]{}\\|^`]+/gu
const wrapping = /^[[{`]*(.*?)[\]}`]*$/u
const shortest = 2
const nothing: readonly NickHit[] = []

const emptyIndex = new Map<string, string>()

type Changes = ReadonlyMap<string, string | undefined>
const noChanges: Changes = new Map()
const mostRecent = 64

export const noNicks: NickFinder = () => nothing

export function transcriptNames(room: Pick<Buffer, "kind" | "name"> | null | undefined, names: NickIndex | undefined): NickIndex {
  return room?.kind === "query" ? nickIndex([room.name]) : names ?? emptyIndex
}

export class ChannelNames implements NickIndex {
  private readonly known: ReadonlyMap<string, string>
  private readonly changes: Changes
  private readonly recent: Changes
  readonly complete: boolean

  constructor(known: ReadonlyMap<string, string> = emptyIndex, changes = noChanges, complete = false, recent = noChanges) {
    this.known = known
    this.changes = changes
    this.recent = recent
    this.complete = complete
  }

  static listed(members: readonly Member[], duringRead: readonly MembersChanged[]) {
    const known = nickIndex(members.map(member => member.nick))
    for (const { added, removed } of duringRead) {
      if (removed) known.delete(folded(removed))
      if (added && added.length >= shortest) known.set(folded(added), added)
    }
    return new ChannelNames(known, undefined, true)
  }

  get(key: string) {
    if (this.recent.has(key)) return this.recent.get(key)
    return this.changes.has(key) ? this.changes.get(key) : this.known.get(key)
  }

  withPage(nicks: readonly string[], departed: ReadonlySet<string>) {
    const page = nickIndex(nicks)
    for (const nick of departed) page.delete(folded(nick))
    const known = new Map(this.known)
    for (const [key, name] of page) known.set(key, name)
    return new ChannelNames(known, this.settled(this.recent))
  }

  changed({ added, removed }: MembersChanged) {
    const recent = new Map(this.recent)
    if (removed) recent.set(folded(removed), undefined)
    if (added && added.length >= shortest) recent.set(folded(added), added)
    if (recent.size <= mostRecent) return new ChannelNames(this.known, this.changes, this.complete, recent)
    return new ChannelNames(this.known, this.settled(recent), this.complete)
  }

  private settled(recent: Changes): Changes {
    const changes = new Map(this.changes)
    for (const [key, nick] of recent) {
      if (nick === undefined && !this.known.has(key)) changes.delete(key)
      else changes.set(key, nick)
    }
    return changes
  }
}

export function nickIndex(nicks: Iterable<string>) {
  const known = new Map<string, string>()
  for (const nick of nicks) {
    if (nick.length >= shortest) {
      known.set(folded(nick), nick)
    }
  }
  return known
}

export function nickFinder(nicks: Iterable<string>, me = ""): NickFinder {
  const known = nickIndex(nicks)
  return known.size === 0 ? noNicks : matchNicks((key) => known.get(key), me)
}

export function trackNicks(known: NickIndex, me: string) {
  const used = new Map<string, string | undefined>()
  const find = matchNicks((key) => {
    const nick = known.get(key)
    used.set(key, nick)
    return nick
  }, me)
  return { find, unchanged: checkNames(used, me) }
}

function checkNames(used: ReadonlyMap<string, string | undefined>, me: string) {
  return (next: NickIndex, self: string) => {
    for (const [key, nick] of used) {
      if (next.get(key) !== nick || (me !== self && nick !== undefined && sameNick(nick, me) !== sameNick(nick, self))) return false
    }
    return true
  }
}

function matchNicks(lookup: (key: string) => string | undefined, me: string): NickFinder {
  return (text) => {
    const hits: NickHit[] = []
    word.lastIndex = 0
    for (let match = word.exec(text); match !== null; match = word.exec(text)) {
      const token = match[0]
      const whole = lookup(folded(token))
      if (whole !== undefined) {
        hits.push({ from: match.index, to: match.index + token.length, nick: whole, self: sameNick(whole, me) })
        continue
      }
      const inner = wrapping.exec(token)?.[1] ?? token
      const wrapped = inner.length < token.length && inner.length >= shortest ? lookup(folded(inner)) : undefined
      if (wrapped !== undefined) {
        const from = match.index + token.indexOf(inner)
        hits.push({ from, to: from + inner.length, nick: wrapped, self: sameNick(wrapped, me) })
      }
    }
    return hits.length === 0 ? nothing : hits
  }
}
