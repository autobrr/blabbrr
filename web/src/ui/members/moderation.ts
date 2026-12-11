import type { Member, ModerationKind, Role } from "@/protocol"

export type Asked = "kick" | "ban" | "quiet"
export type Quick = "op" | "deop" | "voice" | "devoice"

export type Move = { readonly kind: Asked; readonly asks: true; readonly label: string } | { readonly kind: Quick; readonly asks: false; readonly label: string }

const standing: Record<Role, number> = { voice: 1, halfop: 2, op: 3, admin: 4, owner: 5 }

const rankOf = (role: Role | undefined) => (role === undefined ? 0 : standing[role])

const quickLabels: Record<Quick, string> = { op: "Give op", deop: "Take op", voice: "Give voice", devoice: "Take voice" }
const askedLabels: Record<Asked, string> = { quiet: "Quiet…", kick: "Kick…", ban: "Ban…" }

export function movesFor(may: readonly ModerationKind[], mine: Role | undefined, them: Member): readonly (readonly Move[])[] {
  const allowed = (kind: ModerationKind) => may.includes(kind)
  const outranked = rankOf(them.role) > rankOf(mine)
  const quick: Quick[] = []
  if (them.role === "op" ? allowed("deop") && !outranked : allowed("op") && rankOf(them.role) < standing.op) {
    quick.push(them.role === "op" ? "deop" : "op")
  }
  if (them.role === "voice" ? allowed("devoice") && !outranked : allowed("voice") && them.role === undefined) {
    quick.push(them.role === "voice" ? "devoice" : "voice")
  }
  const asked = outranked ? [] : (["quiet", "kick", "ban"] as const).filter(allowed)
  return [quick.map((kind): Move => ({ kind, asks: false, label: quickLabels[kind] })), asked.map((kind): Move => ({ kind, asks: true, label: askedLabels[kind] }))]
}

export type Reach = "nick" | "host" | "account"

export function maskFor(them: Member, reach: Reach, accountMask?: string): string | null {
  switch (reach) {
    case "host":
      return them.host === undefined || them.host === "" ? null : `*!*@${them.host}`
    case "account":
      return accountMask === undefined || them.account === undefined || them.account === "" ? null : `${accountMask}${them.account}`
    case "nick":
      return `${them.nick}!*@*`
  }
}
