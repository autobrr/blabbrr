import { UntrustedCertificate, type SojuNetwork, type SojuReview } from "@/protocol"

import { trustLabel, verifyCertificate } from "./certificates"
import { input, type Input } from "./networkSetup"
import { start, type Draft as SetupDraft } from "./sojuSetup"
import type { Wording } from "./wording"

type Room = SojuReview["targets"][number]["channels"][number]
type Fields = Record<string, string>

export type Draft = { review: SojuReview; fields: Fields }

type Control = Input
  | { kind: "check"; key: string; label: string; checked: boolean }
  | { kind: "choice"; key: string; label: string; value: string; checked: boolean }
  | { kind: "hint"; key: string; text: string }

const certificateWarning = (address: string, pin: string) =>
  `The TLS certificate for ${address} is not trusted.\nSHA-256 fingerprint\n${pin}`
const hint = (key: string, text: string): Control => ({ kind: "hint", key, text })
const login = "login"
const channels = "channels"
const confirm = "confirm"
const match = "match"

export function networksOf(networks: readonly SojuNetwork[]): SetupDraft {
  return start("older", networks.map((network) => ({
    soju: network.id ?? "", network: network.network ?? 0, name: network.name, state: network.state, address: network.host, nick: network.nick,
    direct: network.direct, added: network.added, history: network.history, tls: false, username: "", realname: "",
    paused: false, complete: false, channels: [], templates: [],
  })))
}

export function initial(review: SojuReview): Draft {
  const only = review.targets.length === 1 ? review.targets[0] : undefined
  return {
    review,
    fields: {
      "direct-stage": only ? login : match,
      "direct-target": only ? String(only.id) : "",
      "direct-address": review.address,
      "direct-tls": review.tls ? "yes" : "",
      "direct-nick": review.nick,
      "direct-user": review.username,
      "direct-realname": review.realname,
    },
  }
}

function destination({ review, fields }: Draft) {
  return review.targets.find((target) => String(target.id) === fields["direct-target"])
}

function roomLabel(room: Room) {
  const state = { joined: "", disconnected: "Disconnected", parted: "Parted", history: "Only in blabbrr", unknown: "Unknown" }[room.state]
  const details = [state, room.detached && "Detached", room.hidden && "Hidden"].filter(Boolean)
  return [room.name, ...details].join(" · ")
}

const checked = (fields: Fields, key: string, fallback = false) => (fields[key] ?? (fallback ? "yes" : "")) === "yes"
const joinKey = (name: string) => "direct-join-" + name
const channelKey = (name: string) => "direct-key-" + name
const inviteKey = (i: number) => `direct-invite-${i}`
const maxInvites = 32

function joining(draft: Draft) {
  const { fields } = draft
  const known = (destination(draft)?.channels ?? []).filter((room) => checked(fields, joinKey(room.name), room.join))
  const extra = (fields["direct-extra"] ?? "").split(/[,\s]+/).filter(Boolean)
  return [...known.map((room) => room.name), ...extra]
}

function invites(fields: Fields) {
  const values: string[] = []
  for (let i = 0; i < maxInvites; i++) {
    const value = fields[inviteKey(i)]?.trim()
    if (value) values.push(value)
  }
  return values
}

function channelFields(draft: Draft, names: string[], controls: Control[], examples: string | undefined) {
  const { fields, review } = draft
  for (const room of destination(draft)?.channels ?? []) {
    const key = joinKey(room.name)
    controls.push({ kind: "check", label: roomLabel(room), key, checked: checked(fields, key, room.join) })
  }
  controls.push({ ...input("direct-extra", "Other channels", false, false, "#help, #chat"), hint: "Separate channel names with commas or spaces." })
  if (names.length) {
    const keys = checked(fields, "direct-keys")
    controls.push({ kind: "check", key: "direct-keys", label: "Enter channel keys", checked: keys })
    if (keys) {
      for (const name of new Set(names)) controls.push(input(channelKey(name), "Key for " + name, false, true))
    }
  }
  if (examples && review.templates.length && fields["direct-address"]?.trim() === review.address) {
    controls.push(hint("templates", examples + "\n" + review.templates.join("\n")))
  }
  let count = 1
  for (let i = 0; i < maxInvites; i++) if (fields[inviteKey(i)]) count = Math.min(i + 2, maxInvites)
  for (let i = 0; i < count; i++) {
    controls.push({ ...input(inviteKey(i), `Invite command ${i + 1}`, false, true, "Bot message"),
      hint: i === 0 ? "Optional. blabbrr sends each command after signing in, including on reconnect." : undefined })
  }
}

export function refused(draft: Draft, pin: string): Draft {
  const { fields, review } = draft
  return { review, fields: {
    ...fields, "direct-stage": "certificate", "direct-certificate": pin,
    "direct-pins": request(draft).pins?.join(" ") ?? "",
  } }
}

export function step(draft: Draft, stage: string): Draft {
  if (stage === match) return initial(draft.review)
  const fields: Fields = { ...draft.fields, "direct-stage": stage }
  if (stage === "trust") return { review: draft.review, fields }
  delete fields["direct-certificate"]
  delete fields["direct-pins"]
  if (draft.fields["direct-stage"] !== "certificate" && draft.fields["direct-stage"] !== "trust") {
    fields["direct-backup"] = ""
    fields["direct-paused"] = ""
  }
  return { review: draft.review, fields }
}

export const backLabel = (previous: string) => previous ? "Back" : "Back to networks"

export function header(draft: Draft) {
  switch (draft.fields["direct-stage"] ?? match) {
    case login: return { title: "Connect directly to " + draft.review.name, previous: draft.review.targets.length > 1 ? match : "" }
    case channels: return { title: "Channels and invites", previous: login }
    case "certificate": return { title: "Certificate not trusted", previous: confirm }
    case "trust": return { title: trustLabel, previous: confirm }
    case confirm: return { title: "Move to direct IRC", previous: channels }
    default: return { title: "Choose the connection to replace", previous: "" }
  }
}

export function panel(draft: Draft, working: boolean, { invites: examples }: Pick<Wording, "invites">) {
  const { fields, review } = draft
  const target = destination(draft)
  const controls: Control[] = []
  const stage = target ? fields["direct-stage"] : match
  const names = joining(draft)
  const { title, previous } = header(draft)
  let next = ""
  let action: string
  let issue = ""

  if (stage === match) {
    controls.push(hint("choice", "More than one blabbrr connection uses this soju network. Only the connection you choose will change."))
    for (const option of review.targets) {
      controls.push({ kind: "choice", key: `direct-choice-${option.id}`, value: String(option.id), label: option.name, checked: target?.id === option.id })
    }
    action = "Review connection"
    next = login
  } else if (stage === login) {
    controls.push(
      hint("history", target?.id
        ? `Keep the conversations and read positions in ${target.name}. Earlier messages stored only in soju stay there.`
        : `Add ${target?.name} to blabbrr. This connects to IRC without copying history from soju.`),
      input("direct-address", "IRC server", true, false, "irc.example.org:6697"),
      { kind: "check", key: "direct-tls", label: "Encrypt the connection (TLS)", checked: checked(fields, "direct-tls") },
    )
    if (!checked(fields, "direct-tls")) controls.push(hint("plaintext", "Without TLS, people on the network may be able to read passwords and chat."))
    controls.push(
      input("direct-nick", "Nick", true),
      { ...input("direct-user", "IRC username", false), hint: "Leave blank to use your nick." },
      input("direct-realname", "Real name", false),
      hint("credentials", "Use the IRC network’s login. Leave both SASL fields blank if you don’t use SASL. Your soju password stays with soju."),
      input("direct-account", "SASL account", false),
      input("direct-password", "SASL password", false, true),
      input("direct-pass", "Server password", false, true),
    )
    if (!fields["direct-address"]?.trim() || !fields["direct-nick"]?.trim()) issue = "Enter the IRC server and your nick."
    else if (Boolean(fields["direct-account"]?.trim()) !== Boolean(fields["direct-password"])) issue = "Enter both SASL fields or leave both blank."
    next = channels
    action = "Choose channels"
  } else if (stage === channels) {
    controls.push(hint("channels", review.complete
      ? "Check the channels to join on every connection. soju doesn’t share channel keys or invite commands."
      : "soju couldn’t confirm the whole list. Check the channels and add any that are missing, along with their keys and invites."))
    channelFields(draft, names, controls, examples)
    if (names.some((name) => !/^[#&!+][^,:\s]+$/.test(name))) issue = "Use channel names such as #help."
    else if (new Set(names.map((name) => name.toLowerCase())).size !== names.length) issue = "Choose each channel only once."
    else if (invites(fields).some((command) => !/^\S+ .+/.test(command))) issue = "An invite needs a bot nick followed by a message."
    next = confirm
    action = "Review switch"
  } else if (stage === "certificate" || stage === "trust") {
    const address = fields["direct-address"]?.trim() ?? ""
    const pin = fields["direct-certificate"] ?? ""
    if (stage === "certificate") {
      controls.push(hint("certificate", certificateWarning(address, pin)))
      action = trustLabel
      next = "trust"
    } else {
      controls.push(hint("certificate", verifyCertificate(address, pin)),
        hint("retry", "Only this network will use the fingerprint."))
      action = working ? "Checking connection…" : "Trust and retry"
    }
  } else {
    const destination = fields["direct-address"]?.trim()
    const count = invites(fields).length
    controls.push(
      hint("destination", `${target?.name} will connect to ${destination} as ${fields["direct-nick"]?.trim()} ${checked(fields, "direct-tls") ? "with TLS" : "without TLS"}.`),
      hint("joins", names.length ? "Join " + names.join(", ") : "Connect without joining any channels."),
      hint("secrets", count ? `Send ${count} invite ${count === 1 ? "command" : "commands"} after signing in.` : "Send no invite commands."),
      hint("failure", "Pause only this network in soju to avoid a nick conflict. You may miss messages during the switch. blabbrr saves the new connection once login and all joins succeed. If they fail, resume the network in soju."),
      { kind: "check", key: "direct-backup", label: "I backed up blabbrr", checked: checked(fields, "direct-backup") },
      { kind: "check", key: "direct-paused", label: "I paused this network in soju", checked: checked(fields, "direct-paused") },
    )
    action = working ? "Checking connection…" : "Connect and switch"
  }
  const back = backLabel(previous)
  const confirmed = (stage !== confirm && stage !== "trust") || (checked(fields, "direct-backup") && checked(fields, "direct-paused"))
  return { title, back, previous, next, controls, action, issue, disabled: working || !target || !confirmed || Boolean(issue) }
}

export function request(draft: Draft) {
  const { review, fields } = draft
  const target = destination(draft)
  const trust = fields["direct-stage"] === "trust"
  if (!target || (!trust && fields["direct-stage"] !== confirm) || panel(draft, false, {}).disabled) throw new Error("Review the switch first.")
  const pin = fields["direct-certificate"]
  if (trust && (!pin || !checked(fields, "direct-tls"))) throw new Error("Review the certificate first.")
  return {
    ...(trust && pin ? { pins: [...(fields["direct-pins"] ?? "").split(" ").filter(Boolean), pin] } : {}),
    token: review.token, target: target.id,
    address: fields["direct-address"]?.trim() ?? "", tls: checked(fields, "direct-tls"),
    nick: fields["direct-nick"]?.trim() ?? "", username: fields["direct-user"]?.trim() ?? "", realname: fields["direct-realname"]?.trim() ?? "",
    account: fields["direct-account"]?.trim() ?? "", accountPassword: fields["direct-password"] ?? "", serverPassword: fields["direct-pass"] ?? "",
    channels: joining(draft).map((name) => ({ name, key: checked(fields, "direct-keys") ? fields[channelKey(name)] ?? "" : "" })),
    inviteCommands: invites(fields), backedUp: checked(fields, "direct-backup"), paused: checked(fields, "direct-paused"),
  }
}

export async function submit(draft: Draft, move: (body: ReturnType<typeof request>) => Promise<{ name: string }>) {
  try {
    return { note: success((await move(request(draft))).name) }
  } catch (error) {
    if (error instanceof UntrustedCertificate) return { draft: refused(draft, error.fingerprint) }
    throw error
  }
}

export const success = (name: string) => name + " is connected directly to IRC"
