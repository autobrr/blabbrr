import { createRef, useCallback, useSyncExternalStore } from "react"

import { appendMention, createComposer } from "@/core/presentation"
import type { PendingReply } from "@/core/timeline"
import type { BufferId, QuoteMode } from "@/protocol"

export type DraftState = { readonly text: string; readonly replyTo: PendingReply | null; readonly quote: QuoteMode }

const blank: DraftState = { text: "", replyTo: null, quote: "auto" }

export function createDrafts(port: Parameters<typeof createComposer>[0]) {
  const commands = createComposer(port)
  const input = createRef<HTMLTextAreaElement>()
  let selection: { buffer: BufferId; text: string; range: Parameters<HTMLTextAreaElement["setSelectionRange"]> } | null = null
  let pendingFocus: HTMLTextAreaElement | null = null
  const drafts = new Map<BufferId, DraftState>()
  const listeners = new Set<() => void>()
  const read = (buffer: BufferId) => drafts.get(buffer) ?? blank

  function restoreSelection(buffer: BufferId) {
    const field = input.current
    const saved = selection
    selection = null
    if (!field) return
    if (saved?.buffer === buffer) {
      if (saved.text === field.value) field.setSelectionRange(...saved.range)
      else field.setSelectionRange(field.value.length, field.value.length)
    }
    return () => {
      selection = {
        buffer, text: field.value,
        range: [field.selectionStart, field.selectionEnd, field.selectionDirection],
      }
    }
  }

  function change(buffer: BufferId, patch: Partial<DraftState>, recalling = false) {
    commands.edited(buffer, recalling)
    if (patch === blank) drafts.delete(buffer)
    else drafts.set(buffer, { ...read(buffer), ...patch })
    listeners.forEach((listener) => listener())
  }

  function mention(buffer: BufferId, nick: string, focus: "skip" | "now" | "onReturn") {
    change(buffer, { text: appendMention(read(buffer).text, nick) })
    pendingFocus = focus === "onReturn" ? input.current : null
    if (focus === "now") input.current?.focus({ preventScroll: true })
  }

  function takeFocus() {
    const target = pendingFocus
    pendingFocus = null
    return target === input.current ? target : null
  }

  return {
    commands, change, mention, read, input, takeFocus, restoreSelection,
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
  return { draft, input: store.input, change, clear: () => change(blank), ...command }
}
