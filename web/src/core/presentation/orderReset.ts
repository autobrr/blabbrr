import type { Buffer, NetworkId, NetworkStatus } from "@/protocol"

type State = {
  readonly networks: readonly NetworkStatus[]
  readonly buffers: readonly Buffer[]
  readonly support: { readonly "conversation-reset": boolean }
}

export function orderReset({ networks, buffers, support }: State, channelsOf: NetworkId | null) {
  const network = networks.find((entry) => entry.id === channelsOf)
  const listed = buffers.some((room) => !room.closed && !room.pinned &&
    (channelsOf === null ? room.kind === "query" : room.kind === "channel" && room.network === network?.id))
  if (!support["conversation-reset"] || !listed) return null
  return {
    title: network ? `Sort channels on ${network.name} alphabetically?` : "Sort direct messages alphabetically?",
    warning: `This replaces the order you chose. New ${network ? "channels" : "conversations"} are sorted too. Pinned conversations stay where they are.`,
    cancel: "Cancel",
    confirm: { label: "Sort", pending: "Sorting" },
  }
}
