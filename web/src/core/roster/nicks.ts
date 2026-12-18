import type { Buffer, Member } from "@/protocol"
import { folded, sameNick } from "./roster"

export type NickHit = { readonly from: number; readonly to: number; readonly nick: string; readonly self: boolean }

export type TranscriptNames = { readonly index: ReadonlyMap<string, string>; readonly self: string }

export type NickFinder = (text: string) => readonly NickHit[]

const word = /[\p{L}\p{N}_\-[\]{}\\|^`]+/gu
const wrapping = /^[[{`]*(.*?)[\]}`]*$/u
const shortest = 2
const nothing: readonly NickHit[] = []

export const noNicks: NickFinder = () => nothing

export function transcriptNames(room: Pick<Buffer, "kind" | "name"> | null | undefined, members: readonly Member[] | undefined): string[] {
  return room?.kind === "query" ? [room.name] : members?.map((member) => member.nick) ?? []
}

export function nickIndex(nicks: Iterable<string>): ReadonlyMap<string, string> {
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

export function trackNicks(known: ReadonlyMap<string, string>, me: string) {
  const used = new Map<string, string | undefined>()
  const find = matchNicks((key) => {
    const nick = known.get(key)
    used.set(key, nick)
    return nick
  }, me)
  return { find, unchanged: checkNames(used, me) }
}

function checkNames(used: ReadonlyMap<string, string | undefined>, me: string) {
  return (next: ReadonlyMap<string, string>, self: string) => {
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
