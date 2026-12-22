import type { Preset, PresetField } from "@/protocol"
import { fingerprints, pinField } from "./certificates"
import { inviteDraft, inviteParts, inviteSegments, inviteTemplate, partValue } from "./invite"
import type { Wording } from "./wording"

export type Draft = {
  preset: Preset
  fields: Record<string, string>
  tls: boolean
  joinAnnounce: boolean
}

export type Input = {
  kind: "input"
  key: string
  label: string
  required: boolean
  secret: boolean
  placeholder: string
  fallback: string
  hint?: string | undefined
  link?: string | undefined
  parts?: string
}

export type Control = Input
  | { kind: "check"; key: "tls" | "joinAnnounce"; label: string }
  | {
      kind: "invite"
      key: string
      label: string
      hint: string | undefined
      preview: { text: string; marked: boolean; empty: boolean }[]
      inputs: Input[]
      whole: string
    }

const announce = "announce_invite"
const nameKey = "setup-name"
const plain = (name: string) => "field-" + name
const token = (name: string) => "token-" + name
const whole = (name: string) => "whole-" + name

export function initial(preset: Preset): Draft {
  const fields: Record<string, string> = { address: preset.address, "setup-channels": preset.chat.join(", ") }
  for (const field of preset.fields) {
    if (!field.fill.length && field.default !== undefined) fields[plain(field.name)] = field.default
  }
  return { preset, fields, tls: preset.tls, joinAnnounce: false }
}

function segments(field: PresetField, { fields }: Draft) {
  const parts = inviteParts(field.fill)
  const typed = Object.fromEntries(parts.flatMap((part) => {
    const value = fields[token(part.token)]
    return value === undefined ? [] : [[part.token, value]]
  }))
  return inviteSegments(field.default ?? "", parts, (part) => partValue(part, typed, fields[plain("nick")] ?? ""))
}

export function startWhole(draft: Draft, key: string) {
  const field = draft.preset.fields.find((field) => field.name === key)
  if (!field) throw new Error("Unknown invite command")
  return { key: whole(key), value: inviteDraft(segments(field, draft)) }
}

export function request(draft: Draft) {
  const { preset, fields, joinAnnounce, tls } = draft
  const values: Record<string, string> = {}
  const secrets: Record<string, string> = {}
  for (const field of preset.fields) {
    const name = field.name
    if (name === announce && !joinAnnounce) continue
    if (!field.fill.length) {
      const value = fields[plain(name)]
      if (value !== undefined) values[name] = value
      continue
    }
    const typed = fields[whole(name)]?.trim()
    if (typed !== undefined) {
      if (typed) values[name] = typed
      continue
    }
    const filled = inviteTemplate(segments(field, draft))
    if (!filled) continue
    values[name] = filled.command.trim()
    Object.assign(secrets, filled.secrets)
  }
  const { pins } = fingerprints(fields.pinText)
  const typed = preset.address === "" ? fields[nameKey]?.trim() : ""
  return {
    ...(pins.length ? { pins } : {}),
    ...(typed ? { name: typed } : {}),
    preset: preset.id, values, secrets, joinAnnounce, tls,
    address: fields.address ?? "",
    channels: (fields["setup-channels"] ?? "").split(/[\s,]+/).filter(Boolean),
  }
}

export function title(preset: Preset) {
  return preset.address === "" ? "Add another network" : `Connect to ${preset.name}`
}

export function input<K extends string>(key: K, label: string, required: boolean, secret = false, placeholder = ""): Input & { key: K } {
  return { kind: "input", key, label, required, secret, placeholder, fallback: "" }
}

export function panel(draft: Draft, saving: boolean, checkedDay: (day: string) => string, { back, channels }: Wording) {
  const { preset, fields } = draft
  const unlisted = preset.address === ""
  const invites = preset.fields.filter((field) => field.fill.length && field.name !== announce)
  const asked = new Set(invites.filter((field) => fields[whole(field.name)] === undefined).flatMap((field) => field.fill))
  const address = input("address", "Server", true, false, "irc.example.net:6697")
  if (unlisted) address.hint = "Include the port after a colon. The usual port is 6697 with TLS or 6667 without it."
  const server: Control[] = [address, { kind: "check", key: "tls", label: "Encrypt the connection (TLS)" }]
  const pins: Control[] = draft.tls || fields.pinText ? [{ ...input(pinField.key, pinField.label, false), ...pinField }] : []
  const named: Control = {
    ...input(nameKey, "Name (optional)", false, false, "My hiking group"),
    hint: "Only you see this name. Leave it empty to use the server address without the port.",
  }
  const main: Control[] = unlisted ? [...server] : []
  const more: Control[] = []
  const rooms = input("setup-channels", "Channels", false, false, "#channel, #another")
  if (!unlisted) {
    rooms.hint = preset.checked !== undefined && preset.chat.length > 0
      ? `A member checked these on ${checkedDay(preset.checked)}.`
      : channels
  }
  function control(field: PresetField): Control {
    const { name, label, help, secret, fill } = field
    const required = field.required || name === announce
    if (!fill.length) return { ...input(plain(name), label, required, secret, unlisted && name === "nick" ? "yournick" : ""), hint: help }
    if (fields[whole(name)] !== undefined) {
      return { ...input(whole(name), label, required, secret), hint: help, parts: "Fill in the parts instead" }
    }
    const inputs = inviteParts(fill)
      .filter((part) => name !== announce || !asked.has(part.token))
      .map((part) => ({
        ...input(token(part.token), part.label, required, part.secret),
        fallback: part.fromNick ? fields[plain("nick")] ?? "" : "",
        link: part.secret ? preset.keyPage : undefined,
      }))
    const preview = segments(field, draft).map((segment) => segment.kind === "text"
      ? { text: segment.text, marked: false, empty: false }
      : {
          text: segment.value === "" ? segment.part.label : segment.part.secret ? "••••••" : segment.value,
          marked: true, empty: segment.value === "",
        })
    return { kind: "invite", key: name, label, hint: help, preview, inputs, whole: "Type the whole command instead" }
  }
  for (const field of preset.fields) {
    if (!field.fill.length && field.name !== announce) (field.required ? main : more).push(control(field))
  }
  main.push(rooms, ...invites.map(control))
  if (unlisted) main.push(named)
  else more.push(...server)
  more.push(...pins)
  if (preset.announce.length) {
    more.push({ kind: "check", key: "joinAnnounce", label: `Also join ${preset.announce.join(", ")}, muted. These are bot feeds, not chat.` })
  }
  const extra = preset.fields.find((field) => field.name === announce)
  if (draft.joinAnnounce && extra) more.push(control(extra))
  const missing = [...main, ...more]
    .flatMap((item) => item.kind === "check" ? [] : item.kind === "input" ? [item] : item.inputs)
    .find((field) => field.required && (fields[field.key] ?? field.fallback) === "")
  const pinError = !draft.tls && fields.pinText?.trim()
    ? { field: unlisted ? pinField.key : "tls", reason: "Remove the certificate fingerprints before turning off TLS." }
    : fingerprints(fields.pinText).invalid
  return {
    main, more, keepOpen: unlisted && !!fields.pinText, title: title(preset), summary: "More options", back,
    action: saving ? "Connecting" : unlisted ? "Connect" : title(preset),
    invalid: missing ? { field: missing.key, reason: `${missing.label} is required` } : pinError,
    hint: invites.some((field) => field.name !== "once_command")
      ? "blabbrr signs in, sends the invite command and joins the channels for you, and does it again after every reconnect."
      : "blabbrr signs in and joins the channels for you, and does it again after every reconnect.",
  }
}
