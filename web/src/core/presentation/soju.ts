import type { SojuNetwork } from "@/protocol"

import { input } from "./networkSetup"
import { trackerPanel } from "./trackerPicker"
import { trackerWording } from "./wording"

export const initialSojuLogin = { address: "", tls: true, username: "", password: "" }

const fields = [
  { ...input("address", "Server", true, false, "soju.example.org:6697"), hint: "The address and port that soju listens on." },
  { kind: "check", key: "tls", label: "Use an encrypted connection (TLS)" },
  { ...input("username", "Username", true), hint: "Your soju username alone, without a network after it." },
  input("password", "Password", true, true),
] as const

export function sojuLogin(working: boolean, { back } = trackerWording) {
  return {
    title: trackerPanel.soju, back, kind: "login", fields, tls: initialSojuLogin.tls,
    hint: "Find your networks, then keep using soju or move one network at a time to direct IRC.",
    action: working ? "Asking soju" : "Find networks", disabled: working,
  }
}

function countNetworks(count: number) {
  return `${count} ${count === 1 ? "network" : "networks"}`
}

export function importedNetworks(count: number) {
  return `Imported ${countNetworks(count)}`
}

export function sojuPicker(networks: readonly SojuNetwork[], username: string, skipped: ReadonlySet<string>, working: boolean, { back } = trackerWording) {
  const rows = networks.map(({ name, host, state, added, id, direct }) => ({
    name, host, added, id, move: id && !direct ? "Move to direct IRC" : "",
    checked: added || !skipped.has(name),
    detail: direct ? "Connected directly in blabbrr" : added ? "Already in blabbrr" : state !== "connected" ? "soju is not connected to it right now" : "",
  }))
  const names = rows.filter((row) => row.checked && !row.added).map((row) => row.name)
  const hint = rows.length === 0
    ? "soju has no networks for this user yet."
    : rows.every((row) => row.added)
      ? "blabbrr already has every network that soju has."
      : `Keep using soju by importing the checked networks as ${username.trim()}/network@blabbrr. Or review one to connect directly.`
  return {
    title: trackerPanel.soju, back, kind: "picker", rows, names, hint,
    list: "Networks in soju", another: "Use another soju login",
    action: working ? "Importing" : `Import ${countNetworks(names.length)}`,
    disabled: working || names.length === 0,
  }
}
