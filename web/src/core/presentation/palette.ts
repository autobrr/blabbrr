import type { Buffer, NetworkStatus } from "@/protocol"

import { actions, placesFor, type Docking, type Score } from "./commands"
import { roomBadge } from "./sidebar"

export function paletteGroups(
  score: Score,
  buffers: readonly Buffer[],
  networks: readonly NetworkStatus[],
  active: number | null,
  text: string,
  channel: boolean,
  docking: Docking | null,
) {
  const rooms = placesFor(score, buffers, networks, active, text).map(({ buffer, network, title, value }) => ({
    key: value,
    target: "Room" as const,
    glyph: buffer.kind,
    title,
    room: buffer.id,
    detail: network,
    muted: buffer.muted,
    badge: roomBadge(buffer),
  }))
  const commands = actions(score, text, channel, docking).map(({ key, title, shortcut, target }) => ({ key, title, shortcut, target, glyph: key }))
  return [
    { heading: "Go to", items: rooms },
    { heading: "Do", items: commands },
  ].filter((group) => group.items.length > 0)
}
