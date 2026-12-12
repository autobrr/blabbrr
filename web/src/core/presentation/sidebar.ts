import type { Buffer, BufferId, NetworkId, NetworkStatus } from "@/protocol"
import { groupNetworks } from "./groups"

export const behind = (buffer: Buffer) => buffer.mentions > 0 || buffer.unread > 0

export const waiting = (buffer: Buffer) => !buffer.muted && behind(buffer)

export function mentionCount(buffers: readonly Buffer[]) {
  return buffers.reduce((sum, room) => sum + (room.muted ? 0 : room.mentions), 0)
}

export function roomMute(buffer: Buffer, network: NetworkStatus) {
  if (network.muted) {
    return { label: `Unmute ${network.name}`, target: { network: network.id }, muted: false }
  }
  return { label: `${buffer.muted ? "Unmute" : "Mute"} ${buffer.name}`, target: { buffer: buffer.id }, muted: !buffer.muted }
}

export function roomBadge(buffer: Buffer) {
  if (buffer.muted || !behind(buffer)) return null
  if (buffer.mentions > 0) return { mention: true, label: String(buffer.mentions), title: String(buffer.mentions) + " mentions" }
  return { mention: false, label: buffer.unread > 999 ? "999+" : String(buffer.unread), title: String(buffer.unread) + " unread" }
}

const phases = {
  connecting: ["Connecting", "connecting"],
  authenticating: ["Signing in", "signing in"],
  joining: ["Joining channels", "joining channels"],
  ready: ["", ""],
  waiting: ["Reconnecting", "reconnecting"],
  stopped: ["Off", "switched off"],
} satisfies Record<NetworkStatus["phase"], [string, string]>

export function networkLocation(network: NetworkStatus, server: boolean) {
  return { where: server ? "Server notices and commands" : network.name, note: phases[network.phase][1] }
}

export function sidebarFor(networks: readonly NetworkStatus[], buffers: readonly Buffer[], active: BufferId | null, gather: boolean) {
  const { following, quiet } = groupNetworks(networks, gather)
  const rooms = new Map<NetworkId, Buffer[]>()
  for (const buffer of buffers) {
    if (buffer.closed) continue
    const list = rooms.get(buffer.network)
    if (list) list.push(buffer)
    else rooms.set(buffer.network, [buffer])
  }
  function section(network: NetworkStatus, index: number, group: readonly NetworkStatus[]) {
    const own = rooms.get(network.id) ?? []
    const queries = own.filter((room) => room.kind === "query")
    const pinned = new Set(own.filter((room) => room.id === active || waiting(room)).map((room) => room.id))
    return {
      network, label: phases[network.phase][0], detail: network.phase === "waiting" ? network.detail : undefined,
      server: own.find((room) => room.kind === "server"),
      channels: own.filter((room) => room.kind === "channel"), queries, pinned,
      unread: own.filter(behind).map((room) => room.id),
      up: group[index - 1]?.id, down: group[index + 1]?.id,
      holdsActive: own.some((room) => room.id === active),
    }
  }
  return { following: following.map(section), quiet: quiet.map(section) }
}

export type NetworkSection = ReturnType<typeof sidebarFor>["following"][number]

export function initialOf(name: string): string {
  const letter = Array.from(name).find((char) => /[\p{L}\p{N}]/u.test(char))
  return (letter ?? "?").toLocaleUpperCase()
}

const connectionStatus = {
  connecting: "Connecting",
  authenticating: "Signing in",
  joining: "Joining channels",
  ready: "Connected",
  waiting: "Reconnecting",
  stopped: "Switched off",
} as const

export function networkControls(network: NetworkStatus) {
  const stopped = network.phase === "stopped"
  const status = connectionStatus[network.phase]
  return {
    stopped,
    status: network.nick === "" ? status : `${status} as ${network.nick}`,
    power: stopped ? "Connect" : "Disconnect",
    title: `Remove ${network.name}?`,
    warning: `blabbrr leaves ${network.name} and deletes its channels and all their history. You cannot undo this.` +
      (stopped ? "" : " To keep the history, disconnect instead."),
  }
}

export type NetworkCommand = "server" | "expand" | "collapse" | "read" | "mute" | "unmute" | "up" | "down" | "edit" | "connect" | "disconnect" | "remove"

export function networkMenu({ network, server, unread, up, down }: NetworkSection, folded: boolean) {
  const controls = networkControls(network)
  const item = (command: NetworkCommand, label: string) => ({
    command, label, destructive: command === "remove", opensDialog: command === "edit" || command === "remove",
  })
  return [
    [
      ...(server ? [item("server", "Open server messages")] : []),
      folded ? item("expand", "Expand channels") : item("collapse", "Collapse channels"),
      ...(unread.length ? [item("read", "Mark all as read")] : []),
      network.muted ? item("unmute", `Unmute ${network.name}`) : item("mute", `Mute ${network.name}`),
    ],
    [
      ...(up === undefined ? [] : [item("up", "Move up")]),
      ...(down === undefined ? [] : [item("down", "Move down")]),
    ],
    [
      item("edit", "Edit network"),
      item(controls.stopped ? "connect" : "disconnect", controls.power),
    ],
    [item("remove", "Remove network")],
  ].filter((group) => group.length > 0)
}
