import { createRef, useCallback, useSyncExternalStore } from "react"

import { appendMention, createEmojiEditor, createComposer, insertLink } from "@/core/presentation"
import type { PendingReply } from "@/core/timeline"
import { guardDraft, type Attachment, type BufferId, type QuoteMode } from "@/protocol"

export type DraftState = { readonly text: string; readonly replyTo: PendingReply | null; readonly quote: QuoteMode }

const blank: DraftState = { text: "", replyTo: null, quote: "auto" }

type Port = Parameters<typeof createComposer>[0] & {
  attach(buffer: BufferId, files: readonly Attachment[], attached: (link: string) => void, retry?: number, picked?: boolean): Promise<void>
}

export function createDrafts(port: Port) {
  const commands = createComposer(port)
  const input = createRef<HTMLTextAreaElement>()
  let shown: BufferId | null = null
  let placed: { buffer: BufferId; text: string; caret: number } | null = null
  let caretMoved: ((caret: number) => void) | null = null
  let selection: { buffer: BufferId; text: string; range: Parameters<HTMLTextAreaElement["setSelectionRange"]> } | null = null
  let pendingFocus: HTMLTextAreaElement | null = null
  let typing = false
  const drafts = new Map<BufferId, DraftState>()
  const listeners = new Set<() => void>()
  const read = (buffer: BufferId) => drafts.get(buffer) ?? blank
  let drafted: readonly BufferId[] = []
  const unsent = (rooms: readonly { readonly id: BufferId }[]) => commands.running() || rooms.some(({ id }) => drafted.includes(id))

  function restoreSelection(buffer: BufferId) {
    const field = input.current
    const saved = selection
    selection = null
    if (!field) return
    shown = buffer
    if (saved?.buffer === buffer) {
      if (saved.text === field.value) field.setSelectionRange(...saved.range)
      else field.setSelectionRange(field.value.length, field.value.length)
    }
    return () => {
      shown = null
      selection = {
        buffer, text: field.value,
        range: [field.selectionStart, field.selectionEnd, field.selectionDirection],
      }
    }
  }

  function change(buffer: BufferId, patch: Partial<DraftState>, recalling = false) {
    commands.edited(buffer, recalling)
    if (patch.text) {
      const replacement = guardDraft(patch.text)
      if (replacement !== null) patch = { ...patch, text: replacement }
    }
    if (patch === blank) drafts.delete(buffer)
    else drafts.set(buffer, { ...read(buffer), ...patch })
    drafted = [...drafts].filter(([, { text, replyTo }]) => text !== "" || replyTo !== null).map(([id]) => id)
    listeners.forEach((listener) => listener())
  }

  function mention(buffer: BufferId, nick: string, focus: "skip" | "now" | "onReturn") {
    change(buffer, { text: appendMention(read(buffer).text, nick) })
    pendingFocus = focus === "onReturn" ? input.current : null
    if (focus === "now") input.current?.focus({ preventScroll: true })
  }

  function attach(buffer: BufferId, files: readonly File[], retry?: number, picked?: boolean) {
    return port.attach(buffer, files.map((file) => ({ name: file.name, size: file.size, file })), (link) => {
      const { text } = read(buffer)
      const field = shown === buffer ? input.current : null
      const next = insertLink(text, field?.value === text ? field.selectionStart : text.length, link)
      placed = field ? { buffer, text: next.text, caret: next.caret } : null
      if (field) caretMoved?.(next.caret)
      change(buffer, { text: next.text })
    }, retry, picked)
  }

  function onCaret(listener: (caret: number) => void) {
    caretMoved = listener
    return () => {
      if (caretMoved === listener) caretMoved = null
    }
  }

  function takeCaret(buffer: BufferId, text: string) {
    const wanted = placed
    if (wanted?.buffer !== buffer) return null
    placed = null
    return wanted.text === text ? wanted.caret : null
  }

  function takeFocus() {
    const target = pendingFocus
    pendingFocus = null
    return target === input.current ? target : null
  }

  function keepTyping() {
    typing = input.current !== null && input.current === document.activeElement
  }

  function takeTyping() {
    const kept = typing
    typing = false
    return kept
  }

  return {
    emoji: createEmojiEditor(), picker: createRef<HTMLInputElement>(), commands, change, mention, attach, takeCaret, onCaret, read, unsent, drafted: () => drafted, input, takeFocus, keepTyping, takeTyping, restoreSelection,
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
  return { draft, input: store.input, picker: store.picker, change, clear: () => change(blank), ...command }
}
