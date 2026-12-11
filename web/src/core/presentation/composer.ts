import { messagesOf, type Timeline } from "@/core/timeline"
import { isConversational, type Member, type Message } from "@/protocol"

export function recentSpeakers(timeline: Timeline | null) {
  return timeline === null ? [] : messagesOf(timeline).filter((message) => isConversational(message.kind) && !message.self).reverse()
}

export function replyTarget(speakers: readonly Message[], reply: number | null, direction: -1 | 1) {
  const current = speakers.findIndex((message) => message.id === reply)
  if (direction === 1 && current <= 0) return null
  return speakers[Math.max(current - direction, 0)]
}

export function completionNames(speakers: readonly Message[], members: readonly Member[] | undefined) {
  return [...speakers.map((message) => message.nick), ...(members ?? []).map((member) => member.nick)]
}
