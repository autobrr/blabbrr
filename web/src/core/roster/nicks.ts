import { folded, sameNick } from "./roster"

export type NickHit = { readonly from: number; readonly to: number; readonly nick: string; readonly self: boolean }

export type NickFinder = (text: string) => readonly NickHit[]

const word = /[\p{L}\p{N}_\-[\]{}\\|^`]+/gu
const wrapping = /^[[{`]*(.*?)[\]}`]*$/u
const shortest = 2
const nothing: readonly NickHit[] = []

export const noNicks: NickFinder = () => nothing

export function nickFinder(nicks: Iterable<string>, me = ""): NickFinder {
  const known = new Map<string, string>()
  for (const nick of nicks) {
    if (nick.length >= shortest) {
      known.set(folded(nick), nick)
    }
  }
  if (known.size === 0) {
    return noNicks
  }
  return (text) => {
    const hits: NickHit[] = []
    for (const match of text.matchAll(word)) {
      const token = match[0]
      const whole = known.get(folded(token))
      if (whole !== undefined) {
        hits.push({ from: match.index, to: match.index + token.length, nick: whole, self: sameNick(whole, me) })
        continue
      }
      const inner = wrapping.exec(token)?.[1] ?? token
      const wrapped = inner.length < token.length && inner.length >= shortest ? known.get(folded(inner)) : undefined
      if (wrapped !== undefined) {
        const from = match.index + token.indexOf(inner)
        hits.push({ from, to: from + inner.length, nick: wrapped, self: sameNick(wrapped, me) })
      }
    }
    return hits.length === 0 ? nothing : hits
  }
}
