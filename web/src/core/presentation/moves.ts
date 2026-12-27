import type { Buffer, BufferId, ConversationMove, NetworkStatus, Preferences } from "@/protocol"
import { type Collapsed, sidebarFor } from "./sidebar"

export type Hidden = Pick<Collapsed, "overview" | "networks">

export type RoomList = Pick<ConversationMove, "from" | "view" | "network"> & { readonly rooms: readonly Buffer[] }

export type ListState = {
  readonly networks: readonly NetworkStatus[]
  readonly buffers: readonly Buffer[]
  readonly active: BufferId | null
  readonly preferences: Pick<Preferences, "gatherMuted">
  readonly support: { readonly "conversation-order": boolean }
}

type Groups = Pick<ReturnType<typeof sidebarFor>, "pinned" | "direct" | "following" | "quiet" | "overview">

const kinds = ["channel", "query"] as const
export const listOf = { channel: "channels", query: "direct" } as const

function peerLists({ networks, buffers }: ListState): RoomList[] {
  return networks.flatMap(({ id }) => kinds.flatMap((kind) => [true, false].map((pinned) => ({
    from: pinned ? "pinned" as const : listOf[kind], view: "network" as const, network: id,
    rooms: buffers.filter((room) => !room.closed && room.network === id && room.kind === kind && !!room.pinned === pinned),
  }))))
}

export function roomLists(state: ListState, hidden: Hidden, groups: Groups = sidebarFor(state.networks, state.buffers, state.active, state.preferences.gatherMuted)): RoomList[] {
  if (!state.support["conversation-order"]) return peerLists(state)
  const rooms = (entries: Groups["pinned"]) => entries.map((entry) => entry.buffer)
  const { pinned, direct, following, quiet, overview } = groups
  const top: RoomList[] = hidden.overview ? [
    { from: "pinned", view: "channels", rooms: rooms(overview.channelPins) },
    { from: "pinned", view: "direct", rooms: rooms(overview.directPins) },
    { from: "direct", view: "direct", rooms: rooms(overview.directRooms) },
  ] : [
    { from: "pinned", view: "mixed", rooms: rooms(pinned) },
    { from: "direct", view: "direct", rooms: rooms(direct) },
  ]
  const sections = [...following, ...quiet].flatMap((section) => {
    const folded = hidden.networks.includes(section.network.id)
    const visible = rooms(section.rooms.filter((entry) => !folded || entry.visibleWhenFolded))
    return kinds.filter((kind) => kind === "channel" || !hidden.overview).map((kind): RoomList => ({
      from: listOf[kind], view: "network", network: section.network.id, rooms: visible.filter((room) => room.kind === kind),
    }))
  })
  return [...top, ...sections]
}

export function roomNeighbors(lists: readonly RoomList[]) {
  return new Map(lists.flatMap(({ rooms }) => rooms.map((room, index) => [room.id, { up: rooms[index - 1]?.id, down: rooms[index + 1]?.id }] as const)))
}

export function listPlace(state: ListState, list: RoomList, without?: BufferId): Pick<ConversationMove, "view" | "network" | "visible"> {
  const { from, view, network } = list
  const listed = state.buffers.filter((room) => !room.closed && room.kind !== "server" && (room.pinned ? "pinned" : listOf[room.kind]) === from &&
    (view === "mixed" || (view === "network" ? room.network === network : listOf[room.kind] === view)))
  const kept = (rooms: readonly Buffer[]) => rooms.filter((room) => room.id !== without).map((room) => room.id)
  const visible = kept(list.rooms)
  return { view, ...(network !== undefined && { network }), ...(kept(listed).length !== visible.length && { visible }) }
}

export function roomMoves(state: ListState, id: BufferId, hidden: Hidden): { readonly up?: ConversationMove; readonly down?: ConversationMove } {
  const list = roomLists(state, hidden).find(({ rooms }) => rooms.some((room) => room.id === id))
  if (!list) return {}
  const { up, down } = roomNeighbors([list]).get(id) ?? {}
  const place = { from: list.from, to: list.from, ...listPlace(state, list) }
  return { ...(up !== undefined && { up: { ...place, before: up } }), ...(down !== undefined && { down: { ...place, after: down } }) }
}
