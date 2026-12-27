import type { Buffer, BufferId, NetworkStatus } from "@/protocol"

import { toolLabels } from "./layout"
import { behind } from "./sidebar"

export type LocalWork = "sending" | "failed" | "upload"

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

export function directChats(state: State, workIn: (id: BufferId) => LocalWork | null, drafted: readonly BufferId[]) {
  const { networks, active, closing } = state
  if (!state.support["conversation-close"]) return null
  const names = new Map(networks.map((network) => [network.id, network.name]))
  const drafts = new Set(drafted)
  const last = Number.MAX_SAFE_INTEGER
  const working = closing.stage !== "choosing"
  const listed = state.buffers.filter((room) => room.kind === "query" && !room.closed)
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
      return { room, draft, notes, checked: closing.chosen.has(room.id) }
    })
  const chosen = listed.filter((entry) => entry.checked)
  const count = (matches: (entry: typeof listed[number]) => boolean) => chosen.filter(matches).length
  const read = listed.filter((entry) => entry.notes.length === 0).map((entry) => entry.room.id)
  return {
    title: toolLabels.manageDirect,
    hint: "Choose read chats to close. Pinned chats, your current chat and chats with drafts, unsent messages or uploads stay open.",
    list: "Direct messages",
    empty: listed.length ? "" : "You have no open private chats.",
    rows: listed.map(({ room, notes, checked }) => {
      const reason = closing.result?.left.get(room.id)
      return {
        id: room.id, name: room.name, network: names.get(room.network) ?? "",
        detail: [...(reason ? [leftNotes[reason]] : []), ...notes].join(" · "),
        checked, disabled: working || (notes.length > 0 && !checked),
      }
    }),
    all: { label: `Select all read (${read.length})`, rooms: read, disabled: working || read.every((id) => closing.chosen.has(id)) },
    clear: { label: "Clear selection", rooms: chosen.map((entry) => entry.room.id), disabled: working || !chosen.length },
    action: closing.stage === "checking" ? "Checking" : working ? "Closing" : chosen.length ? `Close ${chats(chosen.length)}` : "Close chats",
    disabled: working || !chosen.length,
    result: closing.result ? outcome(closing.result) : "",
    prompt: chosen.length ? {
      title: chosen.length === 1 ? "Close 1 private chat?" : `Close ${chosen.length} private chats?`,
      counts: `Pinned: ${count(({ room }) => !!room.pinned)} · Unread: ${count(({ room }) => behind(room))} · Drafts: ${count((entry) => entry.draft)}`,
      warning: "Closing hides these chats and clears their unread counts on all your devices. You can still search their history. blabbrr checks for drafts, unsent messages and uploads only on this device.",
      cancel: "Cancel",
      confirm: "Close",
    } : null,
  }
}
