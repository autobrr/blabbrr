import type { NetworkStatus } from "@/protocol"
import { stepped } from "./order"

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
  const order = stepped(group, id, group.indexOf(over) - group.indexOf(id))
  return order && placed(networks.map((entry) => entry.id), order)
}
