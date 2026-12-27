import { chatFontFor, type ChatFont, type FontTrial } from "@/core/presentation"

type FontState = { readonly saved: ChatFont["id"]; readonly trial: FontTrial | null }

export type ChatFontController = {
  readonly subscribe: (listener: () => void) => () => void
  readonly getState: () => FontState
  readonly start: () => () => void
  readonly attempt: (id: ChatFont["id"]) => void
  readonly keep: () => void
  readonly cancel: () => void
}

type Environment = {
  readonly document: Document
  readonly storage: Pick<Storage, "getItem" | "setItem">
  readonly load: (family: string) => Promise<boolean>
}

export const chatFontKey = "blabbrr.chatFont"

export function createChatFontController({ document: doc, storage, load }: Environment): ChatFontController {
  const listeners = new Set<() => void>()
  let state: FontState = { saved: read(), trial: null }
  let turn = 0

  function read() {
    try {
      return chatFontFor(storage.getItem(chatFontKey)).id
    } catch {
      return chatFontFor(null).id
    }
  }

  function write(id: string) {
    try {
      storage.setItem(chatFontKey, id)
    } catch {
      return
    }
  }

  function change(next: FontState) {
    const { family } = chatFontFor(next.saved)
    if (family === null) doc.documentElement.style.removeProperty("--chat-font")
    else doc.documentElement.style.setProperty("--chat-font", family)
    state = next
    for (const listener of listeners) listener()
  }

  return {
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    getState: () => state,
    start() {
      const onStorage = ({ key }: StorageEvent) => {
        if (key !== chatFontKey && key !== null) return
        const saved = read()
        change({ saved, trial: state.trial?.id === saved ? null : state.trial })
      }
      doc.defaultView?.addEventListener("storage", onStorage)
      change(state)
      return () => doc.defaultView?.removeEventListener("storage", onStorage)
    },
    attempt(id) {
      const mine = ++turn
      if (id === state.saved) {
        change({ ...state, trial: null })
        return
      }
      const { family } = chatFontFor(id)
      const trial = (status: FontTrial["status"]) => change({ ...state, trial: { id, status } })
      if (family === null) {
        trial("ready")
        return
      }
      trial("loading")
      void load(family).then((loaded) => {
        if (mine === turn) trial(loaded ? "ready" : "failed")
      })
    },
    keep() {
      if (state.trial?.status !== "ready") return
      turn++
      write(state.trial.id)
      change({ saved: state.trial.id, trial: null })
    },
    cancel() {
      turn++
      if (state.trial !== null) change({ ...state, trial: null })
    },
  }
}
