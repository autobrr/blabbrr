export type InvitePart = {
  readonly token: string
  readonly label: string
  readonly secret: boolean
  readonly fromNick: boolean
}

export type InviteSegment = { readonly kind: "text"; readonly text: string } | { readonly kind: "part"; readonly part: InvitePart; readonly value: string }

const known: Readonly<Record<string, Omit<InvitePart, "token">>> = {
  IRCKEY: { label: "IRC key", secret: true, fromNick: false },
  INVITEKEY: { label: "Invite key", secret: true, fromNick: false },
  PASSKEY: { label: "Passkey", secret: true, fromNick: false },
  PID: { label: "Passkey (PID)", secret: true, fromNick: false },
  USERNAME: { label: "Site username", secret: false, fromNick: true },
  SITEUSERNAME: { label: "Site username", secret: false, fromNick: true },
}

export function inviteParts(fill: readonly string[]): readonly InvitePart[] {
  return fill.map((token) => ({ token, ...(known[token] ?? { label: token, secret: true, fromNick: false }) }))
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
