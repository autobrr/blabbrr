import { sojuJobActive, type NetworkId, type NetworkStatus, type SojuJob, type SojuNetwork } from "@/protocol"

import { input } from "./networkSetup"
import { sojuTitle } from "./trackerPicker"
import type { Wording } from "./wording"

export const initialSojuLogin = { address: "", tls: true, username: "", password: "" }

const fields = [
  { ...input("address", "Server", true, false, "soju.example.org:6697"), hint: "The address and port that soju listens on." },
  { kind: "check", key: "tls", label: "Use an encrypted connection (TLS)" },
  { ...input("username", "Username", true), hint: "Your soju username alone, without a network after it." },
  input("password", "Password", true, true),
] as const

export function sojuLogin(working: boolean, { back }: Wording) {
  return {
    title: sojuTitle, back, kind: "login", fields, tls: initialSojuLogin.tls,
    hint: "Find your networks, then keep using soju or move one network at a time to direct IRC.",
    action: working ? "Asking soju" : "Find networks", disabled: working,
  }
}

const oldMessages = {
  label: "Bring old messages",
  hint: "They appear above the newer ones in each chat, already read and without alerts. You can chat while they arrive.",
  get: "Get old messages",
  offline: "Already in blabbrr. To get its old messages, a server admin has to run blabbrr import-soju while blabbrr is stopped.",
}

function countNetworks(count: number) {
  return `${count} ${count === 1 ? "network" : "networks"}`
}

export function importedNetworks(count: number) {
  return `Imported ${countNetworks(count)}`
}

export type SojuJobs = ReadonlyMap<NetworkId, SojuJob>

export function sojuPicker(networks: readonly SojuNetwork[], username: string, skipped: ReadonlySet<string>, working: boolean, { back }: Wording, jobs: SojuJobs | null = null) {
  const missing = (network: NetworkId) => jobs !== null && (jobs.get(network)?.state ?? "failed") === "failed"
  const rows = networks.map(({ name, host, state, added, id, direct, network, history }) => ({
    name, host, added, id, move: id && !direct ? "Move to direct IRC" : "",
    network, get: network && history === "available" && missing(network) ? oldMessages.get : "",
    checked: added || !skipped.has(name),
    detail: direct ? "Connected directly in blabbrr" : added && jobs && history === "offline" ? oldMessages.offline : added ? "Already in blabbrr" : state !== "connected" ? "soju is not connected to it right now" : "",
  }))
  const names = rows.filter((row) => row.checked && !row.added).map((row) => row.name)
  const hint = rows.length === 0
    ? "soju has no networks for this user yet."
    : rows.every((row) => row.added)
      ? "blabbrr already has every network that soju has."
      : `Keep using soju by importing the checked networks as ${username.trim()}/network@blabbrr. Or review one to connect directly.`
  return {
    title: sojuTitle, back, kind: "picker", rows, names, hint,
    history: jobs && rows.some((row) => !row.added) ? { label: oldMessages.label, hint: oldMessages.hint } : null,
    list: "Networks in soju", another: "Use another soju login",
    action: working ? "Importing" : `Import ${countNetworks(names.length)}`,
    disabled: working || names.length === 0,
  }
}

const thousands = (count: number) => String(count).replace(/\B(?=(?:\d{3})+$)/g, ",")
const messages = (count: number) => `${thousands(count)} ${count === 1 ? "message" : "messages"}`

function progressOf({ state, reason, chats, chatsFetched, fetched, added, present }: SojuJob) {
  switch (state) {
    case "waiting":
      return "Waiting for its turn"
    case "fetching":
      return chats === 0 ? "Asking soju" : `Getting chats, ${thousands(Math.min(chatsFetched + 1, chats))} of ${thousands(chats)}`
    case "adding":
      return `Adding messages, ${thousands(added + present)} of ${thousands(fetched)}`
    case "done":
      return added === 0 ? "Done, no older messages to add" : `Done, ${messages(added)} added`
    case "failed":
    case "unavailable":
      return reason ?? ""
    case "unknown":
      return ""
  }
}

export function startsWithProgress(jobs: SojuJobs): boolean {
  return [...jobs.values()].some((job) => sojuJobActive(job) || job.state === "failed")
}

export function sojuProgress(jobs: SojuJobs, networks: readonly Pick<NetworkStatus, "id" | "name">[], { back }: Wording) {
  const rows = networks.flatMap(({ id, name }) => {
    const job = jobs.get(id)
    return job ? [{
      network: id, name, detail: progressOf(job), note: job.state === "done" && job.partial ? "Some messages could not be fetched." : "",
      retry: job.state === "failed" ? "Try again" : "",
    }] : []
  })
  const states = [...jobs.values()]
  const arrived = "Channels you left in soju stay out of the sidebar, but Search still finds their messages."
  return {
    title: sojuTitle, back, kind: "progress", rows,
    hint: states.some(sojuJobActive) ? "The server is fetching old messages from soju. You can close this and keep chatting."
      : states.some((job) => job.state === "done" && job.added > 0) ? arrived : "",
    list: "Old messages from soju", another: "Import more networks", action: "Close", disabled: false,
  }
}
