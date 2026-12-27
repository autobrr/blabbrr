import type { Buffer, BufferId, NetworkId, NetworkStatus, Preferences } from "@/protocol"
import { trustLabel } from "./certificates"
import { closePrivateChat } from "./command"
import { deleteConversation } from "./deletion"
import { groupNetworks } from "./groups"
import { toolLabels } from "./layout"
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

export type RoomCommand = "pause" | "pin" | "unpin" | "up" | "down" | "read" | "mute" | "unmute" | "show" | "hide" | "exclude" | "include" | "settings" | "leave" | "close" | "delete"

function choosesMentions(buffer: Buffer | undefined, supported: boolean): buffer is Buffer {
  return supported && buffer?.mentionsExcluded !== undefined
}

export function roomMenu<Move>(buffer: Buffer, network: NetworkStatus, preferences: Pick<Preferences, "linkPreviews">, { up, down, mentionControls = false }: { readonly up?: Move; readonly down?: Move; readonly mentionControls?: boolean } = {}) {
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
      ...(buffer.kind === "query" && choosesMentions(buffer, mentionControls) ? [buffer.mentionsExcluded ? item("include", "Include in Mentions") : item("exclude", "Exclude from Mentions")] : []),
      ...(buffer.kind === "server" || buffer.previews === "unknown" ? [] : [shown ? item("hide", "Hide link previews") : item("show", "Show link previews")]),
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

type BadgeMode = Preferences["unreadBadges"]

function badge(unread: number, mentions: number, mode: BadgeMode) {
  const count = mentions || (mode === "all" ? unread : 0)
  if (count <= 0) return null
  const title = mentions ? (mentions === 1 ? "1 mention" : `${mentions} mentions`) : `${unread} unread`
  return { mention: mentions > 0, label: count > 999 ? "999+" : String(count), title }
}

export function roomActivity(buffer: Buffer, network: NetworkStatus | undefined, mode: BadgeMode) {
  const muted = buffer.muted || !!network?.muted
  return { muted, waiting: !muted && behind(buffer), badge: muted ? null : badge(buffer.unread, buffer.mentions, mode) }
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
  readonly visibleWhenFolded: boolean
}

const unplaced = Number.MAX_SAFE_INTEGER

const byPlace = (left: Buffer, right: Buffer) => (left.place ?? unplaced) - (right.place ?? unplaced)

function groupActivity(mode: BadgeMode) {
  let unread = 0
  let mentions = 0
  return {
    add(buffer: Buffer) {
      unread += buffer.unread
      mentions += buffer.mentions
    },
    get waiting() { return unread > 0 || mentions > 0 },
    get badge() { return badge(unread, mentions, mode) },
  }
}

function phoneBadge(personal: number, total: number) {
  const count = personal || total
  return count > 0 ? { count, personal: personal > 0 } : null
}

export function sidebarFor(networks: readonly NetworkStatus[], buffers: readonly Buffer[], active: BufferId | null, gather: boolean, mode: BadgeMode = "all") {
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
  const pins = groupActivity(mode)
  const dms = groupActivity(mode)
  const inNetworks = groupActivity(mode)
  const counts = { elsewhere: 0, direct: 0, mentions: 0 }
  let personalElsewhere = 0
  let personalDirect = 0
  const unread: BufferId[] = []
  const channelPins: SidebarEntry[] = []
  const directPins: SidebarEntry[] = []
  const directRooms: SidebarEntry[] = []
  function section(network: NetworkStatus, index: number, group: readonly NetworkStatus[]) {
    const own = byNetwork.get(network.id) ?? []
    const server = own.find((room) => room.kind === "server")
    const rooms: SidebarEntry[] = []
    for (const kind of ["channel", "query"]) {
      for (const buffer of own.filter((room) => room.kind === kind)) {
        const pending = unreadConversation(buffer, network)
        if (pending) {
          const messages = mode === "mentions" ? buffer.mentions : Math.max(buffer.unread, buffer.mentions)
          const group = buffer.pinned ? pins : kind === "query" ? dms : inNetworks
          group.add(buffer)
          unread.push(buffer.id)
          const personal = kind === "query" && !buffer.mentionsExcluded ? messages : buffer.mentions
          if (buffer.id !== active) {
            counts.elsewhere += messages
            personalElsewhere += personal
          }
          if (kind === "query") {
            counts.direct += messages
            personalDirect += personal
          }
          counts.mentions += buffer.mentions
        }
        const visibleWhenFolded = buffer.id === active || pending
        const entry = { network, buffer, visibleWhenFolded }
        if (buffer.pinned) {
          pinned.push(entry)
          if (kind === "query") directPins.push(entry)
          else channelPins.push(entry)
          continue
        }
        if (kind === "query") directRooms.push(entry)
        if (kind === "query" && !(gather && network.muted)) direct.push(entry)
        else rooms.push(entry)
      }
    }
    const activity = server && roomActivity(server, network, mode)
    if (server && activity?.waiting) {
      inNetworks.add(server)
      counts.mentions += server.mentions
      if (server.id !== active) personalElsewhere += server.mentions
    }
    return {
      network, trust: network.phase === "waiting" && network.untrusted ? trustLabel : undefined,
      detail: network.phase === "waiting" ? network.detail : undefined,
      dot: phaseDots[network.phase], tooltip: phaseTooltip(network),
      server, rooms, serverBadge: activity?.badge ?? null,
      unread: own.filter(behind).map((room) => room.id),
      up: group[index - 1]?.id, down: group[index + 1]?.id,
      holdsActive: own.some((room) => room.id === active && !room.pinned),
    }
  }
  const sections = networks.map((network) => {
    const group = quiet.includes(network) ? quiet : following
    return section(network, group.indexOf(network), group)
  })
  const visible = sections.filter(({ network }) => following.includes(network))
  const muted = sections.filter(({ network }) => quiet.includes(network))
  for (const list of [pinned, direct, channelPins, directPins, directRooms]) list.sort((left, right) => byPlace(left.buffer, right.buffer))
  const backBadge = phoneBadge(personalElsewhere, counts.elsewhere)
  const directTab = phoneBadge(personalDirect, counts.direct)
  return {
    pinned, direct, following: visible, quiet: muted,
    overview: { counts: { ...counts, backBadge, directTab }, unread, channelPins, directPins, directRooms },
    unreadGroups: { pinned: pins.waiting, direct: dms.waiting, following: inNetworks.waiting },
    pinnedBadge: pins.badge, directBadge: dms.badge, networksBadge: inNetworks.badge,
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
  const next = nextRow(rooms, active, backwards, waiting)
  return next ? { room: next.id, after: next.readUpTo } : null
}

function nextRow<T extends { readonly id: BufferId }>(rows: readonly T[], active: BufferId | null, backwards: boolean, stops: (row: T) => boolean) {
  const ordered = backwards ? [...rows].reverse() : rows
  const at = ordered.findIndex((row) => row.id === active)
  return [...ordered.slice(at + 1), ...ordered.slice(0, Math.max(at, 0))].find(stops)
}

export type Collapsed = {
  readonly overview?: boolean
  readonly pinned: boolean
  readonly direct: boolean
  readonly following: boolean
  readonly muted: boolean
  readonly networks: readonly NetworkId[]
}

export function conversationTarget(networks: readonly NetworkStatus[], buffers: readonly Buffer[], active: BufferId | null, gather: boolean, collapsed: Collapsed, backwards: boolean): BufferId | null {
  const open = buffers.find((buffer) => buffer.id === active)
  const placed = open?.closed ? buffers.map((buffer) => buffer === open ? { ...open, closed: false } : buffer) : buffers
  const { pinned, direct, following, quiet, overview } = sidebarFor(networks, placed, active, gather)
  const row = ({ buffer }: SidebarEntry, visible: boolean) => ({ id: buffer.id, visible })
  const section = ({ network, server, rooms }: NetworkSection, shown: boolean) => {
    const folded = collapsed.networks.includes(network.id)
    const listed = collapsed.overview ? rooms.filter((entry) => entry.buffer.kind === "channel") : rooms
    return [
      ...(server ? [{ id: server.id, visible: false }] : []),
      ...listed.map((entry) => row(entry, shown && (!folded || entry.visibleWhenFolded))),
    ]
  }
  const top = collapsed.overview
    ? [...overview.channelPins, ...overview.directPins, ...overview.directRooms].map((entry) => row(entry, true))
    : [...pinned.map((entry) => row(entry, !collapsed.pinned)), ...direct.map((entry) => row(entry, !collapsed.direct))]
  const rows = [
    ...top,
    ...following.flatMap((entry) => section(entry, !collapsed.following)),
    ...quiet.flatMap((entry) => section(entry, !collapsed.muted || (entry.holdsActive && !open?.closed))),
  ]
  return nextRow(rows, active, backwards, (entry) => entry.visible)?.id ?? null
}

export type NetworkSection = ReturnType<typeof sidebarFor>["following"][number]

export function initialOf(name: string): string {
  const letter = Array.from(name).find((char) => /[\p{L}\p{N}]/u.test(char))
  return (letter ?? "?").toLocaleUpperCase()
}

const networkItem = <C extends NetworkCommand>(command: C, label: string, checked?: boolean) => ({
  command, label, checked, destructive: command === "remove", opensDialog: command === "manage" || command === "reset" || command === "edit" || command === "remove" || command === "join" || command === "chat",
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

export type NetworkCommand = "join" | "chat" | "server" | "expand" | "collapse" | "read" | "mute" | "unmute" | "notices" | "up" | "down" | "manage" | "reset" | "edit" | "connect" | "disconnect" | "remove"

export function directMenu(rooms: number, canReset: boolean, canManage = false) {
  return [
    ...(canManage ? [[networkItem("manage", toolLabels.manageDirect)]] : []),
    ...(canReset && rooms > 0 ? [[networkItem("reset", "Sort alphabetically")]] : []),
  ]
}

export function networkMenu({ network, server, rooms, unread, up, down }: NetworkSection, folded: boolean, mentionControls = false, canReset = false) {
  const controls = networkControls(network)
  return [
    [
      ...(server ? [networkItem("join", "Join a channel…"), networkItem("chat", "Start a private chat…"), networkItem("server", "Open server messages")] : []),
      folded ? networkItem("expand", "Expand channels") : networkItem("collapse", "Collapse channels"),
      ...(unread.length ? [networkItem("read", "Mark all as read")] : []),
      network.muted ? networkItem("unmute", `Unmute ${network.name}`) : networkItem("mute", `Mute ${network.name}`),
      ...(choosesMentions(server, mentionControls) ? [networkItem("notices", "Include network notices in Mentions", !server.mentionsExcluded)] : []),
    ],
    [
      ...(up === undefined ? [] : [networkItem("up", "Move up")]),
      ...(down === undefined ? [] : [networkItem("down", "Move down")]),
      ...(canReset && rooms.some(({ buffer }) => buffer.kind === "channel") ? [networkItem("reset", "Sort channels alphabetically")] : []),
    ],
    [
      networkItem("edit", "Edit network"),
      controls.power,
    ],
    [networkItem("remove", "Remove network")],
  ].filter((group) => group.length > 0)
}
