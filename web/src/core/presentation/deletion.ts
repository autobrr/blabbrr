import type { Buffer, BufferId, NetworkStatus } from "@/protocol"

export const deleteConversation = "Delete conversation and history…"

const grouped = (count: number) => String(count).replace(/\B(?=(\d{3})+(?!\d))/g, ",")

type Room = Pick<Buffer, "id" | "name" | "kind" | "closed" | "network">

export function conversationDeletion(room: Room, network: string, messages: number | null) {
  const place = `${room.name} on ${network}`
  const history = !messages ? "" : messages === 1 ? " with its 1 message" : ` with all ${grouped(messages)} of its messages`
  const first = room.closed ? "" : room.kind === "channel" ? "leaves the channel and " : "closes the chat and "
  return {
    title: `Delete ${room.name} and its history?`,
    warning: messages === null ? `Counting the messages in ${place}…` : `blabbrr ${first}deletes ${place}${history}. You cannot undo this.`,
    cancel: "Cancel",
    confirm: { label: "Delete", pending: "Deleting" },
    ready: messages !== null,
  }
}

export function deletionFor(buffers: readonly Buffer[], networks: readonly NetworkStatus[], id: BufferId, messages: number | null) {
  const room = buffers.find((entry) => entry.id === id)
  const network = networks.find((entry) => entry.id === room?.network)
  if (!room || !network || room.kind === "server") return null
  return conversationDeletion(room, network.name, messages)
}
