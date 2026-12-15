export type InvitePart = {
  readonly token: string
  readonly name: string
  readonly label: string
  readonly secret: boolean
  readonly fromNick: boolean
}

export type InviteSegment = { readonly kind: "text"; readonly text: string } | { readonly kind: "part"; readonly part: InvitePart; readonly value: string }

const known: Readonly<Record<string, Omit<InvitePart, "token">>> = {
  IRCKEY: { name: "irc_key", label: "IRC key", secret: true, fromNick: false },
  INVITEKEY: { name: "invite_key", label: "Invite key", secret: true, fromNick: false },
  PASSKEY: { name: "passkey", label: "Passkey", secret: true, fromNick: false },
  PID: { name: "pid", label: "Passkey (PID)", secret: true, fromNick: false },
  USERNAME: { name: "username", label: "Site username", secret: false, fromNick: true },
  SITEUSERNAME: { name: "username", label: "Site username", secret: false, fromNick: true },
}

export function inviteParts(fill: readonly string[]): readonly InvitePart[] {
  return fill.map((token) => ({ token, ...(known[token] ?? { name: "key_" + token.toLowerCase().replace(/[^a-z0-9]/g, "_").slice(0, 28), label: token, secret: true, fromNick: false }) }))
}

const reference = /\$\{secret:([^}]*)\}/g

export const secretReference = (name: string) => "${secret:" + name + "}"
export const validSecretName = (name: string) => /^[a-z][a-z0-9_]{0,31}$/.test(name)

export function secretReferences(template: string): string[] {
  return [...new Set([...template.matchAll(reference)].map((match) => match[1] ?? ""))]
}

export function secretLabel(name: string): string {
  return Object.values(known).find((part) => part.secret && part.name === name)?.label ?? name
}

export function inviteTemplate(segments: readonly InviteSegment[]): { command: string; secrets: Record<string, string> } | null {
  const secrets: Record<string, string> = {}
  let command = ""
  for (const segment of segments) {
    if (segment.kind === "text") {
      command += segment.text
      continue
    }
    if (segment.value === "") return null
    if (!segment.part.secret) {
      command += segment.value
      continue
    }
    secrets[segment.part.name] = segment.value
    command += secretReference(segment.part.name)
  }
  return { command, secrets }
}

export function partValue(part: InvitePart, typed: Readonly<Record<string, string>>, nick: string): string {
  return typed[part.token] ?? (part.fromNick ? nick : "")
}

export function inviteSegments(template: string, parts: readonly InvitePart[], value: (part: InvitePart) => string): readonly InviteSegment[] {
  return template
    .split(/(\s+)/)
    .filter((piece) => piece !== "")
    .map((piece) => {
      const part = parts.find((candidate) => candidate.token === piece)
      return part === undefined ? { kind: "text", text: piece } : { kind: "part", part, value: value(part).trim() }
    })
}

export function inviteCommand(segments: readonly InviteSegment[]): string | null {
  let command = ""
  for (const segment of segments) {
    if (segment.kind === "part" && segment.value === "") {
      return null
    }
    command += segment.kind === "text" ? segment.text : segment.value
  }
  return command
}

export function inviteDraft(segments: readonly InviteSegment[]): string {
  return segments.map((segment) => (segment.kind === "text" ? segment.text : segment.value === "" ? segment.part.token : segment.value)).join("")
}
