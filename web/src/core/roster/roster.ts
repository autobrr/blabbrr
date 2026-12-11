import { roles, type Member, type Role } from "@/protocol"

export type RoleMark = { readonly symbol: string; readonly title: string }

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

const facts: Record<Role, RoleMark & { readonly group: string }> = {
  owner: { symbol: "~", title: "Owner", group: "Owners" },
  admin: { symbol: "&", title: "Admin", group: "Admins" },
  op: { symbol: "@", title: "Operator", group: "Operators" },
  halfop: { symbol: "%", title: "Half-operator", group: "Half-operators" },
  voice: { symbol: "+", title: "Voiced", group: "Voiced" },
}

const everyone = "Everyone else"
const onlyOne = "Members"

export function roleMark(role: Role | undefined): RoleMark | null {
  if (role === undefined) {
    return null
  }
  const { symbol, title } = facts[role]
  return { symbol, title }
}

export function folded(text: string): string {
  return text.toLowerCase().replace(/[[\]\\~]/g, (char) => ({ "[": "{", "]": "}", "\\": "|", "~": "^" })[char] ?? char)
}

export function sameNick(a: string, b: string): boolean {
  return folded(a) === folded(b)
}

function byNick(a: Member, b: Member): number {
  const left = folded(a.nick)
  const right = folded(b.nick)
  return left < right ? -1 : left > right ? 1 : 0
}

export function rosterView(members: readonly Member[], query: string): RosterView {
  const wanted = folded(query.trim())
  const shown = wanted === "" ? members : members.filter((member) => folded(member.nick).includes(wanted))
  const buckets = new Map<Role | null, Member[]>()
  for (const member of shown) {
    const role = member.role ?? null
    const bucket = buckets.get(role)
    if (bucket === undefined) {
      buckets.set(role, [member])
    } else {
      bucket.push(member)
    }
  }
  const order: ReadonlyArray<Role | null> = [...roles, null]
  const groups: Group[] = []
  for (const role of order) {
    const bucket = buckets.get(role)
    if (bucket !== undefined) {
      groups.push({ role, title: role === null ? (buckets.size === 1 ? onlyOne : everyone) : facts[role].group, members: bucket.sort(byNick) })
    }
  }
  return { groups, total: members.length, shown: shown.length }
}
