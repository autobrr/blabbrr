import type { Buffer, Message } from "@/protocol"

export type CipherMode = NonNullable<Buffer["cipher"]>

export type BlowfishStep = "save" | "remove" | "exchange"

const keyBytes = 56

const modes: readonly { value: CipherMode; label: string }[] = [
  { value: "cbc", label: "CBC" },
  { value: "ecb", label: "ECB" },
]

export const blowfishLabel = "Blowfish key"

export const blowfishMark = (mode: CipherMode) => `${blowfishLabel} saved, ${mode.toUpperCase()} mode`

export const blowfishTitle = (name: string) => `${blowfishLabel} for ${name}`

export const takesBlowfish = (room: Pick<Buffer, "kind" | "closed">, supported: boolean) => supported && room.kind !== "server" && !room.closed

function bytes(text: string) {
  let count = 0
  for (const letter of text) {
    const point = letter.codePointAt(0) ?? 0
    count += point < 0x80 ? 1 : point < 0x800 ? 2 : point < 0x10000 ? 3 : 4
  }
  return count
}

function prefixed(typed: string): { rest: string; mode: CipherMode | null } {
  const found = /^ *(cbc|ecb):/i.exec(typed)
  const mode = found?.[1]?.toLowerCase()
  return found !== null && (mode === "cbc" || mode === "ecb") ? { rest: typed.slice(found[0].length), mode } : { rest: typed, mode: null }
}

export function blowfishForm(room: Pick<Buffer, "name" | "kind" | "cipher">, typed: string, chosen: CipherMode | null, busy: BlowfishStep | null) {
  const { name, cipher: saved } = room
  const read = prefixed(typed)
  const key = read.rest.replace(/^ +| +$/g, "")
  const mode = read.mode ?? chosen ?? saved ?? "cbc"
  const privateChat = room.kind === "query"
  const error = /[\r\n]/.test(key) ? "A key is one line."
    : mode === "ecb" && bytes(key) > keyBytes ? `A key in ECB mode can be at most ${keyBytes} bytes long.`
      : key === "" && saved !== undefined && mode !== saved ? "Type the key again to change its mode."
        : null
  return {
    status: saved === undefined
      ? `No key is saved. What you send to ${name} is not encrypted.`
      : `A key is saved. What you send to ${name} is encrypted in ${saved.toUpperCase()} mode.`,
    label: blowfishLabel,
    placeholder: saved === undefined ? privateChat ? "The key you both use" : "The key this channel uses" : "Saved. Type a new one to change it.",
    modeLabel: "Mode",
    modes: modes.map((choice) => ({ ...choice, typed: read.mode === null ? typed : `${choice.value}:${read.rest}` })),
    mode,
    modeHint: "Current clients use CBC. Choose ECB when the others cannot read what you send.",
    limits: "Blowfish hides messages from the IRC network, not from this blabbrr server."
      + (privateChat ? "" : " A topic is only encrypted when you set it with /topic+ or change one that already is."),
    error,
    busy: busy !== null,
    save: { label: busy === "save" ? "Saving…" : "Save key", command: busy !== null || error !== null || key === "" ? null : `/setkey ${name} ${mode}:${key}` },
    remove: saved === undefined ? null : { label: busy === "remove" ? "Removing…" : "Remove key", command: busy !== null ? null : `/delkey ${name}` },
    exchange: !privateChat ? null : {
      label: busy === "exchange" ? "Asking…" : saved === undefined ? "Exchange a key" : "Exchange a new key",
      hint: `Asks the client of ${name} to agree on a key. It cannot prove who is on the other side.`,
      command: busy !== null ? null : `/keyx ${name}`,
    },
  }
}

const secrecyTags = {
  plain: { label: "not encrypted", hint: "This arrived unencrypted, although a Blowfish key is saved here." },
  sealed: { label: "not decrypted", hint: "This is encrypted and no saved Blowfish key opens it." },
} as const

export function secrecyTag(message: Pick<Message, "secrecy">) {
  return message.secrecy === undefined ? null : secrecyTags[message.secrecy]
}
