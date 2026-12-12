import { maskFor, movesFor, type Reach } from "@/core/presentation"
import { fine, memberList, roleMark, sameNick } from "@/core/roster"
import type { MemberList } from "@/protocol"

export function people(list: MemberList, me: string, filter: string, name: string) {
  const view = memberList(list.members, filter, name)
  const rows = view.rows.map((row) => {
    if (row.kind === "heading") return { ...row, height: fine.heading }
    const { nick, role } = row.member
    return {
      key: row.key, kind: row.kind, height: fine.member, nick, role,
      symbol: roleMark(role)?.symbol ?? "", mine: sameNick(nick, me),
    }
  })
  return { ...view, rows }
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
