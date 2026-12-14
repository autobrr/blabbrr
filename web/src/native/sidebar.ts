import { mentionCount, networkLocation, placeName, sidebarFor, type NetworkSection } from "@/core/presentation"
import type { SessionState } from "@/core/session"

import { topicFor } from "./topic"

export function sidebar({ active, networks, buffers, preferences }: SessionState) {
  const groups = sidebarFor(networks, buffers, active, preferences.gatherMuted)
  const indices = new Map(buffers.map((room, index) => [room.id, index]))
  const indexOf = ({ buffer }: NetworkSection["rooms"][number]) => indices.get(buffer.id)
  function section({ network, server, rooms, foldedBadge, serverBadge, unread, detail, dot, tooltip, holdsActive, up, down }: NetworkSection) {
    return { id: network.id, server: server?.id, rooms: rooms.map(indexOf), foldedBadge, serverBadge, unread, detail, dot, tooltip, holdsActive, up, down }
  }
  const room = buffers.find((entry) => entry.id === active)
  const network = networks.find((entry) => entry.id === room?.network)
  const place = room ? placeName(room, networks) : "blabbrr"
  const location = network && networkLocation(network, room?.kind === "server")
  return {
    pinned: groups.pinned.map(indexOf), direct: groups.direct.map(indexOf),
    pinnedBadge: groups.pinnedBadge, directBadge: groups.directBadge, networksBadge: groups.networksBadge,
    following: groups.following.map(section), quiet: groups.quiet.map(section), mentions: mentionCount(buffers),
    place, topic: room && network ? topicFor(room, place) : null,
    caption: location ? location.where + (location.note ? " is " + location.note : "") : "",
  }
}
