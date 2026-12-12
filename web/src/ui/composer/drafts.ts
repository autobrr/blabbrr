import { useCallback, useSyncExternalStore } from "react"

import { appendMention, createComposer } from "@/core/presentation"
import type { PendingReply } from "@/core/timeline"
import type { BufferId, QuoteMode } from "@/protocol"

export type DraftState = { readonly text: string; readonly replyTo: PendingReply | null; readonly quote: QuoteMode }

const blank: DraftState = { text: "", replyTo: null, quote: "auto" }

export function createDrafts(port: Parameters<typeof createComposer>[0]) {
  const commands = createComposer(port)
  const drafts = new Map<BufferId, DraftState>()
  const listeners = new Set<() => void>()
  const read = (buffer: BufferId) => drafts.get(buffer) ?? blank

  function change(buffer: BufferId, patch: Partial<DraftState>) {
    commands.edited(buffer)
    if (patch === blank) drafts.delete(buffer)
    else drafts.set(buffer, { ...read(buffer), ...patch })
    listeners.forEach((listener) => listener())
  }

  function mention(buffer: BufferId, nick: string) {
    change(buffer, { text: appendMention(read(buffer).text, nick) })
  }

  return {
    commands, change, mention, read,
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
  }
}

export function useDraft(store: ReturnType<typeof createDrafts>, buffer: BufferId) {
  const draft = useSyncExternalStore(store.subscribe, () => store.read(buffer))
  const command = useSyncExternalStore(store.commands.subscribe, () => store.commands.state(buffer))
  const change = useCallback((patch: Partial<DraftState>) => store.change(buffer, patch), [store, buffer])
  return { draft, change, clear: () => change(blank), ...command }
}
