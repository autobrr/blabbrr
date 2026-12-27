import { chatFontFor, type ChatFont, type FontTrial } from "@/core/presentation"
import type { AppearanceSource } from "./controller"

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
  readonly source: Omit<AppearanceSource, "painted">
  readonly load: (family: string) => Promise<boolean>
}

export function createChatFontController({ document: doc, source, load }: Environment): ChatFontController {
  const listeners = new Set<() => void>()
  const read = () => chatFontFor(source.getState().choices.font).id
  let { owner } = source.getState()
  let state: FontState = { saved: read(), trial: null }
  let turn = 0

  function change(next: FontState) {
    const { family } = chatFontFor(next.saved)
    if (family === null) doc.documentElement.style.removeProperty("--chat-font")
    else doc.documentElement.style.setProperty("--chat-font", family)
    state = next
    for (const listener of listeners) listener()
  }

  function follow() {
    const next = source.getState()
    const saved = read()
    const replaced = next.owner !== owner
    if (!replaced && saved === state.saved) return
    owner = next.owner
    if (replaced) turn++
    change({ saved, trial: replaced || state.trial?.id === saved ? null : state.trial })
  }

  return {
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    getState: () => state,
    start() {
      const stop = source.subscribe(follow)
      change({ ...state, saved: read() })
      return stop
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
      source.choose({ font: state.trial.id })
      change({ saved: read(), trial: null })
    },
    cancel() {
      turn++
      if (state.trial !== null) change({ ...state, trial: null })
    },
  }
}
