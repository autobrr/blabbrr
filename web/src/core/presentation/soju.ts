import type { SojuNetwork } from "@/protocol"

import { back, input } from "./networkSetup"
import { trackerPanel } from "./trackerPicker"

const header = { title: trackerPanel.soju, back }
export const initialSojuLogin = { address: "", tls: true, username: "", password: "" }

const fields = [
  { ...input("address", "Server", true, false, "soju.example.org:6697"), hint: "The address and port that soju listens on." },
  { kind: "check", key: "tls", label: "Use an encrypted connection (TLS)" },
  { ...input("username", "Username", true), hint: "Your soju username alone, without a network after it." },
  input("password", "Password", true, true),
] as const

export function sojuLogin(working: boolean) {
  return {
    ...header, kind: "login", fields, tls: initialSojuLogin.tls,
    hint: "blabbrr signs in to each network through soju, so the channels and the history stay in soju.",
    action: working ? "Asking soju" : "Find networks", disabled: working,
  }
}

function countNetworks(count: number) {
  return `${count} ${count === 1 ? "network" : "networks"}`
}

export function importedNetworks(count: number) {
  return `Imported ${countNetworks(count)}`
}

export function sojuPicker(networks: readonly SojuNetwork[], username: string, skipped: ReadonlySet<string>, working: boolean) {
  const rows = networks.map(({ name, host, state, added }) => ({
    name, host, added,
    checked: added || !skipped.has(name),
    detail: added ? "Already in blabbrr" : state !== "connected" ? "soju is not connected to it right now" : "",
  }))
  const names = rows.filter((row) => row.checked && !row.added).map((row) => row.name)
  const hint = rows.length === 0
    ? "soju has no networks for this user yet."
    : rows.every((row) => row.added)
      ? "blabbrr already has every network that soju has."
      : `soju has ${countNetworks(rows.length)}. blabbrr signs in to each one you pick as ${username.trim()}/network@blabbrr.`
  return {
    ...header, kind: "picker", rows, names, hint,
    list: "Networks in soju", another: "Use another soju login",
    action: working ? "Importing" : `Import ${countNetworks(names.length)}`,
    disabled: working || names.length === 0,
  }
}
