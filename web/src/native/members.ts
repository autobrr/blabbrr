import { mentionAt, mentionPanel, recentSpeakers, moderationPrompt, movesFor, type ModerationDraft } from "@/core/presentation"
import { fine, memberList, roleMark, sameNick } from "@/core/roster"
import type { Timeline } from "@/core/timeline"
import type { Buffer, Member, MemberList } from "@/protocol"

export function people(list: MemberList, me: string, filter: string, name: string) {
  const view = memberList(list.members, filter, name)
  const mine = list.members.find((m) => sameNick(m.nick, me))?.role
  const rows = view.rows.map((row) => {
    if (row.kind === "heading") return { ...row, height: fine.heading }
    const { nick, role } = row.member
    const self = sameNick(nick, me)
    return {
      key: row.key, kind: row.kind, height: fine.member, nick, mark: roleMark(role), mine: self,
      moderates: !self && movesFor(list.may, mine, row.member).some((group) => group.length > 0),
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

type Room = Pick<Buffer, "id" | "kind" | "name">
type Draft = { text: string; caret: number; dismissed: number | null }

export function createMentionPicker() {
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
  return (room: Room, draft: Draft, timeline: Timeline | null, members: readonly Member[] | undefined, self: string, loading: boolean) => {
    const mention = room.kind === "server" ? null : mentionAt(draft.text, draft.caret)
    if (!mention || mention.start === draft.dismissed) return null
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
