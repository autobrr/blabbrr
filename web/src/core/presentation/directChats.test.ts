import { expect, it } from "vitest"

import { buffer, type BufferId, type NetworkStatus } from "@/protocol"

import { canManageChats, directChats as panelFor, everyChat, type ChatView, type LocalWork } from "./directChats"
import { directMenu } from "./sidebar"

const network = (id: number, name: string): NetworkStatus => ({ id, name, phase: "ready", nick: "silt", muted: false, revision: 1 })
const room = (id: number, extra: object = {}) => buffer.parse({ id, network: 1, name: `nick${id}`, kind: "query", readUpTo: 0, newest: 0, unread: 0, mentions: 0, place: id, ...extra })
const buffers = [
  room(1), room(2), room(3, { pinned: true }), room(4, { unread: 2, muted: true }), room(5, { unread: 3, mentions: 1, pinned: true, network: 2 }),
  room(6), room(7), room(8, { closed: true }), room(9, { kind: "channel" }),
]
const closing = { stage: "choosing", chosen: new Map<BufferId, unknown>(), result: null } as const
const state = { networks: [network(1, "North"), network(2, "South")], buffers, active: 2, support: { "conversation-close": true }, closing }
const work = (id: BufferId): LocalWork | null => id === 7 ? "failed" : null
const chosen = (...ids: BufferId[]) => ({ ...state, closing: { ...closing, chosen: new Map(ids.map((id) => [id, {}])) } })
const directChats = (from: Parameters<typeof panelFor>[0], workIn: Parameters<typeof panelFor>[1], drafted: readonly BufferId[], view: Partial<ChatView> = {}) =>
  panelFor(from, workIn, drafted, (ts) => `day ${ts}`, { ...everyChat, ...view })

it("selects only read chats together and leaves the rest to the person", () => {
  const panel = directChats(state, work, [6])
  expect(panel?.rows.map(({ id, detail, disabled }) => [id, detail, disabled])).toEqual([
    [3, "Pinned", false], [5, "Pinned · 1 mention", false], [1, "", false], [2, "Open now", false], [4, "2 unread", false], [6, "Draft", false], [7, "Not sent", true],
  ])
  expect(panel?.rows[1]).toMatchObject({ name: "nick5", network: "South" })
  expect(panel?.all).toEqual({ label: "Select all read (1)", rooms: [1], disabled: false })
  expect(panel).toMatchObject({ disabled: true, prompt: null, empty: "", result: "" })
})

it("counts an overlapping chat under each heading and lets go of one that changed", () => {
  const panel = directChats(chosen(1, 3, 4, 5, 6), work, [6])
  expect(panel?.action).toBe("Close 5 chats")
  expect(panel?.prompt).toMatchObject({ title: "Close 5 private chats?", counts: "Pinned: 2 · Unread: 2 · Drafts: 1" })
  expect(panel?.rows.filter((row) => row.checked).every((row) => !row.disabled)).toBe(true)
  expect(panel?.clear).toMatchObject({ rooms: [3, 5, 1, 4, 6], disabled: false })
  expect(directChats(chosen(1), work, [])?.prompt?.title).toBe("Close 1 private chat?")
})

it.each([["closing", "Closing"], ["checking", "Checking"]] as const)("holds the choices while %s", (stage, action) => {
  const panel = directChats({ ...state, closing: { ...chosen(1).closing, stage } }, work, [])
  expect(panel).toMatchObject({ action, disabled: true, all: { disabled: true }, clear: { disabled: true } })
  expect(panel?.rows.every((row) => row.disabled)).toBe(true)
})

it.each([
  [40, ["skipped"], "Closed 40 chats. Skipped 1 chat that changed or is in use."],
  [1, ["skipped", "failed", "failed", "skipped", "failed"], "Closed 1 chat. Skipped 2 chats that changed or are in use. Could not close 3 chats."],
] as const)("says how many chats closed, changed and failed", (closed, outcomes, text) => {
  const left = new Map(outcomes.map((outcome, index) => [index + 1, outcome]))
  expect(directChats({ ...state, closing: { ...closing, result: { closed, left } } }, work, [])?.result).toBe(text)
})

it("marks the chats that stayed and lets the person choose them again", () => {
  const result = { closed: 1, left: new Map<BufferId, "skipped" | "failed">([[1, "skipped"], [4, "skipped"], [7, "failed"], [99, "failed"]]) }
  const panel = directChats({ ...state, closing: { ...closing, result } }, () => null, [])
  expect(panel?.rows.map(({ id, detail, disabled }) => [id, detail, disabled])).toEqual([
    [3, "Pinned", false], [5, "Pinned · 1 mention", false], [1, "Skipped", false], [2, "Open now", false], [4, "Skipped · 2 unread", false], [6, "", false], [7, "Not closed", false],
  ])
  expect(panel?.all.rooms).toEqual([1, 6, 7])
})

it("keeps the result when no chat is left", () => {
  const panel = directChats({ ...state, buffers: [], closing: { ...closing, result: { closed: 2, left: new Map() } } }, work, [])
  expect(panel).toMatchObject({ empty: "You have no open private chats.", rows: [], result: "Closed 2 chats." })
})

it("filters by network and nickname and keeps what the filters hide", () => {
  const twins = [room(20, { name: "Fiona" }), room(21, { name: "fiona", network: 2 }), room(22, { name: "Rook", network: 2, pinned: true })]
  const both = { ...state, buffers: twins, active: null, closing: { ...closing, chosen: new Map([[20, {}], [22, {}]]) } }
  const shown = (view: Partial<ChatView>) => directChats(both, () => null, [], view)
  const names = (view: Partial<ChatView>) => shown(view)?.rows.map(({ name, network }) => `${name} on ${network}`)
  expect(names({ text: " FION " })).toEqual(["Fiona on North", "fiona on South"])
  expect(names({ text: "fiona", network: 2 })).toEqual(["fiona on South"])
  const south = shown({ text: "fiona", network: 2 })
  expect(south?.all).toEqual({ label: "Select all read (1)", rooms: [21], disabled: false })
  expect(south).toMatchObject({ action: "Close 2 chats", hidden: "2 selected chats are hidden by your filters.", none: "", empty: "", clear: { rooms: [22, 20] } })
  expect(south?.prompt).toMatchObject({ title: "Close 2 private chats?", counts: "Pinned: 1 · Unread: 0 · Drafts: 0", drafts: null, disabled: false })
  expect(shown({ network: 1 })?.hidden).toBe("1 selected chat is hidden by your filters.")
  expect(shown({ text: "nobody" })).toMatchObject({ rows: [], none: "No chats match.", empty: "", all: { disabled: true } })
  expect(shown({ network: 2 })?.networks?.choices).toEqual([
    { id: null, label: "All networks", checked: false }, { id: 1, label: "North", checked: false }, { id: 2, label: "South", checked: true },
  ])
})

it("shows every chat again once the chosen network has none left", () => {
  const north = { ...state, buffers: [room(1), room(2)] }
  expect(directChats(north, work, [], { network: 2 })).toMatchObject({ networks: null, rows: [{ id: 1 }, { id: 2 }] })
})

it("dates the newest line, and stays silent when the server does not", () => {
  const dated = { ...state, buffers: [room(1, { newest: 7, newestAt: 70 }), room(2, { newest: 9, newestAt: 70 }), room(3), room(4, { newest: 8 })] }
  expect(directChats(dated, work, [])?.rows.map(({ activity }) => activity)).toEqual(["day 70", "day 70", "No history", ""])
})

it("asks again for every draft that the person has not confirmed", () => {
  const drafts = (drafted: readonly BufferId[], accepted: readonly BufferId[]) => {
    const prompt = directChats(chosen(1, 4, 6), work, drafted, { accepted })?.prompt
    return [prompt?.drafts?.label, prompt?.drafts?.rooms, prompt?.drafts?.checked, prompt?.disabled]
  }
  expect(drafts([6, 2], [])).toEqual(["Close 1 chat with a draft", [6], false, true])
  expect(drafts([6, 2], [6])).toEqual(["Close 1 chat with a draft", [6], true, false])
  expect(drafts([6, 4], [6])).toEqual(["Close 2 chats with drafts", [4, 6], false, true])
  expect(drafts([], [6])).toEqual([undefined, undefined, undefined, false])
})

it("hides on a server that cannot close chats together", () => {
  const older = { ...state, support: { "conversation-close": false } }
  expect(directChats(older, work, [])).toBeNull()
  expect([canManageChats(older), canManageChats(state), canManageChats({ ...state, buffers: buffers.slice(7) })]).toEqual([false, true, false])
  const commands = (rooms: number, canReset: boolean, canManage: boolean) => directMenu(rooms, canReset, canManage).flat().map((item) => item.command)
  expect([commands(2, true, true), commands(0, true, true), commands(2, true, false)]).toEqual([["manage", "reset"], ["manage"], ["reset"]])
})
