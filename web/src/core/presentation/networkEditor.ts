import type { NetworkSettings } from "@/protocol"

export const title = (name: string) => `Edit ${name}`
export const loading = "Loading the settings"
export const retry = "Try again"

export type Draft = Pick<NetworkSettings, "address" | "tls" | "nick" | "account" | "website"> & {
  accountPassword: string | null
  serverPassword: string | null
  invites: { key: number; value: string }[]
}

export function initial(settings: NetworkSettings): Draft {
  const { address, tls, nick, account, website, inviteCommands } = settings
  return { address, tls, nick, account, website, accountPassword: "", serverPassword: "", invites: inviteCommands.map((value, key) => ({ key, value })) }
}

function password(value: string | null) {
  return value === "" ? undefined : value ?? ""
}

export function change(draft: Draft) {
  return {
    address: draft.address.trim(),
    tls: draft.tls,
    nick: draft.nick.trim(),
    account: draft.account.trim(),
    accountPassword: password(draft.accountPassword),
    serverPassword: password(draft.serverPassword),
    website: draft.website.trim(),
    inviteCommands: draft.invites.map(({ value }) => value.trim()).filter(Boolean),
  }
}

function secret(key: "accountPassword" | "serverPassword", label: string, saved: boolean, value: string | null, hint?: string) {
  const removed = value === null
  return {
    kind: "secret", key, label, hint, disabled: removed,
    placeholder: removed ? "Removed when you save" : saved ? "Saved. Type a new one to change it." : "",
    toggle: !saved ? null : removed ? "Keep the saved one" : "Remove the saved one",
  } as const
}

export function panel(settings: NetworkSettings, draft: Draft, saving: boolean) {
  const edit = change(draft)
  const reconnects = edit.address !== settings.address || edit.tls !== settings.tls || edit.nick !== settings.nick ||
    edit.account !== settings.account || edit.accountPassword !== undefined || edit.serverPassword !== undefined ||
    edit.inviteCommands.length !== settings.inviteCommands.length || edit.inviteCommands.some((value, i) => value !== settings.inviteCommands[i])
  const website = settings.guessedWebsite
  const fields = [
    { kind: "text", key: "address", label: "Server", required: true, hint: "The address and port, like irc.example.org:6697." },
    { kind: "check", key: "tls", label: "Use an encrypted connection (TLS)" },
    { kind: "text", key: "nick", label: "Nick", required: true },
    { kind: "text", key: "account", label: "Account", required: false, hint: "Leave it empty when the network has no accounts." },
    secret("accountPassword", "Account password", settings.hasAccountPassword, draft.accountPassword),
    secret("serverPassword", "Server password", settings.hasServerPassword, draft.serverPassword, "Only a few networks ask for one."),
    {
      kind: "invites", key: "invites", label: "Invite commands", add: "Add an invite command",
      hint: "blabbrr sends each one after it signs in: the bot's nick, then the message.",
      rows: draft.invites.map(({ key }, index) => ({ key, label: `Invite command ${index + 1}`, remove: `Remove invite command ${index + 1}` })),
    },
    {
      kind: "text", key: "website", label: "Website", required: false, placeholder: website || "tracker.example",
      hint: website === ""
        ? "Its icon shows beside the network’s name. blabbrr could not tell the site from the server, so add it here."
        : `Its icon shows beside the network’s name. Leave it empty to use ${website}.`,
    },
  ] as const
  const missing = fields.find((field) => field.kind === "text" && field.required && !draft[field.key])
  return {
    hint: "blabbrr reconnects only when you change how it signs in. Channels stay as they are.",
    action: saving ? "Saving" : reconnects && settings.connected ? "Save and reconnect" : "Save",
    invalid: missing ? { field: missing.key, reason: "Fill in this field." } : null,
    fields,
  }
}
