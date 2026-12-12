import type { NetworkStatus } from "@/protocol"
import { moved } from "./order"

export type Grouped = { readonly following: readonly NetworkStatus[]; readonly quiet: readonly NetworkStatus[] }

export function groupNetworks(networks: readonly NetworkStatus[], gather: boolean): Grouped {
  if (!gather) {
    return { following: networks, quiet: [] }
  }
  return { following: networks.filter((network) => !network.muted), quiet: networks.filter((network) => network.muted) }
}

export function placed<Id>(all: readonly Id[], order: readonly Id[]): Id[] {
  const moving = new Set(order)
  const queue = order.filter((id) => all.includes(id))
  return all.map((id) => (moving.has(id) ? (queue.shift() ?? id) : id))
}

export function networkOrder(networks: readonly NetworkStatus[], gather: boolean, id: number, over: number): number[] | null {
  const { following, quiet } = groupNetworks(networks, gather)
  const group = (following.some((entry) => entry.id === id) ? following : quiet).map((entry) => entry.id)
  const from = group.indexOf(id)
  const to = group.indexOf(over)
  if (from === -1 || to === -1 || from === to) return null
  return placed(networks.map((entry) => entry.id), moved(group, from, to))
}
