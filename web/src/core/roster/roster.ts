import { roles, type Member, type Role } from "@/protocol"

export type RoleMark = { readonly symbol: string; readonly title: string; readonly accent: boolean }

export type Group = {
  readonly role: Role | null
  readonly title: string
  readonly members: readonly Member[]
}

export type RosterView = {
  readonly groups: readonly Group[]
  readonly total: number
  readonly shown: number
}

const facts: Record<Role, { readonly mark: RoleMark; readonly group: string }> = {
  owner: { mark: { symbol: "~", title: "Owner", accent: true }, group: "Owners" },
  admin: { mark: { symbol: "&", title: "Admin", accent: true }, group: "Admins" },
  op: { mark: { symbol: "@", title: "Operator", accent: true }, group: "Operators" },
  halfop: { mark: { symbol: "%", title: "Half-operator", accent: false }, group: "Half-operators" },
  voice: { mark: { symbol: "+", title: "Voiced", accent: false }, group: "Voiced" },
}

const everyone = "Everyone else"
const onlyOne = "Members"

export function roleMark(role: Role | undefined): RoleMark | null {
  return role === undefined ? null : facts[role].mark
}

const equivalents: Readonly<Record<string, string>> = { "[": "{", "]": "}", "\\": "|", "~": "^" }

export function folded(text: string): string {
  return text.toLowerCase().replace(/[[\]\\~]/g, (char) => equivalents[char] ?? char)
}

export function sameNick(a: string, b: string): boolean {
  return folded(a) === folded(b)
}

function rankOf({ role }: Member): number {
  return role === undefined ? roles.length : roles.indexOf(role)
}

export function byRankAndNick(a: Member, b: Member): number {
  const [left, right] = [a.nick.toLowerCase(), b.nick.toLowerCase()]
  return rankOf(a) - rankOf(b) || (left < right ? -1 : left > right ? 1 : 0)
}

type RankedMember = { member: Member; key: string }

function byNick(a: RankedMember, b: RankedMember): number {
  return a.key < b.key ? -1 : a.key > b.key ? 1 : 0
}

export function rosterView(members: readonly Member[], query: string): RosterView {
  const wanted = folded(query.trim())
  const buckets = new Map<Role | null, RankedMember[]>()
  let shown = 0
  for (const member of members) {
    const key = folded(member.nick)
    if (!key.includes(wanted)) continue
    shown++
    const role = member.role ?? null
    const bucket = buckets.get(role)
    if (bucket === undefined) {
      buckets.set(role, [{ member, key }])
    } else {
      bucket.push({ member, key })
    }
  }
  const order: ReadonlyArray<Role | null> = [...roles, null]
  const groups: Group[] = []
  for (const role of order) {
    const bucket = buckets.get(role)
    if (bucket !== undefined) {
      groups.push({ role, title: role === null ? (buckets.size === 1 ? onlyOne : everyone) : facts[role].group, members: bucket.sort(byNick).map((entry) => entry.member) })
    }
  }
  return { groups, total: members.length, shown }
}

function summaryOf({ total, shown }: RosterView) {
  const count = String(total) + (total === 1 ? " person" : " people")
  return shown === total ? count + " here" : String(shown) + " of " + count
}

const findFrom = 12
export const fine = { heading: 32, member: 28 } as const
export const coarse = { heading: 36, member: 44 } as const

type Row = { readonly kind: "heading"; readonly key: string; readonly title: string; readonly count: number } | { readonly kind: "member"; readonly key: string; readonly member: Member }

function rowsOf(view: RosterView): Row[] {
  return view.groups.flatMap((group): Row[] => [
    { kind: "heading", key: `group-${group.role ?? "none"}`, title: group.title, count: group.members.length },
    ...group.members.map((member): Row => ({ kind: "member", key: `member-${member.nick}`, member })),
  ])
}

export function memberList(members: readonly Member[], query: string, name: string) {
  const view = rosterView(members, query)
  const empty = view.total === 0
    ? `blabbrr is not in ${name} right now, so nobody is listed.`
    : view.shown === 0 ? `Nobody here has “${query.trim()}” in their name.` : ""
  return {
    searchable: view.total > findFrom || query !== "",
    summary: summaryOf(view),
    rows: rowsOf(view),
    empty,
  }
}
