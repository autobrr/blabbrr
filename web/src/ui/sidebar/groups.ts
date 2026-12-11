import type { BufferId, NetworkStatus } from "@/protocol"

export type Grouped = { readonly following: readonly NetworkStatus[]; readonly quiet: readonly NetworkStatus[] }

export function groupNetworks(networks: readonly NetworkStatus[], gather: boolean): Grouped {
  if (!gather) {
    return { following: networks, quiet: [] }
  }
  return { following: networks.filter((network) => !network.muted), quiet: networks.filter((network) => network.muted) }
}

export function keptInSight(network: NetworkStatus, open: boolean, holds: (network: NetworkStatus) => boolean, active: BufferId | null): boolean {
  return open || (active !== null && holds(network))
}

export function placed<Id>(all: readonly Id[], order: readonly Id[]): Id[] {
  const moving = new Set(order)
  const queue = order.filter((id) => all.includes(id))
  return all.map((id) => (moving.has(id) ? (queue.shift() ?? id) : id))
}
