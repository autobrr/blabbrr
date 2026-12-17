import type { Timeline } from "@/core/timeline"
import type { ChannelSettings, Moderated, ListName, Message, MessageId, Moderation, ModerationKind } from "@/protocol"

export type Settings = ChannelSettings["settings"]

export type Switch = "inviteOnly" | "moderated" | "topicLock"

export type Slot = Switch | "topic" | "key" | "limit" | `${ListName} ${string}`

export type Change = { readonly state: "sending"; readonly action: Moderation } | { readonly state: "landed"; readonly action: Moderation } | { readonly state: "failed"; readonly reason: string }

export type Changes = ReadonlyMap<Slot, Change>

export const switches: ReadonlyArray<{ readonly kind: Switch; readonly label: string; readonly hint: string }> = [
  { kind: "inviteOnly", label: "Invite only", hint: "People need an invite to join." },
  { kind: "moderated", label: "Moderated", hint: "Only voiced people and operators can talk." },
  { kind: "topicLock", label: "Lock the topic", hint: "Only operators can change the topic." },
]

type ListWords = { readonly title: string; readonly hint: string; readonly lift: Lift; readonly empty: string }

export const listWords: Readonly<Record<ListName, ListWords>> = {
  bans: { title: "Bans", hint: "They cannot join.", lift: "unban", empty: "No one is banned." },
  quiets: { title: "Quiets", hint: "They can stay, but cannot talk.", lift: "unquiet", empty: "No one is quieted." },
  exemptions: { title: "Exceptions", hint: "They can join even when a ban matches them.", lift: "unexempt", empty: "No exceptions." },
  invexes: { title: "Invite exceptions", hint: "They can join without an invite.", lift: "uninvex", empty: "No invite exceptions." },
}

type Lift = Extract<ModerationKind, "unban" | "unquiet" | "unexempt" | "uninvex">

const lifted: Readonly<Record<Lift, ListName>> = { unban: "bans", unquiet: "quiets", unexempt: "exemptions", uninvex: "invexes" }

export function applied(settings: Settings, action: Moderation): Settings {
  const on = action.on === true
  switch (action.kind) {
    case "inviteOnly":
    case "moderated":
    case "topicLock":
      return { ...settings, [action.kind]: on }
    case "key":
      return { ...settings, key: on ? action.text?.trim() : undefined }
    case "limit": {
      const limit = Number.parseInt(action.text ?? "", 10)
      return { ...settings, limit: on && limit > 0 ? limit : undefined }
    }
    case "unban":
    case "unquiet":
    case "unexempt":
    case "uninvex":
      return lift(settings, lifted[action.kind], action.mask)
    case "kick":
    case "ban":
    case "quiet":
    case "op":
    case "deop":
    case "voice":
    case "devoice":
    case "topic":
    case "invite":
      return settings
  }
}

function lift(settings: Settings, list: ListName, mask: string | undefined): Settings {
  if (mask === undefined) {
    return settings
  }
  return {
    ...settings,
    lists: settings.lists.map((each) => (each.name === list ? { ...each, entries: each.entries.filter((entry) => entry.mask !== mask) } : each)),
  }
}

export function limitText(text: string): string | null {
  const trimmed = text.trim()
  return /^[1-9]\d{0,5}$/.test(trimmed) ? trimmed : null
}

export function entrySlot(list: ListName, mask: string): Slot {
  return `${list} ${mask}`
}

export function changed(changes: Changes, slot: Slot, change: Change | null): Changes {
  const next = new Map(changes)
  if (change === null) {
    next.delete(slot)
  } else {
    next.set(slot, change)
  }
  return next
}

const isSwitch = (slot: Slot): slot is Switch => switches.some((each) => each.kind === slot)

export function shown(settings: Settings, changes: Changes): Settings {
  let view = settings
  for (const [slot, change] of changes) {
    if (change.state === "landed" || (change.state === "sending" && isSwitch(slot))) {
      view = applied(view, change.action)
    }
  }
  return view
}

export function lastOutsideChange(timeline: Timeline | undefined): MessageId | null {
  if (timeline === undefined) {
    return null
  }
  const outside = (messages: readonly Message[]) => messages.findLast((message) => message.kind === "mode" && !message.self)?.id
  return (timeline.edge.kind === "detached" ? outside(timeline.edge.tail) : undefined) ?? outside(timeline.chunks.at(-1)?.messages ?? []) ?? null
}

export const waiting = "Waiting for the server…"

export function modes(settings: Settings, may: readonly ModerationKind[]) {
  const toggles = switches.map((item) => ({ ...item, on: settings[item.kind], request: may.includes(item.kind) ? { kind: item.kind, on: !settings[item.kind] } : null }))
  const fields = [
    { kind: "key", label: "Key", placeholder: "No key", hint: "People need it to join.", current: settings.key, allowed: may.includes("key") },
    { kind: "limit", label: "User limit", placeholder: "No limit", hint: "Nobody else can join once this many people are in.", current: settings.limit?.toString(), allowed: may.includes("limit") },
  ] as const
  const lists = settings.lists.map((list) => {
    const words = listWords[list.name]
    const allowed = may.includes(words.lift)
    return {
      name: list.name,
      title: words.title,
      count: list.note === undefined ? String(list.entries.length) : "?",
      hint: list.note ?? words.hint,
      empty: list.note === undefined && list.entries.length === 0 ? words.empty : null,
      entries: list.entries.map((entry) => ({
        ...entry,
        slot: entrySlot(list.name, entry.mask),
        remove: allowed ? { kind: words.lift, mask: entry.mask } : null,
        label: `Remove ${entry.mask} from ${words.title.toLowerCase()}`,
      })),
    }
  })
  return {
    title: "Who can join and talk",
    hint: toggles.some((row) => row.request) || fields.some((field) => field.allowed) ? null : "Only channel operators can change these.",
    note: settings.note,
    toggles,
    fields,
    lists,
  }
}

export type Modes = ReturnType<typeof modes>
export type Field = Modes["fields"][number]

export function fieldEdit({ kind, allowed, current }: Field, draft: string) {
  const dirty = allowed && draft.trim() !== "" && draft.trim() !== current
  const text = kind === "limit" ? limitText(draft) : draft
  return {
    dirty,
    error: dirty && text === null ? "A user limit has to be a whole number above zero." : null,
    set: dirty && text !== null ? { kind, on: true, text } : null,
    remove: !allowed || current === undefined ? null : kind === "key" ? { kind, text: current } : { kind },
  }
}

export function followDraft(base: string, draft: string, current: string) {
  return base !== current && (draft === base || draft === current)
}

export function sealedTopics(seen: readonly string[], topic: { readonly text: string; readonly sealed?: boolean } | undefined) {
  return topic?.sealed === true && !seen.includes(topic.text) ? [...seen, topic.text] : seen
}

type Snapshot = {
  readonly data?: ChannelSettings
  readonly changes: Changes
  readonly error?: string
}

export function editor(read: () => Promise<ChannelSettings>, send: (action: Moderation) => Promise<Moderated>, notice: (message: string) => void) {
  let state: Snapshot = { changes: new Map() }
  const listeners = new Set<() => void>()
  const publish = (next: Snapshot) => {
    state = next
    for (const listener of listeners) listener()
  }
  let reading: Promise<ChannelSettings> | undefined
  let stop: (() => void) | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  const refresh = async () => {
    clearTimeout(timer)
    timer = undefined
    const pending = read()
    reading = pending
    if (state.error !== undefined) publish({ ...state, error: undefined })
    try {
      const data = await pending
      if (reading === pending) publish({ ...state, data })
    } catch (error) {
      if (reading === pending) publish({ ...state, error: failure(error) })
    } finally {
      if (reading === pending) reading = undefined
    }
  }

  const act = async (slot: Slot, action: Moderation) => {
    if (state.changes.get(slot)?.state === "sending") return
    const settle = (change: Change | null) => publish({ ...state, changes: changed(state.changes, slot, change) })
    const pending = { state: "sending", action } as const
    settle(pending)
    try {
      const result = await send(action)
      if (state.changes.get(slot) !== pending) return
      if (result.confirmed) {
        const landed = { state: "landed", action } as const
        const { data } = state
        publish({
          ...state,
          data: data && { ...data, settings: applied(data.settings, action) },
          changes: changed(state.changes, slot, landed),
        })
        setTimeout(() => {
          if (state.changes.get(slot) === landed) settle(null)
        }, 900)
      } else {
        settle(null)
      }
      if (reading || !result.confirmed) void refresh()
      if (result.note !== undefined) notice(result.note)
    } catch (error) {
      if (state.changes.get(slot) === pending) settle({ state: "failed", reason: failure(error) })
    }
  }

  let seen: MessageId | null | undefined
  return {
    start(onResume: (refresh: () => void) => () => void) {
      stop?.()
      stop = onResume(() => { void refresh() })
      void refresh()
    },
    refresh,
    act,
    get: () => state,
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => { listeners.delete(listener) }
    },
    observe(outside: MessageId | null) {
      if (seen !== undefined && seen !== outside && timer === undefined) {
        timer = setTimeout(() => {
          timer = undefined
          void refresh()
        }, 1_000)
      }
      seen = outside
    },
    close() {
      stop?.()
      stop = undefined
      seen = undefined
      clearTimeout(timer)
      timer = undefined
      reading = undefined
      state = { changes: new Map() }
    },
  }
}

function failure(error: unknown) {
  return error instanceof Error ? error.message : "That did not work. Try again."
}
