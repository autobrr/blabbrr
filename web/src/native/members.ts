import { maskFor, movesFor, type Reach } from "@/core/presentation"
import { roleMark, rosterView, sameNick } from "@/core/roster"
import type { MemberList } from "@/protocol"

export function people(list: MemberList, me: string, filter: string) {
  const indices = new Map(list.members.map((member, i) => [member, i]))
  return rosterView(list.members, filter).groups.map(({ members, title, role }) => ({
    title, role, symbol: roleMark(role ?? undefined)?.symbol ?? "",
    members: members.map((m) => ({ nick: m.nick, index: indices.get(m), mine: sameNick(m.nick, me) })),
  }))
}

export function moderation(list: MemberList, me: string, nick: string, reach: Reach) {
  const them = list.members.find((m) => sameNick(m.nick, nick))
  if (!them || sameNick(me, nick)) return []
  const mine = list.members.find((m) => sameNick(m.nick, me))?.role
  return movesFor(list.may, mine, them).flat().flatMap((move) => {
    if (move.kind !== "quiet" && move.kind !== "ban") return [{ ...move, mask: "" }]
    const mask = maskFor(them, reach, list.byAccount[move.kind])
    return mask === null ? [] : [{ ...move, mask }]
  })
}
