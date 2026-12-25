import { moderationPrompt, movesFor, type ModerationDraft } from "@/core/presentation"
import { fine, folded, memberList, roleMark, sameNick } from "@/core/roster"
import type { Member, MemberList, Role } from "@/protocol"

export function people(list: MemberList, me: string, filter: string, name: string) {
  const view = memberList(list.members, filter, name)
  const myself = folded(me)
  const own = list.members.find((m) => folded(m.nick) === myself)
  const moderated = new Map<Role | undefined, boolean>()
  const moderates = (them: Member) => {
    const known = moderated.get(them.role)
    if (known !== undefined) return known
    const moves = movesFor(list.may, own?.role, them).some((group) => group.length > 0)
    moderated.set(them.role, moves)
    return moves
  }
  const rows = view.rows.map((row) => {
    if (row.kind === "heading") return { ...row, height: fine.heading }
    const { nick, role } = row.member
    const self = row.member === own
    return {
      key: row.key, kind: row.kind, height: fine.member, nick, mark: roleMark(role), mine: self,
      moderates: !self && moderates(row.member),
    }
  })
  return { ...view, rows }
}

export function moderation(list: MemberList, me: string, channel: string, nick: string, draft?: ModerationDraft & { action: string }) {
  const them = list.members.find((m) => sameNick(m.nick, nick))
  if (!them || sameNick(me, nick)) return draft ? null : []
  const mine = list.members.find((m) => sameNick(m.nick, me))?.role
  const moves = movesFor(list.may, mine, them)
  if (!draft) return moves.filter((group) => group.length > 0)
  const move = moves.flat().find((candidate) => candidate.kind === draft.action)
  if (!move?.asks) return null
  return moderationPrompt(move.kind, them, channel, move.kind === "kick" ? undefined : list.byAccount[move.kind], draft)
}
