import type { ModerationKind } from "@/protocol"

export function channelTitle(name: string) {
  return `${name} settings`
}

export function topicText(draft: string) {
  return draft.replace(/[\r\n]+/g, " ")
}

export function topicEditor(current: string, draft: string, topicLock: boolean, may: readonly ModerationKind[], base = current) {
  const locked = topicLock && !may.includes("topicLock")
  const input = topicText(draft)
  const text = input.trim()
  return {
    text: input,
    locked,
    hint: locked ? "The topic is locked. Only channel operators can change it." : "",
    placeholder: locked ? "No topic." : "What the channel is about.",
    action: text === "" && current !== "" ? "Clear the topic" : "Save the topic",
    request: locked || text === current.trim() ? null : { kind: "topic" as const, text, ...(base === current ? {} : { from: base }) },
  }
}
