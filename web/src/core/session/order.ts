import type { Buffer, BufferId, ConversationMove, ConversationOrder } from "@/protocol"

const listOf = { channel: "channels", query: "direct" } as const

export function movedOrder(order: ConversationOrder, buffers: readonly Buffer[], room: BufferId, move: ConversationMove): ConversationOrder {
  const { from, to, view, before, after, edge } = move
  if (!order[from].includes(room)) return order
  const rooms = new Map(buffers.map((buffer) => [buffer.id, buffer]))
  const visible = move.visible && new Set(move.visible)
  const peers = order[to].filter((id) => {
    const peer = rooms.get(id)
    if (id === room || !peer || peer.closed || peer.kind === "server" || visible?.has(id) === false) return false
    return view === "mixed" || (view === "network" ? peer.network === move.network : listOf[peer.kind] === view)
  })
  const below = after !== undefined || edge === "end"
  const target = before ?? after ?? (below ? peers.at(-1) : peers[0])
  if (target !== undefined && !peers.includes(target)) return order
  if (from === to) {
    const next = [...peers]
    next.splice(target === undefined ? 0 : peers.indexOf(target) + Number(below), 0, room)
    const slots = new Set(next)
    let at = 0
    return { ...order, [to]: order[to].map((id) => (slots.has(id) ? next[at++] ?? id : id)) }
  }
  const list = order[to].filter((id) => id !== room)
  const empty = below && to !== "pinned" ? list.length : 0
  list.splice(target === undefined ? empty : list.indexOf(target) + Number(below), 0, room)
  return { ...order, [from]: order[from].filter((id) => id !== room), [to]: list }
}
