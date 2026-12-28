import type { Buffer, NetworkStatus, Preferences } from "@/protocol"

import { actions, placesFor, type Docking, type Score } from "./commands"
import { roomActivity, unreadConversation } from "./sidebar"
import type { Wording } from "./wording"

export function paletteGroups(
  score: Score,
  buffers: readonly Buffer[],
  networks: readonly NetworkStatus[],
  active: number | null,
  text: string,
  channel: boolean,
  docking: Docking | null,
  wording: Wording,
  mode: Preferences["unreadBadges"] = "all",
  canManage = false,
) {
  const byId = new Map(networks.map(network => [network.id, network]))
  const rooms = placesFor(score, buffers, networks, active, text).map(({ buffer, network, title, value }) => ({
    key: value,
    target: "Room" as const,
    glyph: buffer.kind,
    title,
    room: buffer.id,
    detail: network,
    network: buffer.network,
    ...roomActivity(buffer, byId.get(buffer.network), mode),
  }))
  const unread = buffers.some(room => unreadConversation(room, byId.get(room.network)))
  const commands = actions(score, text, channel, docking, unread, wording, canManage).map(item => ({ ...item, glyph: item.key }))
  return [
    { heading: "Go to", items: rooms },
    { heading: "Do", items: commands },
  ].filter((group) => group.items.length > 0)
}
