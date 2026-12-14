import { mentionCount, networkLocation, placeName, sidebarFor, waiting, type NetworkSection } from "@/core/presentation"
import type { SessionState } from "@/core/session"

import { topicFor } from "./topic"

export function sidebar({ active, networks, buffers, preferences }: SessionState) {
  const groups = sidebarFor(networks, buffers, active, preferences.gatherMuted)
  const indices = new Map(buffers.map((room, index) => [room.id, index]))
  function section({ network, server, channels, queries, pinned, unread, label, detail, problem, holdsActive, up, down }: NetworkSection) {
    const rooms = [...channels, ...queries].map(({ id }) => ({ index: indices.get(id), pinned: pinned.has(id) }))
    return { id: network.id, server: server?.id, serverWaiting: !!server && waiting(server), rooms, unread, label, detail, problem, holdsActive, up, down }
  }
  const room = buffers.find((entry) => entry.id === active)
  const network = networks.find((entry) => entry.id === room?.network)
  const place = room ? placeName(room, networks) : "blabbrr"
  const location = network && networkLocation(network, room?.kind === "server")
  return {
    following: groups.following.map(section), quiet: groups.quiet.map(section), mentions: mentionCount(buffers),
    place, topic: room && network ? topicFor(room, place) : null,
    caption: location ? location.where + (location.note ? " is " + location.note : "") : "",
  }
}
