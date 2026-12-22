import type { Buffer, MentionPreview, NetworkStatus } from "@/protocol"

import { actionLabels } from "./layout"
import { placeName } from "./topic"
import { addTyped, cleaned, createSaver, maxLength, minLength, runes, sameWord } from "./words"

export const pingLabels = {
  title: "What pings you",
  device: "This device",
  hint: "A message mentions you when it has your nick or one of these words or phrases on its own, in any case. New words count from now on.",
  list: "Words that ping you",
  always: "Your nick always pings you",
  placeholder: "Add a word or phrase",
  input: "Add a word or phrase that pings you",
  add: "Add",
  undo: "Undo",
  jump: "Jump to this message",
}

export const checkingDevice = "Checking this device."

export function deviceAlert(on: boolean, busy: boolean) {
  return on
    ? { hint: "This device gets a notification when someone mentions you or sends you a private message.", action: busy ? "Turning off" : "Stop notifying this device" }
    : { hint: "Get a notification on this device when someone mentions you or sends you a private message.", action: busy ? "Turning on" : "Notify me on this device" }
}

type Port = {
  formFailure?: () => (error: unknown) => void
  read: () => Promise<readonly string[]>
  save: (words: readonly string[]) => Promise<readonly string[]>
  preview: (words: readonly string[]) => Promise<MentionPreview>
}

type State = {
  readonly ready: boolean
  readonly words: readonly string[]
  readonly draft: string
  readonly removed: { word: string; at: number } | null
  readonly problem: string | null
  readonly summary: string | null
  readonly hits: MentionPreview["hits"]
  readonly loading: boolean
}

export type PingAction =
  | { kind: "refresh" | "enter" | "leave" | "submit" | "undo" }
  | { kind: "type" | "paste" | "remove"; text: string }

const initial: State = { ready: false, words: [], draft: "", removed: null, problem: null, summary: null, hits: [], loading: false }
const separator = /[,;\n]/
export const isWordList = (text: string) => separator.test(text)

function summary({ scanned, count }: MentionPreview, trying: string | null) {
  const subject = trying === null ? "your words" : `“${trying}”`
  const recent = scanned === 1 ? "In the last message" : `In the last ${scanned.toLocaleString()} messages`
  return count === 0
    ? `${recent}, ${subject} would not have pinged you.`
    : `${recent}, ${subject} would have pinged you ${count === 1 ? "once" : `${count.toLocaleString()} times`}.`
}

export function createPingEditor(port: Port) {
  let state = initial
  let active = false
  let saving = false
  let failure: ((error: unknown) => void) | undefined
  let read = 0
  let preview = 0
  let showing: string | readonly string[] | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  const listeners = new Set<() => void>()
  function update(patch: Partial<State>) {
    state = { ...state, ...patch }
    listeners.forEach((listener) => listener())
  }

  function cancelPreview() {
    clearTimeout(timer)
    showing = null
    preview++
  }

  function showExamples() {
    if (!active || !state.ready) return
    const typed = cleaned(state.draft)
    const length = runes(typed)
    const valid = length >= minLength && length <= maxLength && !isWordList(typed)
    const trying = valid && !state.words.some((word) => sameWord(word, typed)) ? typed : null
    const query = trying ?? state.words
    if (query === showing) return
    cancelPreview()
    const request = preview
    showing = query
    const words = typeof query === "string" ? [query] : query
    if (!words.length) {
      update({ summary: null, hits: [], loading: false })
      return
    }
    update({ summary: "Looking through recent messages", hits: [], loading: true })
    const run = () => {
      void port.preview(words).then((result) => {
        if (request === preview) update({ summary: summary(result, trying), hits: result.hits, loading: false })
      }, (error: unknown) => {
        if (request === preview) update({ summary: error instanceof Error ? error.message : actionLabels.failed, loading: false })
      })
    }
    if (trying === null) run()
    else timer = setTimeout(run, 300)
  }

  async function refresh(problem: string | null = null) {
    if (saving) return
    const request = ++read
    cancelPreview()
    update({ ready: false, problem, summary: null, hits: [], loading: false })
    try {
      const words = await port.read()
      if (read !== request) return
      update({ ready: true, words })
      showExamples()
    } catch {
      if (read === request) update({ problem: "Your words did not load. Close Settings and open it again." })
    }
  }

  const saver = createSaver(port.save, {
    saved(words) {
      saving = false
      failure = undefined
      if (words.length !== state.words.length || words.some((word, i) => word !== state.words[i])) {
        update({ words })
        showExamples()
      }
    },
    failed(error) {
      saving = false
      failure?.(error)
      failure = undefined
      update({ removed: null })
      void refresh(error instanceof Error ? `Not saved: ${error.message}` : "Not saved. Try again.")
    },
  })

  function change(words: readonly string[], removed: State["removed"]) {
    saving = true
    failure = port.formFailure?.()
    update({ words, removed, problem: null })
    saver.want(words)
    showExamples()
  }

  function add(value: string, rest: string, fallback: string) {
    const result = addTyped(state.words, value)
    if (result.problem !== null) {
      update({ draft: fallback, problem: result.problem, removed: null })
      showExamples()
      return
    }
    const repeated = result.already[0]
    update({ draft: rest, removed: null, problem: !result.added.length && repeated !== undefined ? `“${repeated}” already pings you.` : null })
    if (result.added.length) change(result.words, null)
    else showExamples()
  }

  function dispatch(action: PingAction) {
    if (action.kind === "refresh") return void refresh()
    if (action.kind === "enter") {
      active = true
      showExamples()
      return
    }
    if (action.kind === "leave") {
      active = false
      cancelPreview()
      update({ ...initial, ready: state.ready, words: state.words })
      return
    }
    if (!active || !state.ready) return
    switch (action.kind) {
      case "type": {
        const parts = action.text.split(separator)
        if (parts.length > 1) {
          const rest = parts.pop() ?? ""
          add(parts.join(","), rest.trimStart(), action.text)
          return
        }
        update({ draft: action.text })
        showExamples()
        return
      }
      case "paste":
        add(`${state.draft},${action.text}`, "", state.draft)
        return
      case "submit":
        add(state.draft, "", state.draft)
        return
      case "remove": {
        const at = state.words.indexOf(action.text)
        if (at >= 0) change(state.words.filter((word) => word !== action.text), { word: action.text, at })
        return
      }
      case "undo": {
        const { removed, words } = state
        if (removed && !words.some((word) => sameWord(word, removed.word))) {
          change([...words.slice(0, removed.at), removed.word, ...words.slice(removed.at)], null)
        }
      }
    }
  }

  return {
    dispatch,
    get: () => state,
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => { listeners.delete(listener) }
    },
  }
}

export type PingEditor = ReturnType<typeof createPingEditor>

export function pingPanel(state: State, networks: readonly NetworkStatus[], buffers: readonly Buffer[]) {
  const hits = state.hits.flatMap(({ message, before, match, after }) => {
    const room = buffers.find((entry) => entry.id === message.buffer)
    return room ? [{ id: message.id, buffer: message.buffer, nick: message.nick, where: placeName(room, networks), before, match, after }] : []
  })
  return {
    labels: pingLabels,
    ready: state.ready,
    draft: state.draft,
    canAdd: state.ready && cleaned(state.draft) !== "",
    nicks: [...new Set(networks.map((network) => network.nick).filter(Boolean))],
    words: state.words.map((word) => ({ word, remove: `Stop pinging on “${word}”` })),
    undo: state.removed === null ? null : `“${state.removed.word}” no longer pings you.`,
    problem: state.problem,
    summary: hits.length < state.hits.length ? null : state.summary,
    loading: state.loading,
    hits,
  }
}
