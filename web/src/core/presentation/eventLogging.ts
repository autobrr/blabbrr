import type { CleanupPreview, CleanupStatus, EventKind, EventRule, LoggingChange, LoggingReport } from "@/protocol"

const kinds = [
  ["join", "Joins"], ["part", "Parts"], ["quit", "Quits"],
  ["nick", "Nick changes"], ["mode", "Mode changes"], ["topic", "Topic changes"], ["kick", "Kicks"],
] as const satisfies readonly (readonly [EventKind, string])[]
const labels = { inherit: "Inherit", save: "Save", skip: "Skip" }
const defaults = ["save", "skip"] as const
const overrides = ["inherit", ...defaults] as const

type Target = { label: string; network?: number; room?: { id: number; network: number } }

export function eventChoices(report: LoggingReport, target: Target, draft: EventRule | null) {
  const { network, room } = target
  const global = !network && !room
  const saved = (room ? report.rooms[room.id] : network ? report.networks[network] : report.all) ?? {}
  const rule = draft ?? saved
  const parent = room ? report.networks[room.network] : null
  const choices = global ? defaults : overrides
  const rows = kinds.map(([key, title]) => {
    const own = rule[key] ?? (global ? "save" : "inherit")
    const effective = own === "inherit" ? parent?.[key] ?? report.all[key] ?? "save" : own
    const source = own !== "inherit" ? "This " + (room ? "conversation" : "network")
      : parent?.[key] ? "Network" : "All networks"
    return {
      key, title, effective,
      detail: global ? null : (effective === "skip" ? "Skipped" : "Saved") + " · " + source,
      options: choices.map(choice => ({ key: key + "-" + choice, label: labels[choice], selected: own === choice })),
    }
  })
  const skipped = rows.filter(r => r.effective === "skip").map(r => r.title.toLowerCase())
  const summary = skipped.length ? "Skipping " + skipped.join(", ") + "." : "All event types are saved."
  const editor = draft && {
    target: target.label, rows, summary,
    help: "Choose which new events to save, including playback. You can’t recover skipped events from blabbrr. This leaves existing history intact.",
    note: "Messages, notices, actions and errors are always saved. To hide saved events, use Chat settings.",
    reset: global ? "Set all to Save" : "Inherit all events",
    canReset: Object.keys(rule).length > 0,
    submit: "Save event settings",
    dirty: kinds.some(([kind]) => rule[kind] !== saved[kind]),
  }
  const change: LoggingChange = { revision: report.revision, rule }
  if (room) change.buffer = room.id
  else if (network) change.network = network
  const edit = (value: string) => {
    for (const [kind] of kinds) {
      for (const option of choices) {
        if (value !== kind + "-" + option) continue
        if (option === "inherit" || global && option === "save") {
          const { [kind]: _, ...rest } = rule
          return rest
        }
        return { ...rule, [kind]: option }
      }
    }
    return rule
  }
  return { saved, editor, summary, change, edit, suggested: rows.filter(r => r.effective === "skip").map(r => r.key) }
}

export type CleanupDraft = {
  kinds: EventKind[]
  includeEarlier: boolean
  review: CleanupPreview | null
}

export function toggleEvent(draft: CleanupDraft, text: string) {
  const match = kinds.find(([key]) => key === text)
  if (!match) return draft
  const key = match[0]
  return { ...draft, kinds: draft.kinds.includes(key) ? draft.kinds.filter(old => old !== key) : [...draft.kinds, key] }
}

export function cleanupEditor(target: string, draft: CleanupDraft) {
  const choices = kinds.map(([key, title]) => ({ key, title, selected: draft.kinds.includes(key) }))
  const preview = draft.review
  const count = preview?.total ?? 0
  return {
    target,
    title: "Clean up past events",
    help: "Choose events to remove once. A more specific Save setting keeps those events. This leaves your logging settings unchanged.",
    protected: "Your events, bookmarks and mentions stay protected. Cleanup keeps chat messages, actions, notices, errors and pending sends.",
    choices,
    earlier: "Include imports and pre-upgrade history",
    includeEarlier: draft.includeEarlier,
    submit: "Preview cleanup",
    canReview: draft.kinds.length > 0,
    review: preview && {
      heading: count === 0 ? "No events to remove" : "Permanently delete " + String(count) + (count === 1 ? " event?" : " events?"),
      rows: choices.filter(r => r.selected).map(({ key, title }) => {
        const impact = preview.byKind[key]
        return title + " · " + String(impact?.removing ?? 0) + " to delete · " + String(impact?.protected ?? 0) + " protected"
      }),
      range: draft.includeEarlier ? "Includes imports and pre-upgrade history." : "Excludes imports and pre-upgrade history.",
      warning: count === 0 ? null : "You can stop cleanup while it runs. Events already deleted can’t be restored. The database can reuse the space without shrinking the file.",
      confirm: count > 0 && preview.confirmation ? "Permanently delete" : null,
    },
  }
}

export function removing(status?: CleanupStatus) {
  return status?.state === "running" || status?.state === "stopping"
}

export function cleanupProgress(status?: CleanupStatus) {
  if (!status?.state) return null
  return {
    title: {
      running: "Removing past events",
      stopping: "Stopping cleanup",
      stopped: "Cleanup stopped. Preview again to finish.",
      done: "Event cleanup complete",
      failed: "Cleanup couldn’t finish. Preview again to retry.",
      stale: "Cleanup stopped because history or settings changed. Preview again to continue.",
    }[status.state],
    detail: String(status.removed) + " of " + String(status.total) + " events deleted",
    stop: status.state === "running" ? "Stop cleanup" : null,
  }
}
