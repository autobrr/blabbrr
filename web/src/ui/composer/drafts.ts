import { useCallback, useSyncExternalStore } from "react"

import { appendMention } from "@/core/presentation"
import type { PendingReply } from "@/core/timeline"
import type { BufferId, QuoteMode } from "@/protocol"

export type DraftState = { readonly text: string; readonly replyTo: PendingReply | null; readonly quote: QuoteMode }

const blank: DraftState = { text: "", replyTo: null, quote: "auto" }
const drafts = new Map<BufferId, DraftState>()
const listeners = new Set<() => void>()

export function changeDraft(buffer: BufferId, change: Partial<DraftState>) {
  drafts.set(buffer, { ...(drafts.get(buffer) ?? blank), ...change })
  for (const listener of [...listeners]) {
    listener()
  }
}

export function mentionInDraft(buffer: BufferId, nick: string) {
  const text = (drafts.get(buffer) ?? blank).text
  changeDraft(buffer, { text: appendMention(text, nick) })
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function useDraft(buffer: BufferId): [DraftState, (change: Partial<DraftState>) => void] {
  const draft = useSyncExternalStore(subscribe, () => drafts.get(buffer) ?? blank)
  const change = useCallback((next: Partial<DraftState>) => changeDraft(buffer, next), [buffer])
  return [draft, change]
}
