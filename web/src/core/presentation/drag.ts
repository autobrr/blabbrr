import type { Buffer, BufferId, ConversationMove, NetworkId } from "@/protocol"
import { groupLabels } from "./layout"
import { type Hidden, listOf, listPlace, type ListState, type RoomList, roomLists } from "./moves"

export type DropList = "pinned" | "direct" | `network:${number}`
export type DropTarget = { readonly list: DropList; readonly rooms: readonly BufferId[]; readonly next?: BufferId }
export type ConversationDrop =
  | { readonly move: ConversationMove; readonly place: string; readonly refusal?: undefined }
  | { readonly refusal: string; readonly move?: undefined; readonly place?: undefined }

type State = ListState & { readonly support: { readonly "conversation-order": boolean; readonly "conversation-pins": boolean } }

export const arrangeLabels = { edit: "Edit sidebar", done: "Done", empty: "Drop a conversation here to pin it.", unpin: "Drop a chat here to unpin it." } as const

export const dragWords = {
  lifted: (name: string) => `Picked up ${name}.`,
  over: (name: string, place: string) => `${name} would be ${place}.`,
  dropped: (name: string, place: string) => `Dropped. ${name} is now ${place}.`,
  back: (name: string) => `${name} was put back.`,
}

export const networkList = (id: NetworkId): DropList => `network:${id}`

export const canArrange = ({ support }: Pick<State, "support">) => support["conversation-order"] && support["conversation-pins"]

function listsFor(state: State, hidden: Hidden, room: Buffer, lists = roomLists(state, hidden)): RoomList[] {
  if (!canArrange(state) || room.closed || room.kind === "server") return []
  const kind = listOf[room.kind]
  const own = lists.filter(({ from, network }) => from === kind && network === room.network)
  const gathered = room.kind === "query" && !hidden.overview && state.preferences.gatherMuted &&
    state.networks.some(({ id, muted }) => id === room.network && muted)
  const ordinary = room.kind === "channel" || gathered ? own : lists.filter(({ from, view }) => from === kind && view === "direct")
  return [...lists.filter(({ from, view }) => from === "pinned" && (view === "mixed" || view === kind)), ...ordinary]
}

function keyOf({ from, network }: RoomList): DropList {
  if (from === "pinned") return "pinned"
  return network === undefined ? "direct" : networkList(network)
}

export function dropTargets(state: State, hidden: Hidden, id: BufferId): DropTarget[] {
  const room = state.buffers.find((entry) => entry.id === id)
  if (!room) return []
  const lists = roomLists(state, hidden)
  const next = lists.find(({ from, network }) => from === "direct" && network === room.network)?.rooms[0]?.id
  return listsFor(state, hidden, room, lists).map((list) => ({
    list: keyOf(list), rooms: list.rooms.map((entry) => entry.id),
    ...(list.from === "channels" && next !== undefined && { next }),
  }))
}

export function conversationDrop(state: State, hidden: Hidden, id: BufferId, over: string, index: number): ConversationDrop | null {
  const room = state.buffers.find((entry) => entry.id === id)
  if (!room) return null
  const lists = listsFor(state, hidden, room)
  const list = lists.find((entry) => keyOf(entry) === over)
  const network = state.networks.find((entry) => entry.id === room.network)
  if (!list) {
    const foreign = lists.length > 0 && over.startsWith("network:") && over !== networkList(room.network)
    return foreign && network ? { refusal: `${room.name} belongs to ${network.name} and cannot move to another network.` } : null
  }
  const from = room.pinned ? "pinned" : listOf[room.kind === "query" ? "query" : "channel"]
  const others = list.rooms.filter((entry) => entry.id !== id)
  const at = Math.max(0, Math.min(index, others.length))
  if (from === list.from && list.rooms[at]?.id === id) return null
  const next = others[at]
  const last = others.at(-1)
  const target = next ? { before: next.id } : last ? { after: last.id } : { edge: "start" as const }
  const name = list.from === "pinned" ? groupLabels.pinned : list.network === undefined ? groupLabels.direct : network?.name ?? ""
  return {
    move: { from, to: list.from, ...listPlace(state, list, from === list.from ? undefined : id), ...target },
    place: `${at + 1} of ${others.length + 1} in ${name}`,
  }
}
