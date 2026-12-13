import type { Member, Moderation, ModerationKind, Role } from "@/protocol"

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

const words: Record<Asked, { readonly title: (nick: string, channel: string) => string; readonly about: (channel: string) => string; readonly act: string; readonly acting: string }> = {
  kick: { title: (nick, channel) => `Kick ${nick} from ${channel}?`, about: () => "They can come back right away.", act: "Kick", acting: "Kicking…" },
  ban: { title: (nick, channel) => `Ban ${nick} from ${channel}?`, about: () => "They cannot come back while the ban is set.", act: "Ban", acting: "Banning…" },
  quiet: { title: (nick, channel) => `Quiet ${nick} in ${channel}?`, about: (channel) => `They stay in ${channel} but cannot talk until you lift it.`, act: "Quiet", acting: "Quieting…" },
}

const unknownReach: Record<Reach, string> = {
  nick: "",
  host: "blabbrr does not know where they connect from yet.",
  account: "blabbrr does not know an account for them. They may not be signed in.",
}

const reaches: Record<Reach, string> = { nick: "Their nick", host: "Where they connect from", account: "Their account" }

export type ModerationDraft = { readonly reach?: Reach | null; readonly kick?: boolean | null; readonly reason?: string }

export function moderationPrompt(kind: Asked, member: Member, channel: string, accountMask: string | undefined, draft: ModerationDraft) {
  const said = words[kind]
  const reach = draft.reach ?? "nick"
  const choices = kind === "kick" ? [] : (["nick", "host", "account"] as const)
    .filter((value) => value !== "account" || accountMask !== undefined)
    .map((value) => ({ value, label: reaches[value], enabled: maskFor(member, value, accountMask) !== null }))
  const mask = kind === "kick" ? null : maskFor(member, reach, accountMask)
  const kick = kind === "ban" ? draft.kick ?? true : undefined
  const reason = kind === "quiet" ? undefined : { label: "Reason", placeholder: "Optional. Everyone in the channel sees it.", limit: 300 }
  const request: Moderation | null = kind !== "kick" && mask === null ? null : {
    kind, nick: member.nick, reach: kind === "kick" ? undefined : reach, kick,
    reason: reason === undefined ? undefined : draft.reason?.trim() || undefined,
  }
  return {
    title: said.title(member.nick, channel), about: said.about(channel), act: said.act, acting: said.acting,
    scope: kind === "kick" ? undefined : {
      label: `${said.act} by`, reach, choices, mask, unknown: unknownReach[reach],
      note: choices.some((choice) => choice.value === "account" && !choice.enabled)
        ? "blabbrr does not know an account for them, so Their account is off." : undefined,
    },
    reason, kick: kick === undefined ? undefined : { checked: kick, label: "Kick them out now too" }, request,
  }
}
