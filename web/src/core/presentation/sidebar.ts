import type { Buffer, BufferId, NetworkId, NetworkStatus, Preferences } from "@/protocol"
import { trustLabel } from "./certificates"
import { closePrivateChat } from "./command"
import { deleteConversation } from "./deletion"
import { groupNetworks } from "./groups"
import { choiceFor, previewsShown } from "./previews"

export const behind = (buffer: Buffer) => buffer.mentions > 0 || buffer.unread > 0

export const waiting = (buffer: Buffer) => !buffer.muted && behind(buffer)

export function unreadConversation(buffer: Buffer, network: NetworkStatus | undefined) {
  return !buffer.closed && buffer.kind !== "server" && !!network && !network.muted && waiting(buffer)
}

function roomMute(buffer: Buffer, network: NetworkStatus) {
  if (network.muted) {
    return { label: `Unmute ${network.name}`, target: { network: network.id }, muted: false }
  }
  return { label: `${buffer.muted ? "Unmute" : "Mute"} ${buffer.name}`, target: { buffer: buffer.id }, muted: !buffer.muted }
}

export type RoomCommand = "pause" | "pin" | "unpin" | "up" | "down" | "read" | "mute" | "unmute" | "show" | "hide" | "settings" | "leave" | "close" | "delete"

export function roomMoves(buffer: Buffer, peers: readonly Buffer[], index: number) {
  const neighbor = (offset: number) => {
    const peer = index < 0 ? undefined : peers[index + offset]
    return peer && !!peer.pinned === !!buffer.pinned ? peer.id : undefined
  }
  return { up: neighbor(-1), down: neighbor(1) }
}

export function roomMenu(buffer: Buffer, network: NetworkStatus, preferences: Pick<Preferences, "linkPreviews">, { up, down }: Partial<ReturnType<typeof roomMoves>> = {}) {
  const mute = roomMute(buffer, network)
  const shown = previewsShown(preferences, buffer)
  const preview = {
    choice: choiceFor(preferences, buffer, !shown),
    notice: shown ? `Links in ${buffer.name} stay plain now` : `Links in ${buffer.name} show a preview now`,
  }
  const item = (command: RoomCommand, label: string) => ({
    command, label, destructive: command === "leave" || command === "delete", opensDialog: command === "settings" || command === "pause" || command === "delete",
  })
  const groups = [
    [
      ...(behind(buffer) ? [item("read", "Mark as read")] : []),
      item(mute.muted ? "mute" : "unmute", mute.label),
      ...(mute.muted && buffer.kind !== "server" ? [item("pause", "Mute for…")] : []),
      ...(buffer.kind === "server" ? [] : [shown ? item("hide", "Hide link previews") : item("show", "Show link previews")]),
    ],
    buffer.kind === "server" || buffer.closed ? [] : [
      buffer.pinned ? item("unpin", "Unpin conversation") : item("pin", "Pin conversation"),
      ...(up !== undefined ? [item("up", "Move up")] : []),
      ...(down !== undefined ? [item("down", "Move down")] : []),
    ],
    buffer.kind === "channel" && !buffer.closed ? [item("settings", "Channel settings")] : [],
    [
      ...(buffer.kind === "query" && !buffer.closed ? [item("close", closePrivateChat)] : []),
      ...(buffer.kind === "channel" ? [item("leave", `Leave ${buffer.name}`)] : []),
      ...(buffer.kind === "server" ? [] : [item("delete", deleteConversation)]),
    ],
  ].filter((group) => group.length > 0)
  return { groups, mute, preview, up, down, pinned: !!buffer.pinned }
}

export function roomBadge(buffer: Buffer, overview = false) {
  if (buffer.muted || !behind(buffer)) return null
  if (overview) return totalBadge([buffer])
  if (buffer.mentions > 0) return { mention: true, label: String(buffer.mentions), title: String(buffer.mentions) + " mentions" }
  return { mention: false, label: buffer.unread > 999 ? "999+" : String(buffer.unread), title: String(buffer.unread) + " unread" }
}

export type NetworkDot = "none" | "problem" | "busy" | "off"

const locationNotes = {
  connecting: "connecting",
  authenticating: "signing in",
  joining: "joining channels",
  ready: "",
  waiting: "reconnecting",
  stopped: "switched off",
} satisfies Record<NetworkStatus["phase"], string>

const phaseDots = {
  connecting: "busy",
  authenticating: "busy",
  joining: "busy",
  ready: "none",
  waiting: "problem",
  stopped: "off",
} satisfies Record<NetworkStatus["phase"], NetworkDot>

const connectionStatus = {
  connecting: "Connecting",
  authenticating: "Signing in",
  joining: "Joining channels",
  ready: "Connected",
  waiting: "Reconnecting",
  stopped: "Switched off",
} satisfies Record<NetworkStatus["phase"], string>

function phaseTooltip(network: NetworkStatus): string | undefined {
  if (network.phase === "ready") return undefined
  const status = connectionStatus[network.phase]
  if (network.phase === "waiting" && network.detail) return `${status}: ${network.detail}`
  return status
}

export function networkLocation(network: NetworkStatus, server: boolean, live: boolean) {
  const title = server ? "Server notices and commands" : network.name
  const operator = live && network.phase === "ready" && network.operator
  return { where: operator ? "IRC operator · " + title : title, note: locationNotes[network.phase] }
}

type SidebarEntry = {
  readonly network: NetworkStatus
  readonly buffer: Buffer
  readonly peers: readonly Buffer[]
  readonly index: number
  readonly visibleWhenFolded: boolean
}

function totalBadge(rooms: readonly Buffer[]) {
  let total = 0
  let mentions = 0
  for (const room of rooms) {
    if (!waiting(room)) continue
    total += Math.max(room.unread, room.mentions)
    mentions += room.mentions
  }
  if (!total) return null
  return {
    label: total > 999 ? "999+" : String(total), mention: mentions > 0,
    title: mentions ? `${total} unread, ${mentions} mentions` : `${total} unread`,
  }
}

export function sidebarFor(networks: readonly NetworkStatus[], buffers: readonly Buffer[], active: BufferId | null, gather: boolean) {
  const { following, quiet } = groupNetworks(networks, gather)
  const byNetwork = new Map<NetworkId, Buffer[]>()
  for (const buffer of buffers) {
    if (buffer.closed) continue
    const list = byNetwork.get(buffer.network)
    if (list) list.push(buffer)
    else byNetwork.set(buffer.network, [buffer])
  }
  const pinned: SidebarEntry[] = []
  const direct: SidebarEntry[] = []
  const inNetworks: Buffer[] = []
  const counts = { elsewhere: 0, direct: 0, mentions: 0 }
  const unread: BufferId[] = []
  const channelPins: SidebarEntry[] = []
  const directPins: SidebarEntry[] = []
  const directRooms: SidebarEntry[] = []
  function section(network: NetworkStatus, index: number, group: readonly NetworkStatus[]) {
    const own = byNetwork.get(network.id) ?? []
    const server = own.find((room) => room.kind === "server")
    const rooms: SidebarEntry[] = []
    for (const kind of ["channel", "query"]) {
      const peers = own.filter((room) => room.kind === kind)
      peers.forEach((buffer, index) => {
        const pending = unreadConversation(buffer, network)
        if (pending) {
          const messages = Math.max(buffer.unread, buffer.mentions)
          unread.push(buffer.id)
          if (buffer.id !== active) counts.elsewhere += messages
          if (kind === "query") counts.direct += messages
          counts.mentions += buffer.mentions
        }
        const visibleWhenFolded = buffer.id === active || pending
        const entry = { network, buffer, peers, index, visibleWhenFolded }
        if (kind === "query") {
          if (buffer.pinned) directPins.push(entry)
          else directRooms.push(entry)
        } else if (buffer.pinned && !(gather && network.muted)) channelPins.push(entry)
        if (gather && network.muted) rooms.push(entry)
        else if (buffer.pinned) pinned.push(entry)
        else if (kind === "query") direct.push(entry)
        else rooms.push(entry)
      })
    }
    if (!network.muted) {
      if (server) inNetworks.push(server)
      for (const { buffer } of rooms) inNetworks.push(buffer)
    }
    return {
      network, trust: network.phase === "waiting" && network.untrusted ? trustLabel : undefined,
      detail: network.phase === "waiting" ? network.detail : undefined,
      dot: phaseDots[network.phase], tooltip: phaseTooltip(network),
      server, rooms, serverBadge: server ? roomBadge(server) : null,
      unread: own.filter(behind).map((room) => room.id),
      up: group[index - 1]?.id, down: group[index + 1]?.id,
      holdsActive: own.some((room) => room.id === active),
    }
  }
  const visible = following.map(section)
  const muted = quiet.map(section)
  return {
    pinned, direct, following: visible, quiet: muted,
    overview: { counts, unread, channelPins, directPins, directRooms },
    pinnedBadge: totalBadge(pinned.map(entry => entry.buffer)), directBadge: totalBadge(direct.map(entry => entry.buffer)),
    networksBadge: totalBadge(inNetworks),
  }
}

export function unreadTarget(networks: readonly NetworkStatus[], buffers: readonly Buffer[], active: BufferId | null, gather: boolean, backwards: boolean) {
  const { pinned, direct, following, quiet } = sidebarFor(networks, buffers, active, gather)
  const rooms = [
    ...pinned.map(entry => entry.buffer), ...direct.map(entry => entry.buffer),
    ...[...following, ...quiet].flatMap(({ server, rooms }) => [
      ...(server ? [server] : []), ...rooms.map(entry => entry.buffer),
    ]),
  ]
  if (backwards) rooms.reverse()
  const at = rooms.findIndex((entry) => entry.id === active)
  const next = [...rooms.slice(at + 1), ...rooms.slice(0, Math.max(at, 0))].find(waiting)
  return next ? { room: next.id, after: next.readUpTo } : null
}

export type NetworkSection = ReturnType<typeof sidebarFor>["following"][number]

export function initialOf(name: string): string {
  const letter = Array.from(name).find((char) => /[\p{L}\p{N}]/u.test(char))
  return (letter ?? "?").toLocaleUpperCase()
}

const networkItem = <C extends NetworkCommand>(command: C, label: string) => ({
  command, label, destructive: command === "remove", opensDialog: command === "edit" || command === "remove" || command === "join" || command === "chat",
})

export function networkControls(network: NetworkStatus) {
  const stopped = network.phase === "stopped"
  const status = connectionStatus[network.phase]
  const power = stopped ? networkItem("connect", "Connect") : networkItem("disconnect", "Disconnect")
  return {
    stopped,
    dot: phaseDots[network.phase],
    tooltip: phaseTooltip(network),
    status: network.nick === "" ? status : `${status} as ${network.nick}`,
    power,
    actions: [networkItem("edit", "Edit"), power, networkItem("remove", "Remove")],
    removal: {
      title: `Remove ${network.name}?`,
      warning: `blabbrr leaves ${network.name} and deletes its channels and all their history. You cannot undo this.` +
        (stopped ? "" : " To keep the history, disconnect instead."),
      cancel: "Cancel",
      disconnect: stopped ? null : { label: "Disconnect instead", pending: "Disconnecting" },
      remove: { label: "Remove", pending: "Removing" },
    },
  }
}

export type NetworkCommand = "join" | "chat" | "server" | "expand" | "collapse" | "read" | "mute" | "unmute" | "up" | "down" | "edit" | "connect" | "disconnect" | "remove"

export function networkMenu({ network, server, unread, up, down }: NetworkSection, folded: boolean) {
  const controls = networkControls(network)
  return [
    [
      ...(server ? [networkItem("join", "Join a channel…"), networkItem("chat", "Start a private chat…"), networkItem("server", "Open server messages")] : []),
      folded ? networkItem("expand", "Expand channels") : networkItem("collapse", "Collapse channels"),
      ...(unread.length ? [networkItem("read", "Mark all as read")] : []),
      network.muted ? networkItem("unmute", `Unmute ${network.name}`) : networkItem("mute", `Mute ${network.name}`),
    ],
    [
      ...(up === undefined ? [] : [networkItem("up", "Move up")]),
      ...(down === undefined ? [] : [networkItem("down", "Move down")]),
    ],
    [
      networkItem("edit", "Edit network"),
      controls.power,
    ],
    [networkItem("remove", "Remove network")],
  ].filter((group) => group.length > 0)
}
