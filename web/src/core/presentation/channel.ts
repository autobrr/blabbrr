import type { ModerationKind } from "@/protocol"

export function channelTitle(name: string) {
  return `${name} settings`
}

export function topicEditor(current: string, draft: string, topicLock: boolean, may: readonly ModerationKind[]) {
  const locked = topicLock && !may.includes("topicLock")
  const text = draft.trim()
  return {
    locked,
    hint: locked ? "The topic is locked. Only channel operators can change it." : "",
    placeholder: locked ? "No topic." : "What the channel is about.",
    action: text === "" && current !== "" ? "Clear the topic" : "Save the topic",
    request: locked || text === current.trim() ? null : { kind: "topic" as const, text },
  }
}
