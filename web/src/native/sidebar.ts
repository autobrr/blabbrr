import { arrangeLabels, behind, canArrange, canManageChats, canLoadPreviews, closeSwipe, directMenu, mentionCount, networkLocation, placeName, roomActivity, roomMenu, searchRevision, sidebarFor, waiting, type NetworkSection, type RoomCommand } from "@/core/presentation"
import type { Buffer, NetworkId, NetworkStatus } from "@/protocol"
import type { SessionState } from "@/core/session"

import { topicFor } from "./topic"

type State = Pick<SessionState, "link" | "active" | "networks" | "buffers" | "preferences" | "savedPreferences" | "pendingPreviews" | "support">

function sidebar({ link, active, networks, buffers, preferences, support }: State) {
  const groups = sidebarFor(networks, buffers, active, preferences.gatherMuted, preferences.unreadBadges)
  const indices = new Map(buffers.map((room, index) => [room.id, index]))
  const indexOf = ({ buffer }: NetworkSection["rooms"][number]) => indices.get(buffer.id)
  function section({ network, server, rooms, serverBadge, unread, detail, trust, dot, tooltip, holdsActive, up, down }: NetworkSection) {
    const foldedRooms = rooms.filter(entry => entry.visibleWhenFolded).map(indexOf)
    return { id: network.id, server: server?.id, rooms: rooms.map(indexOf), foldedRooms, serverBadge, unread, detail, trust, dot, tooltip, holdsActive, up, down }
  }
  const room = buffers.find((entry) => entry.id === active)
  const network = networks.find((entry) => entry.id === room?.network)
  const place = room ? placeName(room, networks) : "blabbrr"
  const location = network && networkLocation(network, room?.kind === "server", link === "live")
  return {
    counts: groups.overview.counts, unread: groups.overview.unread, unreadGroups: groups.unreadGroups,
    channelPins: groups.overview.channelPins.map(indexOf), directPins: groups.overview.directPins.map(indexOf),
    directRooms: groups.overview.directRooms.map(indexOf),
    pinned: groups.pinned.map(indexOf), direct: groups.direct.map(indexOf),
    arrange: canArrange({ support }) ? arrangeLabels : null,
    directMenu: directMenu(groups.overview.directRooms.length, support["conversation-reset"], canManageChats({ buffers, support })),
    pinnedBadge: groups.pinnedBadge, directBadge: groups.directBadge, networksBadge: groups.networksBadge,
    following: groups.following.map(section), quiet: groups.quiet.map(section), mentions: mentionCount(buffers),
    place, topic: room && network ? topicFor(room, place) : null,
    caption: location ? location.where + (location.note ? " is " + location.note : "") : "",
  }
}

const swipeLabels = { read: "Read", mute: "Mute", unmute: "Unmute", pin: "Pin", unpin: "Unpin", close: closeSwipe } satisfies Partial<Record<RoomCommand, string>>
type Swipe = keyof typeof swipeLabels

function swipes(state: State, room: Buffer, network: NetworkStatus | undefined) {
  const commands = network ? roomMenu(room, network, state.preferences).groups.flat().map((entry) => entry.command) : []
  const offered = (wanted: readonly Swipe[]) => wanted.filter((command) => commands.includes(command)).map((command) => ({ command, label: swipeLabels[command] }))
  return { leading: offered(["read"]), trailing: offered(["mute", "unmute", "pin", "unpin", "close"]) }
}

function channel(state: State, room: Buffer) {
  const { id, network, name, kind, newest, readUpTo, unread, mentions, pinned, closed, previews } = room
  const owner = state.networks.find(entry => entry.id === network)
  return {
    id, network, name, kind, newest, historyVersion: searchRevision(room), readUpTo, unread, mentions, pinned, closed, previews,
    ...roomActivity(room, owner, state.preferences.unreadBadges), behind: behind(room), previewsShown: canLoadPreviews(state, room),
    swipes: swipes(state, room, owner),
  }
}

function badges({ active, networks, buffers, preferences }: State, changed: Set<NetworkId>) {
  const { pinnedBadge, directBadge, networksBadge, following, quiet, overview } = sidebarFor(networks, buffers, active, preferences.gatherMuted, preferences.unreadBadges)
  const sections = [...following, ...quiet].filter(({ network }) => changed.has(network.id))
  return {
    pinnedBadge, directBadge, networksBadge, mentions: mentionCount(buffers), counts: overview.counts,
    sections: Object.fromEntries(sections.map(({ network, serverBadge }) => [network.id, { serverBadge }])),
  }
}

export function roomChanges(state: State, previous?: State, newDay = false) {
  const { buffers, networks, active, preferences } = state
  const full = () => ({ channels: buffers.map((room) => channel(state, room)), sidebar: sidebar(state) })
  if (!previous || buffers.length !== previous.buffers.length ||
      preferences.linkPreviews !== previous.preferences.linkPreviews ||
      preferences.unreadBadges !== previous.preferences.unreadBadges ||
      state.savedPreferences.linkPreviews !== previous.savedPreferences.linkPreviews ||
      state.pendingPreviews !== previous.pendingPreviews ||
      (networks !== previous.networks && networks.some((network) => network.muted !== previous.networks.find((entry) => entry.id === network.id)?.muted))) return full()

  let regroup = newDay || state.link !== previous.link || state.support !== previous.support || networks !== previous.networks || active !== previous.active ||
    preferences.gatherMuted !== previous.preferences.gatherMuted
  const changed = new Set<NetworkId>()
  const edits = []
  if (buffers !== previous.buffers) {
    for (let index = 0; index < buffers.length; index++) {
      const before = previous.buffers[index]
      const room = buffers[index]
      if (before === room) continue
      if (!room || !before || before.id !== room.id) return full()
      edits.push({ index, channel: channel(state, room) })
      regroup ||= before.kind !== room.kind || before.network !== room.network ||
        before.closed !== room.closed || before.pinned !== room.pinned || before.place !== room.place ||
        behind(before) !== behind(room) || before.muted !== room.muted ||
        (room.id === active && (before.name !== room.name || before.topic !== room.topic))
      if ((waiting(before) || waiting(room)) &&
          (before.unread !== room.unread || before.mentions !== room.mentions)) {
        changed.add(room.network)
      }
    }
  }
  return {
    edits: edits.length ? edits : undefined,
    sidebar: regroup ? sidebar(state) : undefined,
    badges: !regroup && changed.size ? badges(state, changed) : undefined,
  }
}
