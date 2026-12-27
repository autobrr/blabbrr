import type { MovePlan, NetworkId, SojuMove, SojuOffer } from "@/protocol"
import { sojuJobActive, sojuMoveActive } from "@/protocol"

import { fingerprints, pinField, trustLabel, verifyCertificate } from "./certificates"
import { input, type Input } from "./networkSetup"
import { countNetworks, importedNetworks, moveLabels, oldMessages, openReason, type SojuJobs, type SojuMoves } from "./soju"
import { sojuTitle } from "./trackerPicker"
import type { Wording } from "./wording"

type Fields = Record<string, string>
type Room = SojuOffer["channels"][number]
type Source = "setup" | "older" | "retry"
type Offer = SojuOffer & { added?: boolean }
export type Draft = { source: Source; offers: Offer[]; fields: Fields }

export type MoveChoice = {
  network: NetworkId; address: string; tls: boolean; pins?: string[]; nick: string; username: string; realname: string
  account: string; accountPassword: string; serverPassword: string; inviteCommands: string[]
  channels: { name: string; key?: string; without?: boolean }[]; oldMessages: boolean
}
export type SojuChoice = MoveChoice & { soju: string }
type Attempt = Pick<MoveChoice, "address" | "tls" | "nick" | "username" | "realname" | "account" | "oldMessages"> & { readonly pins?: readonly string[] | undefined; readonly channels: readonly string[] }

export type Control = (Input
  | { kind: "check"; key: string; label: string; checked: boolean; hint: string }
  | { kind: "hint" | "certificate"; key: string; text: string }) & { nested?: true }

export type Section = { key: string; label: string; open: boolean; controls: Control[] }

const way = "soju-way"
const history = "soju-history"
const maxInvites = 32
const pick = "pick"
const connection = "connection"
const channels = "channels"
const untrusted = "untrusted"
const trust = "trust"
const keys = "keys"
const extra = "extra"

const keyOf = (row: number, name: string) => `soju-${row}-${name}`
const inviteKey = (row: number, index: number) => keyOf(row, `invite-${index}`)
const on = (fields: Fields, key: string, fallback = false) => (fields[key] ?? (fallback ? "yes" : "")) === "yes"
const typed = (fields: Fields, key: string) => fields[key]?.trim() ?? ""
const check = (key: string, label: string, checked: boolean, hint = ""): Control => ({ kind: "check", key, label, checked, hint })
const hint = (key: string, text: string): Control => ({ kind: "hint", key, text })

function fieldsOf(offer: Offer, row: number): Fields {
  const { address, tls, nick, username, realname, account = "" } = offer
  const values: Fields = { address, tls: tls ? "yes" : "", nick, username, realname, account }
  if (!offer.complete || offer.channels.some((room) => room.join && lacks(room))) values[channels] = "yes"
  if (!address || !nick) values[connection] = "yes"
  return Object.fromEntries(Object.entries(values).map(([name, value]) => [keyOf(row, name), value]))
}

const lacks = (room: Room) => room.inviteOnly || room.key === "unknown"

export function start(source: Source, offers: Offer[]): Draft {
  return { source, offers, fields: Object.assign({ [way]: source === "retry" ? "move" : "keep", [history]: "yes" }, ...offers.map(fieldsOf)) as Fields }
}

export const initial = (offers: SojuOffer[]) => start("setup", offers)

export function tryAgain(plan: MovePlan, move: SojuMove | undefined, attempt: Attempt | undefined): Draft {
  const draft = start("retry", [{ ...plan, soju: "", state: "connected" }])
  const { fields } = draft
  const set = (name: string, value: string) => { fields[keyOf(0, name)] = value }
  if (attempt) {
    for (const name of ["address", "nick", "username", "realname", "account"] as const) set(name, attempt[name])
    set("tls", attempt.tls ? "yes" : "")
    set(pinField.key, attempt.pins?.join(" ") ?? "")
    fields[history] = attempt.oldMessages ? "yes" : ""
    const known = plan.channels.map((room) => room.name)
    for (const name of known) set("join-" + name, attempt.channels.includes(name) ? "yes" : "")
    set(extra, attempt.channels.filter((name) => !known.includes(name)).join(", "))
  }
  if (move?.untrusted) set(untrusted, move.untrusted)
  return draft
}

export type Status = { jobs: SojuJobs; moves: SojuMoves; bringsHistory: boolean }

const moving = ({ fields }: Draft) => fields[way] === "move"
const added = (offer: Offer) => offer.network !== 0 || offer.added === true

function selectable(draft: Draft, offer: Offer, { moves }: Pick<Status, "moves">) {
  if (offer.direct || offer.through !== undefined) return false
  if (!moving(draft)) return !added(offer)
  const move = moves.get(offer.network)
  return draft.source === "retry" || !(move && sojuMoveActive(move))
}

function chosen(draft: Draft, row: number, status: Pick<Status, "moves">) {
  const offer = draft.offers[row]
  if (!offer || !selectable(draft, offer, status)) return false
  const first = offer.soju === "" || draft.offers.findIndex(({ soju }) => soju === offer.soju) === row
  return on(draft.fields, keyOf(row, pick), first)
}

function statusText(draft: Draft, offer: Offer, { moves }: Status) {
  if (offer.direct) return "Connected directly in blabbrr"
  if (offer.through !== undefined) return `Already using soju in blabbrr through ${offer.through}`
  const move = moves.get(offer.network)
  if (move && sojuMoveActive(move)) return moveLabels[move.state]
  if (draft.source !== "retry" && added(offer)) return "Already using soju in blabbrr"
  return draft.source !== "retry" && offer.state !== "connected" ? "soju is not connected to it right now" : ""
}

const accountInDetails = (offer: Offer) => offer.login === "none" || (offer.login !== "certificate" && Boolean(offer.account))

function accountText(draft: Draft, offer: Offer, row: number, edited: boolean) {
  if (edited && (!accountInDetails(offer) || on(draft.fields, keyOf(row, connection)))) return ""
  const name = edited ? typed(draft.fields, keyOf(row, "account")) : offer.account
  return name ? `IRC account ${name}` : ""
}

function detailText(draft: Draft, offer: Offer, row: number, edited: boolean) {
  if (draft.source === "older") return offer.address
  const count = offer.channels.filter((room) => room.state === "joined" || room.state === "disconnected").length
  return [
    offer.address,
    offer.complete && (count === 1 ? "1 channel" : `${count} channels`),
    offer.tls ? "TLS" : "No TLS",
    accountText(draft, offer, row, edited),
  ].filter(Boolean).join(" · ")
}

const joins = ({ fields }: Draft, row: number, room: Room) => on(fields, keyOf(row, "join-" + room.name), room.join)

function extras({ fields }: Draft, row: number) {
  return typed(fields, keyOf(row, extra)).split(/[,\s]+/).filter(Boolean)
}

function invites({ fields }: Draft, row: number) {
  return Array.from({ length: maxInvites }, (_, index) => typed(fields, inviteKey(row, index))).filter(Boolean)
}

function wanting(draft: Draft, row: number, room: Room) {
  if (!joins(draft, row, room)) return ""
  if (room.inviteOnly && invites(draft, row).length === 0) return `${room.name} needs an invite command, or your OK to move without it.`
  if (room.key === "unknown" && !typed(draft.fields, keyOf(row, "key-" + room.name))) return `${room.name} needs its key, or your OK to move without it.`
  return ""
}

const accountInput = (offer: Offer, row: number) => input(keyOf(row, "account"), "IRC account", offer.login === "certificate")
const passwordInput = (offer: Offer, row: number) => input(keyOf(row, "password"), "IRC password", offer.login === "certificate", true)

function credentials(offer: Offer, row: number): Control[] {
  return [
    ...(offer.login === "certificate" ? [hint(keyOf(row, "certificate-login"), "This network uses a client certificate. Enter an IRC account and password to move it, or keep using soju.")] : []),
    ...(accountInDetails(offer) ? [] : [accountInput(offer, row)]),
    passwordInput(offer, row),
  ]
}

function connectionControls({ offers, fields }: Draft, row: number): Control[] {
  const offer = offers[row]
  const tls = on(fields, keyOf(row, "tls"))
  return [
    input(keyOf(row, "address"), "IRC server", true, false, "irc.example.org:6697"),
    check(keyOf(row, "tls"), "Encrypt the connection (TLS)", tls, tls ? "" : "Without TLS, people on the network may be able to read passwords and chat."),
    input(keyOf(row, "nick"), "Nick", true),
    { ...input(keyOf(row, "username"), "IRC username", false), hint: "Leave blank to use your nick." },
    input(keyOf(row, "realname"), "Real name", false),
    ...(offer && accountInDetails(offer) ? [accountInput(offer, row)] : []),
    ...(offer?.login === "none" ? [passwordInput(offer, row)] : []),
    input(keyOf(row, "server-password"), "Server password", false, true),
    ...(tls || typed(fields, keyOf(row, pinField.key)) ? [{ ...input(keyOf(row, pinField.key), pinField.label, false, false, pinField.placeholder), hint: pinField.hint }] : []),
  ]
}

function roomLabel(room: Room) {
  const state = { joined: "", disconnected: "Disconnected", parted: "Parted", history: "Only in blabbrr", unknown: "Unknown" }[room.state]
  return [room.name, state, room.detached && "Detached", room.hidden && "Hidden"].filter(Boolean).join(" · ")
}

const accessText = (room: Room) => [room.inviteOnly && "Invite only", room.key === "known" && "soju has the key"].filter(Boolean).join(" · ")

function channelControls(draft: Draft, row: number, examples: string | undefined): Control[] {
  const { fields, offers } = draft
  const offer = offers[row]
  if (!offer) return []
  const controls: Control[] = []
  if (!offer.complete) {
    controls.push(hint(keyOf(row, "incomplete"), "soju couldn’t confirm the whole list. Check the channels and add any that are missing, along with their keys and invites."))
  }
  const more = on(fields, keyOf(row, keys))
  const optional: string[] = []
  for (const room of offer.channels) {
    const joined = joins(draft, row, room)
    controls.push(check(keyOf(row, "join-" + room.name), roomLabel(room), joined, joined ? accessText(room) : ""))
    if (!joined) continue
    const consent = keyOf(row, "without-" + room.name)
    const need = wanting(draft, row, room)
    if (room.key === "unknown") controls.push({ ...input(keyOf(row, "key-" + room.name), `Channel key for ${room.name}`, false, true), nested: true })
    else if (room.key === "none" && !room.checked) optional.push(room.name)
    if (need || on(fields, consent)) controls.push({ ...check(consent, `Move even if I can’t join ${room.name}`, on(fields, consent)), nested: true })
  }
  controls.push({ ...input(keyOf(row, extra), "Other channels", false, false, "#help, #chat"), hint: "Separate channel names with commas or spaces." })
  optional.push(...extras(draft, row))
  if (optional.length > 0) {
    controls.push(check(keyOf(row, keys), "Enter channel keys", more))
    if (more) for (const name of new Set(optional)) controls.push({ ...input(keyOf(row, "key-" + name), `Channel key for ${name}`, false, true), nested: true })
  }
  if (examples && offer.templates.length > 0 && typed(fields, keyOf(row, "address")) === offer.address) {
    controls.push(hint(keyOf(row, "templates"), examples + "\n" + offer.templates.join("\n")))
  }
  const invited = offer.channels.some((room) => room.inviteOnly && joins(draft, row, room))
  let shown = 1
  for (let index = 0; index < maxInvites; index++) if (typed(fields, inviteKey(row, index))) shown = Math.min(index + 2, maxInvites)
  for (let index = 0; index < shown; index++) {
    controls.push({ ...input(inviteKey(row, index), index === 0 ? "Invite command" : `Invite command ${index + 1}`, false, true, "ChanServ INVITE #help"),
      hint: index === 0 ? (invited ? "" : "Optional. ") + inviteHint : undefined })
  }
  return controls
}

function certificateControls({ fields }: Draft, row: number): Control[] {
  const pin = typed(fields, keyOf(row, untrusted))
  if (!pin || !on(fields, keyOf(row, "tls"))) return []
  return [
    { kind: "certificate", key: keyOf(row, untrusted), text: verifyCertificate(typed(fields, keyOf(row, "address")), pin) },
    check(keyOf(row, trust), trustLabel, on(fields, keyOf(row, trust))),
  ]
}

type Issue = { field: string; section: string; reason: string }

function issueOf(draft: Draft, row: number): Issue | null {
  const { fields, offers } = draft
  const offer = offers[row]
  if (!offer) return null
  const value = (name: string) => typed(fields, keyOf(row, name))
  const inConnection = (field: string, reason: string): Issue => ({ field: keyOf(row, field), section: keyOf(row, connection), reason })
  const inChannels = (field: string, reason: string): Issue => ({ field: keyOf(row, field), section: keyOf(row, channels), reason })
  if (!value("address")) return inConnection("address", "Enter the IRC server.")
  if (!value("nick")) return inConnection("nick", "Enter your nick.")
  const pins = fingerprints(fields[keyOf(row, pinField.key)])
  if (pins.pins.length > 0 && !on(fields, keyOf(row, "tls"))) return inConnection("tls", "Remove the certificate fingerprints before turning off TLS.")
  if (pins.invalid) return inConnection(pinField.key, pins.invalid.reason)
  const account = value("account")
  const password = fields[keyOf(row, "password")] ?? ""
  const section = offer.login === "none" ? keyOf(row, connection) : ""
  const accountSection = accountInDetails(offer) ? keyOf(row, connection) : ""
  if (offer.login === "certificate" && !(account && password)) {
    return { field: keyOf(row, account ? "password" : "account"), section, reason: "Enter an IRC account and password to move it, or keep using soju." }
  }
  if (account && !password) return { field: keyOf(row, "password"), section, reason: "Enter the IRC password, or clear the IRC account." }
  if (!account && password) return { field: keyOf(row, "account"), section: accountSection, reason: "Enter the IRC account, or clear the IRC password." }
  for (const room of offer.channels) {
    const reason = wanting(draft, row, room)
    if (reason && !on(fields, keyOf(row, "without-" + room.name))) {
      const wantsInvite = room.inviteOnly && invites(draft, row).length === 0
      return inChannels((wantsInvite ? "without-" : "key-") + room.name, reason)
    }
  }
  const others = extras(draft, row)
  if (others.some((name) => !/^[#&!+][^,:\s]+$/.test(name))) return inChannels(extra, "Use channel names such as #help.")
  const names = [...offer.channels.filter((room) => joins(draft, row, room)).map((room) => room.name), ...others].map((name) => name.toLowerCase())
  if (new Set(names).size !== names.length) return inChannels(extra, "Choose each channel only once.")
  for (let index = 0; index < maxInvites; index++) {
    const command = typed(fields, inviteKey(row, index))
    if (command && !/^\S+ .+/.test(command)) return inChannels(`invite-${index}`, "An invite needs a bot nick followed by a message.")
  }
  return null
}

const wayLabels = { keep: "Keep using soju", move: "Move to blabbrr" }
const keepHint = "blabbrr connects through soju. You can move these networks later."
const moveHint = "blabbrr pauses each network in soju and connects to IRC directly. Other devices using soju will see it offline. Your soju account and messages stay there."
const passwordHint = "Use each network’s IRC password. Your soju password only signs you in to soju."
const inviteHint = "Enter the bot’s nick and message. blabbrr sends this after each sign-in."
const historyHere = "blabbrr already has the old messages."
const memoryHint = "Old messages aren’t available. This soju server keeps them only in memory."
const offlineHint = "A server admin can add old messages with blabbrr import-soju while blabbrr is stopped."

function historyChoice(draft: Draft, status: Status, picked: readonly number[]) {
  const { offers, fields } = draft
  if (!status.bringsHistory) return { history: null, historyNote: "" }
  const fresh = offers.filter((offer) => !offer.direct && offer.through === undefined)
  if (fresh.length > 0 && fresh.every((offer) => offer.history === "memory")) return { history: null, historyNote: memoryHint }
  const done = picked.flatMap((row) => {
    const job = status.jobs.get(offers[row]?.network ?? 0)
    return job?.state === "done" ? [{ row, whole: !job.partial }] : []
  })
  const relevant = picked.some((row) => (offers[row]?.history === "available" && !done.some((each) => each.row === row)) || draft.source === "older")
  if (!relevant && picked.length > 0) return { history: null, historyNote: done.length === picked.length && done.every((each) => each.whole) ? historyHere : "" }
  if (!fresh.some((offer) => moving(draft) || !added(offer))) return { history: null, historyNote: "" }
  const checked = on(fields, history)
  const catchUp = !checked && moving(draft) ? "A few recent messages may still appear as blabbrr catches up." : ""
  return {
    history: { key: history, label: oldMessages.label, hint: checked ? oldMessages.hint : catchUp, checked },
    historyNote: "",
  }
}

export function panel(draft: Draft, status: Status, working: boolean, { back, invites: examples }: Pick<Wording, "back" | "invites">) {
  const { offers, fields, source } = draft
  const move = moving(draft)
  const picked = offers.flatMap((_, row) => chosen(draft, row, status) ? [row] : [])
  const lacksHistory = (network: NetworkId) => {
    const job = status.jobs.get(network)
    return !job || (!sojuJobActive(job) && job.state === "failed")
  }
  const rows = offers.map((offer, row) => {
    const checked = picked.includes(row)
    const details = checked && move
    const sections: Section[] = details ? [
      { key: keyOf(row, connection), label: "Connection details", open: on(fields, keyOf(row, connection)), controls: connectionControls(draft, row) },
      { key: keyOf(row, channels), label: "Channels and invites", open: on(fields, keyOf(row, channels)), controls: channelControls(draft, row, examples) },
    ] : []
    return {
      key: keyOf(row, pick), name: offer.name, network: offer.network, checked,
      selectable: selectable(draft, offer, status), choice: source !== "retry",
      detail: detailText(draft, offer, row, details), status: statusText(draft, offer, status),
      note: status.bringsHistory && added(offer) && !offer.direct && offer.history === "offline" && (lacksHistory(offer.network) || status.jobs.get(offer.network)?.state === "unavailable") ? offlineHint : "",
      get: status.bringsHistory && !move && offer.network !== 0 && offer.history === "available" && lacksHistory(offer.network) ? oldMessages.get : "",
      review: source === "older" && !offer.direct && offer.soju ? { id: offer.soju, label: "Move to direct IRC" } : null,
      controls: details ? [...certificateControls(draft, row), ...(offer.login === "none" ? [] : credentials(offer, row))] : [],
      sections,
    }
  })
  const issue = move ? picked.flatMap((row) => {
    const found = issueOf(draft, row)
    return found ? [{ ...found, note: found.reason, reason: `${offers[row]?.name}: ${found.reason}` }] : []
  })[0] : undefined
  const verb = move ? "Move" : "Import"
  const network = offers[0]?.network ?? 0
  const stopped = source === "retry" ? status.moves.get(network) : undefined
  const reason = stopped ? openReason(stopped, status.jobs.get(network)) : ""
  return {
    title: sojuTitle, back: source === "retry" ? "Back" : back, kind: "picker" as const,
    hint: offers.length === 0 ? "soju has no networks for this account." : reason,
    ways: source !== "setup" || offers.length === 0 ? null : {
      key: way, label: "Connection", hint: move ? moveHint : keepHint,
      choices: [{ value: "keep", label: wayLabels.keep, checked: !move }, { value: "move", label: wayLabels.move, checked: move }],
    },
    failed: reason !== "",
    ...historyChoice(draft, status, picked),
    passwordHint: move && picked.some((row) => offers[row]?.login !== "none" || on(fields, keyOf(row, connection))) ? passwordHint : "",
    list: "Networks in soju", rows, another: source === "retry" ? "" : "Use another soju login", close: offers.length === 0 ? "Close" : "",
    action: picked.length > 0 ? `${verb} ${countNetworks(picked.length)}` : `${verb} networks`,
    disabled: working || picked.length === 0, issue: issue ?? null,
  }
}

function choiceOf(draft: Draft, row: number, offer: Offer): SojuChoice {
  const { fields } = draft
  const value = (name: string) => typed(fields, keyOf(row, name))
  const tls = on(fields, keyOf(row, "tls"))
  const pins = new Set(fingerprints(fields[keyOf(row, pinField.key)]).pins)
  if (tls && on(fields, keyOf(row, trust))) pins.add(value(untrusted))
  const keysShown = on(fields, keyOf(row, keys))
  const channel = (name: string, needed: boolean) => {
    const key = needed || keysShown ? value("key-" + name) : ""
    return { name, ...(key ? { key } : {}), ...(on(fields, keyOf(row, "without-" + name)) ? { without: true } : {}) }
  }
  return {
    soju: offer.soju, network: offer.network, address: value("address"), tls, ...(pins.size > 0 ? { pins: [...pins] } : {}),
    nick: value("nick"), username: value("username"), realname: value("realname"),
    account: value("account"), accountPassword: fields[keyOf(row, "password")] ?? "", serverPassword: fields[keyOf(row, "server-password")] ?? "",
    inviteCommands: invites(draft, row),
    channels: [
      ...offer.channels.filter((room) => joins(draft, row, room)).map((room) => channel(room.name, room.key === "unknown")),
      ...extras(draft, row).map((name) => channel(name, false)),
    ],
    oldMessages: offer.history === "available" && on(fields, history),
  }
}

export type Request =
  | { kind: "import"; names: string[]; history: boolean }
  | { kind: "move"; networks: SojuChoice[] }
  | { kind: "again"; move: MoveChoice }

export function request(draft: Draft, status: Status): Request {
  const { offers, fields, source } = draft
  const picked = offers.map((offer, row) => ({ offer, row })).filter(({ row }) => chosen(draft, row, status))
  if (!moving(draft)) {
    const { history: shown } = historyChoice(draft, status, picked.map(({ row }) => row))
    return { kind: "import", names: picked.map(({ offer }) => offer.name), history: shown !== null && on(fields, history) }
  }
  const networks = picked.map(({ offer, row }) => choiceOf(draft, row, offer))
  if (source !== "retry" || !networks[0]) return { kind: "move", networks }
  const { soju: _, ...move } = networks[0]
  return { kind: "again", move }
}

type Doors<Login> = {
  importSoju: (login: Login, names: readonly string[], history?: true) => Promise<number>
  moveFromSoju: (login: Login, networks: readonly SojuChoice[]) => Promise<void>
  startMove: (move: MoveChoice) => Promise<void>
}

export async function submit<Login>(asked: Request, login: Login, session: Doors<Login>): Promise<{ note: string }> {
  switch (asked.kind) {
    case "import": {
      const count = await session.importSoju(login, asked.names, asked.history || undefined)
      return { note: asked.history ? "" : importedNetworks(count) }
    }
    case "move":
      await session.moveFromSoju(login, asked.networks)
      return { note: "" }
    case "again":
      await session.startMove(asked.move)
      return { note: "" }
  }
}
