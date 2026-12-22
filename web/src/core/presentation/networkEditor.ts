import type { NetworkSettings } from "@/protocol"

import { fingerprints, pinField, trustLabel, verifyCertificate } from "./certificates"
import { secretLabel, secretReference, secretReferences, validSecretName } from "./invite"
import { type ConnectDraft, connectChange, connectChanged, connectFields, connectResets, initialConnect, invalidConnect } from "./onConnect"
import { trackerWording } from "./wording"

export { connectValue } from "./onConnect"

export const title = (name: string) => `Edit ${name}`
export const loading = "Loading the settings"
export const retry = "Try again"

type State = "none" | "saved" | "unreadable"

export type CommandRow = { key: number; value: string; id?: string }

export type Draft = ConnectDraft & Pick<NetworkSettings, "name" | "address" | "tls" | "nick" | "account" | "website"> & {
  pins: string[]
  pinBase: string[]
  pinText: string
  trustCertificate: boolean
  untrusted: string
  originalAddress: string
  accountPassword: string | null
  serverPassword: string | null
  invites: CommandRow[]
  inviteBase: string[]
  inviteRevision: string
  secrets: Record<string, string | null>
  legacy: boolean
}

const secretKey = "secret-"
type PasswordKey = "accountPassword" | "serverPassword"

export function initial(settings: NetworkSettings): Draft {
  const { name, address, tls, nick, account, website, inviteCommands, invites } = settings
  return {
    ...initialConnect(settings.onConnect),
    pins: settings.pins ?? [], pinBase: settings.pins ?? [], pinText: "", trustCertificate: false,
    untrusted: settings.untrusted ?? "", originalAddress: address,
    name, address, tls, nick, account, website, accountPassword: "", serverPassword: "", secrets: {}, legacy: invites === undefined,
    inviteBase: invites?.map(({ id }) => id) ?? [],
    inviteRevision: settings.inviteRevision ?? "",
    invites: invites?.map(({ id, template }, key) => ({ key, id, value: template ?? "" })) ?? inviteCommands.map((value, key) => ({ key, value })),
  }
}

function password(value: string | null) {
  return value === "" ? undefined : value ?? ""
}

function saved(settings: NetworkSettings, row: CommandRow) {
  return row.id === undefined ? undefined : settings.invites?.find(({ id }) => id === row.id)
}

export function namedSecret(draft: Draft, name: string): string | null {
  const value = Object.hasOwn(draft.secrets, name) ? draft.secrets[name] : undefined
  return value === undefined ? "" : value
}

function names(draft: Draft): string[] {
  return [...new Set(draft.invites.flatMap(({ value }) => secretReferences(value)))]
}

type InviteEdit = { id?: string; text?: string }

export type Change = {
  pins: string[]
  pinBase: string[]
  trust?: string
  onConnect?: ReturnType<typeof connectChange>
  name: string
  address: string
  tls: boolean
  nick: string
  account: string
  accountPassword: string | undefined
  serverPassword: string | undefined
  website: string
  inviteCommands?: string[]
  invites?: InviteEdit[]
  inviteBase?: string[]
  inviteRevision?: string
  inviteSecrets?: Record<string, string | null>
}

export function change(draft: Draft): Change {
  const trust = draft.trustCertificate && draft.tls && draft.address.trim() === draft.originalAddress && draft.untrusted
  const edit = {
    pins: [...new Set([...draft.pins, ...fingerprints(draft.pinText).pins])], pinBase: draft.pinBase,
    ...(trust ? { trust } : {}),
    name: draft.name.trim(),
    address: draft.address.trim(),
    tls: draft.tls,
    nick: draft.nick.trim(),
    account: draft.account.trim(),
    accountPassword: password(draft.accountPassword),
    serverPassword: password(draft.serverPassword),
    website: draft.website.trim(),
  }
  if (draft.legacy) return { ...edit, inviteCommands: draft.invites.map(({ value }) => value.trim()).filter(Boolean) }
  const used = names(draft)
  const inviteSecrets: Record<string, string | null> = {}
  for (const [name, value] of Object.entries(draft.secrets)) {
    if (value === null || (used.includes(name) && value.trim() !== "")) inviteSecrets[name] = value
  }
  return {
    ...edit,
    onConnect: connectChange(draft),
    inviteBase: draft.inviteBase,
    inviteRevision: draft.inviteRevision,
    invites: draft.invites.flatMap(({ id, value }): InviteEdit[] => {
      const text = value.trim()
      if (text !== "") return id === undefined ? [{ text }] : [{ id, text }]
      return id === undefined ? [] : [{ id }]
    }),
    inviteSecrets,
  }
}

const savedHint = "Saved. Type to replace."
const unreadableHint = "Unreadable. Retype it."

function secret(key: string, label: string, state: State, value: string | null, hint?: string) {
  const removed = value === null
  return {
    kind: "secret", key, label, hint, disabled: removed,
    placeholder: removed ? "Removed when you save" : state === "unreadable" ? unreadableHint : state === "saved" ? savedHint : "",
    toggle: state === "none" ? null : `${removed ? "Keep" : "Remove"} saved ${key.startsWith(secretKey) ? label : label.toLowerCase()}`,
  } as const
}

function state(settings: NetworkSettings, key: PasswordKey): State {
  const has = key === "accountPassword" ? settings.hasAccountPassword : settings.hasServerPassword
  return settings[`${key}State`] ?? (has ? "saved" : "none")
}

function list(numbers: readonly number[]) {
  return numbers.length < 2 ? `${numbers[0]}` : `${numbers.slice(0, -1).join(", ")} and ${numbers.at(-1)}`
}

function invitesChanged(settings: NetworkSettings, draft: Draft) {
  if (draft.legacy) {
    const commands = draft.invites.map(({ value }) => value.trim()).filter(Boolean)
    return commands.length !== settings.inviteCommands.length || commands.some((value, i) => value !== settings.inviteCommands[i])
  }
  const before = settings.invites ?? []
  const { inviteSecrets = {}, invites = [] } = change(draft)
  return Object.keys(inviteSecrets).length > 0 || invites.length !== before.length ||
    invites.some(({ id, text }, i) => id !== before[i]?.id || (text !== undefined && text !== before[i]?.template))
}

export function panel(settings: NetworkSettings, draft: Draft, saving: boolean, wording = trackerWording) {
  const edit = change(draft)
  const reconnects = edit.pins.join() !== draft.pinBase.join() || edit.address !== settings.address || edit.tls !== settings.tls || edit.nick !== settings.nick ||
    edit.account !== settings.account || edit.accountPassword !== undefined || edit.serverPassword !== undefined || invitesChanged(settings, draft) || connectChanged(settings.onConnect, edit.onConnect)
  const website = settings.guessedWebsite
  const used = draft.legacy ? [] : names(draft)
  const known = new Map(settings.inviteSecrets.map(({ name, state }) => [name, state]))
  const pending: number[] = []
  const rows = draft.invites.map((row, index) => {
    const before = saved(settings, row)
    if (before?.once) pending.push(index + 1)
    const whole = before !== undefined && before.template === undefined
    return {
      key: row.key, label: `Invite command ${index + 1}`, remove: `Remove invite command ${index + 1}`,
      masked: before?.template === undefined,
      placeholder: !whole ? "" : before.state === "unreadable" ? unreadableHint : savedHint,
    }
  })
  const inviteHint = "Enter the bot's nick and message without /msg, like Gate invite. blabbrr sends it after sign-in."
  const once = pending.length === 0 ? "" : pending.length === 1
    ? ` Command ${pending[0]} runs once and disappears after sending.`
    : ` Commands ${list(pending)} run once and disappear after sending.`
  const certificate = draft.tls && draft.address.trim() === draft.originalAddress && draft.untrusted
  const fields = [
    { kind: "text", key: "name", label: "Name", required: true, hint: "What blabbrr calls this network in the sidebar and in Settings." },
    { kind: "text", key: "address", label: "Server", required: true, hint: "The address and port, like irc.example.org:6697." },
    { kind: "check", key: "tls", label: "Encrypt the connection (TLS)" },
    ...(certificate ? [{
      kind: "check", key: "trustCertificate", label: trustLabel,
      hint: verifyCertificate("", certificate),
    } as const] : []),
    ...draft.pins.map((pin, index) => ({
      kind: "pin", key: "pin-" + pin, title: "Trusted SHA-256 fingerprint", label: pin, remove: `Remove fingerprint ${index + 1}`,
    } as const)),
    ...(draft.tls || draft.pinText ? [{
      kind: "text", ...pinField, required: false,
      ...(draft.pins.length ? { placeholder: "Paste additional fingerprints here" } : {}),
    } as const] : []),
    { kind: "text", key: "nick", label: "Nick", required: true },
    { kind: "text", key: "account", label: "Account", required: false, hint: "Leave it empty when the network has no accounts." },
    secret("accountPassword", "Account password", state(settings, "accountPassword"), draft.accountPassword),
    secret("serverPassword", "Server password", state(settings, "serverPassword"), draft.serverPassword, "Only a few networks ask for one."),
    {
      kind: "invites", key: "invites", label: "Invite commands", add: "Add an invite command",
      hint: draft.legacy
        ? inviteHint
        : `${inviteHint} Write ${secretReference("irc_key")} where a key goes and type the key in its own field below. After saving, blabbrr hides the whole command unless it can identify the key.${once}`,
      rows,
    },
    ...used.filter(validSecretName).map((name) => {
      const lines = draft.invites.flatMap(({ value }, index) => (secretReferences(value).includes(name) ? [index + 1] : []))
      return secret(
        secretKey + name, secretLabel(name), known.get(name) ?? "none", namedSecret(draft, name),
        `Fills ${secretReference(name)} in invite command ${list(lines)}. blabbrr adds it only as it sends the command.`,
      )
    }),
    {
      kind: "text", key: "website", label: "Website", required: false, placeholder: website || wording.website,
      hint: website === ""
        ? "Its icon shows beside the network’s name. blabbrr could not tell the site from the server, so add it here."
        : `Its icon shows beside the network’s name. Leave it empty to use ${website}.`,
    },
    ...connectFields(settings, draft),
  ] as const
  return {
    hint: "Changing sign-in or active commands reconnects the network. Channels stay as they are.",
    action: saving ? "Saving" : edit.trust ? "Trust and reconnect" : reconnects && settings.connected ? "Save and reconnect" : "Save",
    clears: connectResets(draft),
    pasteError: "Enter one command per row.",
    invalid: invalid(draft, used, known) ?? invalidConnect(settings, draft),
    fields,
  }
}

function invalid(draft: Draft, used: readonly string[], known: ReadonlyMap<string, State>) {
  if (!draft.tls && (draft.pins.length || draft.pinText.trim())) {
    return { field: "tls", reason: "Remove the certificate fingerprints before turning off TLS." }
  }
  const problem = fingerprints(draft.pinText).invalid
  if (problem) return problem
  for (const key of ["name", "address", "nick"] as const) {
    if (!draft[key].trim()) return { field: key, reason: "Fill in this field." }
  }
  for (const [index, row] of draft.invites.entries()) {
    if (row.value.trimStart().startsWith("/")) {
      return { field: `invite-${row.key}`, reason: `Invite command ${index + 1} needs the bot's nick and message without /msg.` }
    }
    if (!draft.legacy && /\$\{secret:[^}]*$/.test(row.value)) {
      return { field: `invite-${row.key}`, reason: "Close the key reference with a }." }
    }
    if (secretReferences(row.value).some((name) => !validSecretName(name))) {
      return { field: `invite-${row.key}`, reason: `Name a key with lowercase letters, digits and underscores, such as ${secretReference("irc_key")}.` }
    }
  }
  const missing = used.find((name) => (known.get(name) ?? "none") === "none" && !(namedSecret(draft, name) ?? "").trim())
  return missing === undefined ? null : { field: secretKey + missing, reason: `Type the ${secretLabel(missing)} that ${secretReference(missing)} stands for, or take it out of the command.` }
}
