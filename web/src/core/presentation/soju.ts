import { sojuJobActive, sojuMoveActive, type NetworkId, type NetworkStatus, type SojuJob, type SojuMove } from "@/protocol"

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
    hint: "Sign in to choose which networks to bring into blabbrr.",
    action: working ? "Asking soju" : "Find networks", disabled: working,
  }
}

export const oldMessages = {
  label: "Bring old messages",
  hint: "Old messages appear as read and send no alerts. You can chat while they load.",
  get: "Get old messages",
}

export function countNetworks(count: number) {
  return `${count} ${count === 1 ? "network" : "networks"}`
}

export function importedNetworks(count: number) {
  return `Imported ${countNetworks(count)}`
}

export type SojuJobs = ReadonlyMap<NetworkId, SojuJob>
export type SojuMoves = ReadonlyMap<NetworkId, SojuMove>

export const moveLabels: Record<SojuMove["state"], string> = {
  waiting: "Waiting for its turn",
  checking: "Checking the connection and channels",
  pausing: "Pausing in soju",
  fetching: "Getting the last messages",
  connecting: "Connecting to IRC",
  returning: "Restoring the connection in soju",
  moved: "Connected directly in blabbrr",
  failed: "Still using soju",
  unknown: "",
}

const thousands = (count: number) => String(count).replace(/\B(?=(?:\d{3})+$)/g, ",")

function progressOf({ state, reason, chats, chatsFetched, fetched, added, present }: SojuJob) {
  switch (state) {
    case "waiting":
      return "Waiting for its turn"
    case "fetching":
      return chats === 0 ? "Asking soju" : `Getting chats, ${thousands(Math.min(chatsFetched + 1, chats))} of ${thousands(chats)}`
    case "adding":
      return `Adding messages, ${thousands(added + present)} of ${thousands(fetched)}`
    case "done":
      return added === 0 ? "No older messages to add" : `Added ${thousands(added)} old ${added === 1 ? "message" : "messages"}`
    case "failed":
    case "unavailable":
      return reason ?? ""
    case "unknown":
      return ""
  }
}

export function startsWithProgress(jobs: SojuJobs, moves: SojuMoves): boolean {
  return [...jobs].some(([network, job]) => sojuJobActive(job) || (job.state === "failed" && !moves.has(network)))
    || [...moves.values()].some((move) => sojuMoveActive(move) || move.state === "failed")
}

function moveDetail({ state, channels, paused, refusedResume }: SojuMove) {
  if (state === "moved" && channels.length > 0) return `Moved. Couldn’t join ${channels.map(({ name }) => name).join(", ")}.`
  if (state === "failed" && refusedResume) return "Couldn’t reconnect in soju"
  if (state === "failed" && paused) return "Still paused in soju"
  return moveLabels[state]
}

const serverReasonWithoutHistory = "The network did not move because its old messages did not all arrive."

export function openReason({ state, reason = "", paused, refusedResume }: SojuMove, job: SojuJob | undefined) {
  if (state !== "failed" || paused || refusedResume || !reason.startsWith(serverReasonWithoutHistory)) return reason
  if (!job || job.state === "failed" || job.state === "unknown") return reason
  return job.state === "done" && !job.partial ? "" : "The move stopped while blabbrr was getting old messages."
}

function moveReason(move: SojuMove, job: SojuJob | undefined) {
  return openReason(move, job) || (move.reason ? "The old messages arrived. Try the move again." : "")
}

function joinReasons({ channels }: SojuMove) {
  const reasons = new Set(channels.map((room) => room.reason))
  if (reasons.size === 1) return [...reasons].filter((reason) => reason !== undefined)
  return channels.flatMap((room) => room.reason ? [`${room.name}: ${room.reason}`] : [])
}

function progressRow(network: NetworkId, name: string, job: SojuJob | undefined, move: SojuMove | undefined) {
  const partial = job?.state === "done" && job.partial ? "Some old messages may be missing." : ""
  if (!move) {
    const failed = job?.state === "failed"
    return { network, name, detail: job ? progressOf(job) : "", notes: [partial].filter(Boolean), active: job !== undefined && sojuJobActive(job), failed, trouble: failed, retry: failed ? "Try again" : "", moves: false, get: "" }
  }
  const moving = sojuMoveActive(move)
  const failed = move.state === "failed"
  const running = job !== undefined && sojuJobActive(job)
  const history = !job || (moving && !running) ? "" : progressOf(job)
  const fetching = moving && running && job.state !== "waiting"
  const reason = moveReason(move, job)
  const said = failed && reason.includes(history)
  const bothFailed = failed && job?.state === "failed"
  return {
    network, name, detail: fetching ? history : moveDetail(move),
    notes: [reason, ...joinReasons(move), moving || said ? "" : history, partial].filter(Boolean),
    active: moving || (failed && running), failed, trouble: failed || (move.state === "moved" && move.channels.length > 0), moves: true,
    retry: bothFailed ? "Retry move" : failed ? "Try again" : "",
    get: bothFailed ? oldMessages.get : "",
  }
}

function summary(rows: readonly ReturnType<typeof progressRow>[], moves: SojuMoves) {
  const states = rows.flatMap((row) => moves.get(row.network)?.state ?? [])
  if (states.length > 0 && states.every((state) => state === "waiting")) return `Preparing to move ${countNetworks(states.length)}.`
  const count = (state: SojuMove["state"]) => states.filter((each) => each === state).length
  const moved = count("moved")
  const stayed = count("failed")
  const lacking = rows.filter((row) => row.failed && !row.moves).length
  return [
    moved > 0 && `${countNetworks(moved)} moved.`,
    stayed > 0 && `${countNetworks(stayed)} didn’t move.`,
    lacking > 0 && `Couldn’t get old messages for ${countNetworks(lacking)}.`,
  ].filter(Boolean).join(" ")
}

export function sojuProgress(jobs: SojuJobs, moves: SojuMoves, networks: readonly Pick<NetworkStatus, "id" | "name">[], { back }: Wording) {
  const rows = networks.flatMap(({ id, name }) => {
    const job = jobs.get(id)
    const move = moves.get(id)
    return job || move ? [progressRow(id, name, job, move)] : []
  })
  const arrived = [...jobs.values()].some((job) => job.state === "done" && job.added > 0)
  const running = rows.some((row) => row.active)
  return {
    title: sojuTitle, back, kind: "progress" as const, rows, summary: summary(rows, moves),
    hint: running ? "You can close this and keep chatting. blabbrr will keep working."
      : arrived ? "Channels you left in soju stay out of the sidebar, but Search still finds their messages." : "",
    list: "Networks in soju", another: "Import more networks", action: "Close", disabled: false,
  }
}
