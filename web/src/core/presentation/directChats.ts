import type { Buffer, BufferId, NetworkId, NetworkStatus } from "@/protocol"

import { toolLabels } from "./layout"
import { behind } from "./sidebar"

export type LocalWork = "sending" | "failed" | "upload"

export type ChatView = {
  readonly network: NetworkId | null
  readonly text: string
  readonly accepted: readonly BufferId[]
}

type State = {
  readonly networks: readonly NetworkStatus[]
  readonly buffers: readonly Buffer[]
  readonly active: BufferId | null
  readonly support: { readonly "conversation-close": boolean }
  readonly closing: {
    readonly stage: "choosing" | "closing" | "checking"
    readonly chosen: ReadonlyMap<BufferId, unknown>
    readonly result: { readonly closed: number; readonly left: ReadonlyMap<BufferId, "skipped" | "failed"> } | null
  }
}

export const everyChat: ChatView = { network: null, text: "", accepted: [] }

const workNotes = { sending: "Sending", failed: "Not sent", upload: "Upload" } satisfies Record<LocalWork, string>
const leftNotes = { skipped: "Skipped", failed: "Not closed" }

const chats = (count: number) => count === 1 ? "1 chat" : `${count} chats`
const capped = (count: number) => count > 999 ? "999+" : String(count)

export function canManageChats({ buffers, support }: Pick<State, "buffers" | "support">) {
  return support["conversation-close"] && buffers.some((room) => room.kind === "query" && !room.closed)
}

function outcome({ closed, left }: NonNullable<State["closing"]["result"]>) {
  const skipped = [...left.values()].filter((reason) => reason === "skipped").length
  const failed = left.size - skipped
  return [
    `Closed ${chats(closed)}.`,
    ...(skipped ? [`Skipped ${chats(skipped)} that changed or ${skipped === 1 ? "is" : "are"} in use.`] : []),
    ...(failed ? [`Could not close ${chats(failed)}.`] : []),
  ].join(" ")
}

function activity({ newest, newestAt }: Buffer, dateOf: (ts: number) => string) {
  if (newest === 0) return "No history"
  return newestAt === undefined ? "" : dateOf(newestAt)
}

export function directChats(
  state: State, workIn: (id: BufferId) => LocalWork | null, drafted: readonly BufferId[],
  dateOf: (ts: number) => string, view: ChatView = everyChat,
) {
  const { active, closing } = state
  if (!state.support["conversation-close"]) return null
  const open = state.buffers.filter((room) => room.kind === "query" && !room.closed)
  const networks = state.networks.filter(({ id }) => open.some((room) => room.network === id))
  const names = new Map(networks.map((network) => [network.id, network.name]))
  const network = view.network !== null && names.has(view.network) ? view.network : null
  const wanted = view.text.trim().toLowerCase()
  const drafts = new Set(drafted)
  const last = Number.MAX_SAFE_INTEGER
  const working = closing.stage !== "choosing"
  const listed = open
    .sort((left, right) => Number(!!right.pinned) - Number(!!left.pinned) || (left.place ?? last) - (right.place ?? last))
    .map((room) => {
      const work = workIn(room.id)
      const draft = drafts.has(room.id)
      const notes = [
        ...(room.id === active ? ["Open now"] : []),
        ...(room.pinned ? ["Pinned"] : []),
        ...(room.mentions > 0 ? [`${capped(room.mentions)} ${room.mentions === 1 ? "mention" : "mentions"}`] : room.unread > 0 ? [`${capped(room.unread)} unread`] : []),
        ...(draft ? ["Draft"] : []),
        ...(work ? [workNotes[work]] : []),
      ]
      const shown = (network === null || room.network === network) && room.name.toLowerCase().includes(wanted)
      return { room, draft, work, notes, shown, checked: closing.chosen.has(room.id) }
    })
  const shown = listed.filter((entry) => entry.shown)
  const chosen = listed.filter((entry) => entry.checked)
  const count = (matches: (entry: typeof listed[number]) => boolean) => chosen.filter(matches).length
  const read = shown.filter((entry) => entry.notes.length === 0).map((entry) => entry.room.id)
  const hidden = count((entry) => !entry.shown)
  const written = chosen.filter((entry) => entry.draft).map((entry) => entry.room.id)
  const accepted = written.every((id) => view.accepted.includes(id))
  return {
    title: toolLabels.manageDirect,
    hint: "Select all read adds matching chats. Choose pins, unread chats, your current chat and drafts individually. Chats with unsent messages or unfinished uploads stay open.",
    list: "Direct messages",
    empty: listed.length ? "" : "You have no open private chats.",
    find: "Find a nickname",
    networks: networks.length < 2 ? null : {
      label: "Network",
      choices: [{ id: null, label: "All networks" }, ...networks.map(({ id, name }) => ({ id, label: name }))]
        .map((choice) => ({ ...choice, checked: choice.id === network })),
    },
    none: listed.length && !shown.length ? "No chats match." : "",
    hidden: hidden ? `${hidden} selected ${hidden === 1 ? "chat is" : "chats are"} hidden by your filters.` : "",
    rows: shown.map(({ room, work, notes, checked }) => {
      const reason = closing.result?.left.get(room.id)
      return {
        id: room.id, name: room.name, network: names.get(room.network) ?? "", activity: activity(room, dateOf),
        detail: [...(reason ? [leftNotes[reason]] : []), ...notes].join(" · "),
        checked, disabled: working || (work !== null && !checked),
      }
    }),
    all: { label: `Select all read (${read.length})`, rooms: read, disabled: working || read.every((id) => closing.chosen.has(id)) },
    clear: { label: "Clear selection", rooms: chosen.map((entry) => entry.room.id), disabled: working || !chosen.length },
    action: closing.stage === "checking" ? "Checking" : working ? "Closing" : chosen.length ? `Close ${chats(chosen.length)}` : "Close chats",
    disabled: working || !chosen.length,
    result: closing.result ? outcome(closing.result) : "",
    prompt: chosen.length ? {
      title: chosen.length === 1 ? "Close 1 private chat?" : `Close ${chosen.length} private chats?`,
      counts: `Pinned: ${count(({ room }) => !!room.pinned)} · Unread: ${count(({ room }) => behind(room))} · Drafts: ${written.length}`,
      warning: "Closing hides these chats and clears their unread counts on all devices. You can still search their history. blabbrr checks only this device for drafts, unsent messages and uploads.",
      drafts: written.length ? {
        label: written.length === 1 ? "Close 1 chat with a draft" : `Close ${written.length} chats with drafts`,
        rooms: written, checked: accepted,
      } : null,
      disabled: !accepted,
      cancel: "Cancel",
      confirm: "Close",
    } : null,
  }
}
