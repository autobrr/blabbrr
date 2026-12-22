import type { CleanupCommand, CleanupRequest, CleanupPreview, CleanupStatus, EventRule, LoggingChange, ChannelType, Retention, RetentionChange, RetentionPreview, StorageReport } from "@/protocol"

import { type CleanupDraft, cleanupEditor, cleanupProgress, eventChoices, removing, toggleEvent } from "./eventLogging"
import { deleteConversation } from "./deletion"
import { roomLabels } from "./layout"
import { trackerWording } from "./wording"

type Port = {
  previewCleanup: (request: CleanupRequest) => Promise<CleanupPreview>
  confirmCleanup: (command: CleanupCommand) => Promise<CleanupStatus>
  cleanupStatus: () => Promise<CleanupStatus>
  saveLogging: (change: LoggingChange) => Promise<StorageReport>
  read: () => Promise<StorageReport>
  preview: (change: RetentionChange) => Promise<RetentionPreview>
  confirm: (confirmation: string) => Promise<StorageReport>
  setType: (buffer: number, type: ChannelType) => Promise<StorageReport>
  formFailure: () => (error: unknown) => void
}

type Scope = { key: string; label: string; rule: Retention | null; parent: Retention | null; source: string; network?: number; room?: StorageReport["rooms"][number] }
type Mode = "inherit" | "forever" | "limited"
type Draft = { mode: Mode; days: string; count: string; earlier: boolean }
type Review = { preview: RetentionPreview; change: RetentionChange }
type State = {
  cleanup: CleanupDraft | null
  events: EventRule | null
  data: StorageReport | null
  selected: string
  draft: Draft
  search: string | null
  offset: number
  review: Review | null
  busy: string | null
  problem: string | null
  outdated: boolean
  saved: string | null
}

export type StorageAction =
  | { kind: "cleanup" | "reviewCleanup" | "removeEvents" | "stopCleanup" | "cleanupEarlier" }
  | { kind: "cleanupEvent"; text: string }
  | { kind: "logging" | "saveEvents" | "resetEvents" }
  | { kind: "event"; text: string }
  | { kind: "enter" | "leave" | "choose" | "back" | "earlier" | "review" | "resume" | "confirm" | "next" | "previous" | "deleted" }
  | { kind: "select" | "search" | "days" | "count"; text: string }
  | { kind: "mode"; text: Mode }
  | { kind: "type"; text: ChannelType }

const forever = { days: 0, count: 0, includeEarlier: false }
const pageSize = 8
const start: State = {
  cleanup: null, events: null,
  data: null, selected: "default", draft: draftOf(forever), search: null, offset: 0, review: null,
  busy: null, problem: null, outdated: false, saved: null,
}

function draftOf(rule: Retention | null): Draft {
  return {
    mode: rule === null ? "inherit" : rule.count || rule.days ? "limited" : "forever",
    days: rule?.days ? String(rule.days) : "",
    count: rule?.count ? String(rule.count) : "",
    earlier: rule?.includeEarlier ?? false,
  }
}

function scopes(data: StorageReport): Scope[] {
  const options: Scope[] = [{ key: "default", label: "All networks", rule: data.default, parent: null, source: "Default" }]
  const parents = new Map(data.networks.map(item => [item.id, item]))
  for (const network of data.networks) {
    options.push({ key: `network-${network.id}`, label: network.name, network: network.id, rule: network.rule, parent: data.default, source: "Default" })
  }
  for (const room of data.rooms) {
    const network = parents.get(room.network)
    if (!network) continue
    const name = room.kind === "server" ? roomLabels.server : room.name
    options.push({
      key: `room-${room.id}`, label: name + " · " + network.name, room,
      rule: room.rule, parent: network.rule ?? data.default, source: network.rule ? network.name : "Default",
    })
  }
  return options
}

function amount(size: number) {
  if (size < 1024) return `${size} B`
  const power = Math.min(4, Math.floor(Math.log2(size) / 10))
  return (size / 1024 ** power).toFixed(1) + " " + (["B", "KiB", "MiB", "GiB", "TiB"][power] ?? "B")
}

function usage(data: StorageReport) {
  const values = [amount(data.fileBytes) + " database", amount(data.walBytes) + " write-ahead log", amount(data.reusableBytes) + " reusable"]
  if (data.deleting) values.push(`removing ${data.deleting} deleted ${data.deleting === 1 ? "conversation" : "conversations"}`)
  if (data.pendingWalPages) values.push(`${data.pendingWalPages} ${data.pendingWalPages === 1 ? "page" : "pages"} waiting for checkpoint`)
  const stats = data.ingestion
  if (stats) {
    if (stats.queued) values.push(`${stats.queued} ${stats.queued === 1 ? "operation" : "operations"} queued`)
    if (stats.longestWaitMs >= 100) values.push(`longest queue wait ${stats.longestWaitMs} ms`)
    if (stats.longestWriteMs >= 100) values.push(`longest history write ${stats.longestWriteMs} ms`)
  }
  const disk = data.capacity
  if (disk) {
    const cap = disk.limits
    values.push((cap.uploads ? amount(disk.files) + " of " + amount(cap.uploads) : amount(disk.files)) + " uploads")
    if (cap.storage) values.push(amount(disk.database + disk.files) + " of " + amount(cap.storage) + " server budget")
    if (disk.free !== null) values.push(amount(disk.free) + " free on disk")
    if (disk.free !== null && cap.reserve) values.push(amount(cap.reserve) + " reserved for history")
    if (disk.pending) values.push(amount(disk.pending) + " pending")
    if (disk.growth) {
      const { hours, bytes, remainingHours } = disk.growth
      values.push(`${amount(bytes)} added in ${hours} hours`)
      if (remainingHours) {
        const estimate = remainingHours >= 48 ? Math.round(remainingHours / 24) : remainingHours
        const unit = remainingHours >= 48 ? "days" : remainingHours === 1 ? "hour" : "hours"
        values.push(`about ${estimate} ${unit} until uploads pause at this rate`)
      }
    }
  }
  return values.join(" · ")
}

function storageWarning(data: StorageReport) {
  const warnings = []
  if (data.pressure === "full") warnings.push("Uploads paused. Check free disk space and the server’s storage limits.")
  if (data.pressure === "low") warnings.push("Storage is running low. Uploads will pause at the limit.")
  if (data.pressure === "unknown") warnings.push("Cannot check storage usage. Uploads are paused.")
  if (data.pressure === "unavailable") warnings.push("File sharing is unavailable. Check the uploads folder and restart blabbrr.")
  const { failures, interruptions } = data.ingestion ?? {}
  if (failures) warnings.push(`Since startup, the server could not save ${failures} incoming ${failures === 1 ? "message" : "messages"}.`)
  if (interruptions) {
    const times = interruptions === 1 ? "once" : `${interruptions} times`
    warnings.push(`Since startup, autobrr disconnected unexpectedly ${times}. It may have missed announcements.`)
  }
  return warnings.join(" ") || null
}

function describe(rule: Retention) {
  const limits = []
  if (rule.days) limits.push(rule.days === 1 ? "1 day" : `${rule.days} days`)
  if (rule.count) limits.push(rule.count === 1 ? "1 message" : `${rule.count} messages`)
  return limits.length ? limits.join(" or ") + (limits.length === 2 ? ", whichever comes first" : "") : "Keep forever"
}

function current(scope: Scope) {
  if (scope.rule) return describe(scope.rule)
  return describe(scope.parent ?? forever) + " · From " + scope.source
}

function limit(input: string, maximum: number) {
  if (input === "") return 0
  return /^[0-9]+$/.test(input) && Number(input) > 0 && Number(input) <= maximum ? Number(input) : null
}

function choice(draft: Draft, scope: Scope): RetentionChange | string {
  let rule: Retention | null = null
  if (draft.mode === "forever") rule = forever
  if (draft.mode === "limited") {
    const days = limit(draft.days, 36500)
    const count = limit(draft.count, 1_000_000_000)
    if (days === null) return "Enter 1 to 36500 days, or leave days empty."
    if (count === null) return "Enter 1 to 1000000000 messages, or leave messages empty."
    if (!days && !count) return "Enter a number of days, messages, or both."
    rule = { days, count, includeEarlier: draft.earlier }
  }
  if (scope.room) return { buffer: scope.room.id, rule }
  if (scope.network) return { network: scope.network, rule }
  return rule ? { rule } : "Choose how long to keep messages."
}

function reviewPanel(review: Review, all: Scope[], scope: Scope) {
  const names = new Map(all.map(scope => [scope.room?.id, scope.label]))
  const { rooms } = review.preview
  const lines = rooms.reduce((sum, item) => sum + item.expiring, 0)
  const bytes = rooms.reduce((sum, item) => sum + item.payloadBytes, 0)
  const protectedCount = rooms.reduce((sum, item) => sum + item.protected, 0)
  const affected = rooms.filter(item => item.expiring > 0).sort((a, b) => b.expiring - a.expiring)
  const { change } = review
  const resume = "resume" in change
  const rule = resume ? null : change.rule ?? scope.parent
  const subject = resume ? "All conversations with limits" : scope.label
  const policy = rule ? describe(rule) + (!resume && change.rule === null ? " · From " + scope.source : "") : "Resume saved limits"
  const applies = rule && (rule.days || rule.count)
    ? rule.includeEarlier ? "Includes imports and pre-upgrade history." : "Excludes imports and pre-upgrade history."
    : ""
  const oldest = affected.reduce((earliest, item) => item.oldest ? Math.min(earliest, item.oldest) : earliest, Infinity)
  const date = Math.abs(oldest) <= 8.64e15 ? new Date(oldest).toISOString().slice(0, 10) : null
  const oldestKept = date ? " Oldest message kept in the affected conversations is from " + date + " UTC." : ""
  const count = lines === 1 ? "1 message" : `${lines} messages`
  const where = affected.length === 1 ? "in 1 conversation" : `across ${affected.length} conversations`
  return {
    title: resume ? "Resume automatic cleanup" : "Review retention",
    expires: lines > 0,
    policy: [subject, policy, applies].filter(Boolean).join(" · "),
    summary: lines ? count + " would expire " + where + "." : "No messages would expire now.",
    detail: lines ? `${amount(bytes)} of message data. ${protectedCount} protected. The database can reuse free space.${oldestKept}` : "",
    warning: !rule || rule.days || rule.count ? "Limits also apply to future messages. Expired messages cannot be restored from blabbrr."
      : scope.room ? "This setting stops automatic expiry. It cannot restore messages that already expired."
      : "Expiry stops only for conversations that inherit this rule. Overrides stay active, and expired messages stay deleted.",
    examples: affected.slice(0, 5).map(item => (names.get(item.buffer) ?? "Conversation") + ` · ${item.expiring}`),
    remaining: affected.length === 6 ? "And 1 more conversation" : affected.length > 6 ? `And ${affected.length - 5} more conversations` : null,
    confirm: resume ? "Resume cleanup" : "Save retention",
  }
}

export function storagePanel(state: State, wording = trackerWording) {
  const { data, draft, review, search, offset } = state
  const all = data ? scopes(data) : []
  const scope = all.find(item => item.key === state.selected)
  const matches = search === null ? [] : all.filter(item => item.label.toLowerCase().includes(search.trim().toLowerCase()))
  const room = scope?.room
  const source = room?.detectedBy
  const logging = data?.logging && scope ? eventChoices(data.logging, scope, state.events) : null
  const picked = draft.mode === "inherit" ? scope?.parent : null
  const unavailable = !scope && state.outdated ? "Storage settings did not load. Update or reload blabbrr to use them." : null
  return {
    labels: {
      logging: "Event logging", editEvents: "Choose events",
      messageHistory: "Message history", retention: "Retention", previous: "Previous", next: "Next",
      auto: "Auto", chat: "Chat", announce: "Announce",
      change: "Choose network or conversation", find: "Find a network, channel or DM", none: "No conversations match.",
      keep: "Keep forever", limits: "Set limits", days: "Days", count: "Messages",
      earlier: "Also expire imports and pre-upgrade history",
      help: "Leave one field empty to use a single limit. If you set both, the first limit reached wins.",
      protected: "Bookmarks, mentions and your own messages stay protected.",
      type: "Channel type", typeHelp: "Changing the type leaves retention and autobrr access unchanged.",
      paused: "Cleanup paused after a clock change or extended downtime. Check the clock before resuming.",
      resume: "Review paused cleanup", review: "Review changes", cancel: "Cancel", retry: "Try again",
    },
    busy: state.busy, problem: unavailable ? null : state.problem, saved: state.saved,
    unavailable, retry: !scope && !state.busy && !unavailable,
    revision: data?.revision ?? 0,
    usage: data ? usage(data) : null,
    warning: data ? storageWarning(data) : null,
    paused: data?.paused ?? false,
    picker: search === null ? null : {
      search, previous: offset > 0, next: offset + pageSize < matches.length,
      choices: matches.slice(offset, offset + pageSize).map(item => ({ key: item.key, label: item.label, summary: (item.room?.closed ? "Hidden · " : "") + current(item) })),
    },
    canClean: Boolean(data?.cleanup && data.logging && !removing(data.cleanup)),
    clean: "Clean up past events…",
    cleanup: state.cleanup && scope ? cleanupEditor(scope.label, state.cleanup) : null,
    progress: cleanupProgress(data?.cleanup),
    logging: logging?.editor ?? null,
    scope: scope ? {
      events: logging?.summary ?? null,
      label: scope.label, current: current(scope), inherited: scope.parent ? "Inherit from " + scope.source : null,
      channel: room?.kind === "channel" ? {
        type: room.type,
        auto: source ? wording.announces(source) : "Auto treats this channel as chat.",
      } : null,
      next: picked ? describe(picked) : null,
      deletion: room?.closed && room.kind !== "server" ? {
        room: room.id, title: "Hidden conversation",
        help: "You left or closed this conversation. Its history stays on the server until you delete it.",
        action: deleteConversation,
      } : null,
    } : null,
    draft,
    review: review && scope ? reviewPanel(review, all, scope) : null,
  }
}

function isConflict(error: unknown) {
  return error instanceof Error && "status" in error && error.status === 409
}

function isOutdated(error: unknown): error is Error {
  return error instanceof Error && "failure" in error && error.failure === "outdated"
}

export function createStorageEditor(port: Port) {
  let state = start
  let turn = 0
  const listeners = new Set<() => void>()
  let timer: ReturnType<typeof setTimeout> | null = null
  let tick = 0
  function watch(status?: CleanupStatus) {
    const id = ++tick
    if (timer !== null) clearTimeout(timer)
    timer = null
    if (!removing(status)) return
    const read = async () => {
      const failure = port.formFailure()
      try {
        const cleanup = await port.cleanupStatus()
        if (tick !== id || !state.data) return
        update({ data: { ...state.data, cleanup } })
      } catch (error) {
        if (tick !== id) return
        failure(error)
        if (tick === id) update({ problem: isOutdated(error) ? error.message : "Couldn’t check progress. Reopen Storage to try again." })
      }
    }
    timer = setTimeout(() => { void read() }, 1000)
  }
  const update = (patch: Partial<State>) => {
    state = { ...state, ...patch }
    if ("data" in patch) watch(state.data?.cleanup)
    for (const listener of listeners) listener()
  }
  const select = (data: StorageReport, selected: string, saved: string | null = null) => {
    const all = scopes(data)
    const scope = all.find(item => item.key === selected) ?? all[0]
    if (scope) update({ ...start, data, selected: scope.key, draft: draftOf(scope.rule), saved })
  }
  const run = async <T>(busy: string, request: () => Promise<T>, apply: (result: T) => void, conflict?: () => void) => {
    const id = ++turn
    const failure = port.formFailure()
    update({ busy, saved: null, problem: null, outdated: false })
    try {
      const result = await request()
      if (turn === id) apply(result)
    } catch (error) {
      if (turn === id && conflict && isConflict(error)) {
        conflict()
        return
      }
      failure(error)
      if (turn === id) update({ busy: null, review: null, outdated: isOutdated(error), problem: error instanceof Error ? error.message : "Could not update storage settings." })
    }
  }
  const startCleanup = async (confirmation: string) => {
    const id = turn
    try {
      return await port.confirmCleanup({ confirmation })
    } catch (error) {
      if (turn !== id || isConflict(error) || isOutdated(error)) throw error
      const progress = await port.cleanupStatus().catch((reason: unknown) => {
        if (isOutdated(reason)) throw reason
        return null
      })
      if (!progress?.id || progress.id === state.data?.cleanup?.id) throw error
      return progress
    }
  }
  const dispatch = (action: StorageAction) => {
    if (action.kind === "leave") {
      turn++
      update(start)
      return
    }
    if (action.kind === "enter") {
      update(start)
      void run("Reading storage", port.read, data => select(data, "default"))
      return
    }
    if (action.kind === "deleted") {
      void run("Reading storage", port.read, data => select(data, "default", "Conversation deleted."))
      return
    }
    const { data, draft, selected, review } = state
    if (!data || state.busy) return
    const scope = scopes(data).find(item => item.key === selected)
    if (!scope) return
    const cleanup = state.cleanup
    if (action.kind === "back") {
      if (cleanup) {
        update({ cleanup: cleanup.review ? { ...cleanup, review: null } : null, problem: null })
        return
      }
      update({ search: null, review: null, events: null, problem: null })
      return
    }
    if (review) {
      if (action.kind === "confirm") {
        void run("Saving retention", () => port.confirm(review.preview.confirmation), result => select(result, selected, "resume" in review.change ? "Cleanup resumed." : "Retention saved."))
      }
      return
    }
    if (cleanup || action.kind === "cleanup" || action.kind === "stopCleanup") {
      if (!data.cleanup || !data.logging || state.search !== null || state.events) return
      const changed = () => {
        update({ cleanup: null })
        void run("Reading storage", port.read, latest => {
          select(latest, selected)
          update({ problem: "The preview expired or history changed. Review the current settings and preview again." })
        })
      }
      const show = (progress: CleanupStatus) => update({ data: { ...data, cleanup: progress }, cleanup: null, busy: null })
      if (action.kind === "stopCleanup" && data.cleanup.state === "running") {
        const stop = data.cleanup.id
        void run("Stopping cleanup", () => port.confirmCleanup({ stop }), show, changed)
        return
      }
      if (removing(data.cleanup)) return
      if (!cleanup) {
        if (action.kind !== "cleanup") return
        const kinds = eventChoices(data.logging, scope, null).suggested
        update({ cleanup: { kinds, includeEarlier: false, review: null }, problem: null, saved: null })
        return
      }
      if (cleanup.review) {
        const { total, confirmation } = cleanup.review
        if (action.kind === "removeEvents" && total > 0 && confirmation) {
          update({ cleanup: null })
          void run("Starting cleanup", () => startCleanup(confirmation), show, changed)
        }
        return
      }
      if (action.kind === "cleanupEvent") update({ cleanup: toggleEvent(cleanup, action.text), problem: null })
      if (action.kind === "cleanupEarlier") update({ cleanup: { ...cleanup, includeEarlier: !cleanup.includeEarlier } })
      if (action.kind === "reviewCleanup" && cleanup.kinds.length > 0) {
        const request: CleanupRequest = { kinds: cleanup.kinds, includeEarlier: cleanup.includeEarlier, revision: data.logging.revision }
        if (scope.room) request.buffer = scope.room.id
        else if (scope.network) request.network = scope.network
        void run("Counting past events", () => port.previewCleanup(request), review => {
          update({ cleanup: { ...cleanup, review }, busy: null })
        }, changed)
      }
      return
    }
    if (action.kind === "logging" || state.events) {
      if (!data.logging || state.search !== null) return
      const events = eventChoices(data.logging, scope, state.events)
      if (action.kind === "logging") update({ events: events.saved, problem: null, saved: null })
      if (action.kind === "event") update({ events: events.edit(action.text), problem: null })
      if (action.kind === "resetEvents") update({ events: {}, problem: null })
      if (action.kind === "saveEvents" && events.editor?.dirty) {
        void run("Saving event settings", () => port.saveLogging(events.change), result => {
          update({ data: result, events: null, busy: null, saved: "Event settings saved." })
        }, () => {
          void run("Reading storage", port.read, latest => {
            select(latest, selected)
            const target = scopes(latest).find(item => item.key === selected)
            const events = target && latest.logging ? eventChoices(latest.logging, target, null).saved : null
            update({ events, problem: "Event settings changed on another device. Review the current choices and try again." })
          })
        })
      }
      return
    }
    const edit = (patch: Partial<Draft>) => update({ draft: { ...draft, ...patch }, saved: null, problem: null })
    switch (action.kind) {
      case "choose": update({ search: "", offset: 0, saved: null, problem: null }); return
      case "search": update({ search: action.text, offset: 0 }); return
      case "previous": update({ offset: Math.max(0, state.offset - pageSize) }); return
      case "next": update({ offset: state.offset + pageSize }); return
      case "select": select(data, action.text); return
      case "type": {
        const channel = scope.room
        if (channel?.kind !== "channel" || channel.type === action.text) return
        void run("Saving channel type", () => port.setType(channel.id, action.text), result => update({ data: result, busy: null, saved: "Channel type saved." }))
        return
      }
      case "mode": if (action.text !== "inherit" || scope.parent) edit({ mode: action.text }); return
      case "days": edit({ days: action.text }); return
      case "count": edit({ count: action.text }); return
      case "earlier": edit({ earlier: !draft.earlier }); return
      case "review":
      case "resume": {
        const resume = action.kind === "resume"
        const change = resume ? { resume: true as const } : choice(draft, scope)
        if (typeof change === "string") {
          update({ problem: change })
          return
        }
        void run("Checking history", () => port.preview(change), preview => {
          if (preview.revision !== data.revision) {
            void run("Reading storage", port.read, latest => {
              select(latest, selected)
              update({ problem: "Retention changed on another device. Review the current settings and try again." })
            })
            return
          }
          update({ review: { preview, change }, busy: null })
        })
        return
      }
      case "cleanupEvent":
      case "cleanupEarlier":
      case "reviewCleanup":
      case "removeEvents":
      case "event":
      case "resetEvents":
      case "saveEvents":
      case "confirm": return
      default: return action.kind satisfies never
    }
  }
  return {
    get: () => state,
    dispatch,
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => { listeners.delete(listener) }
    },
  }
}
