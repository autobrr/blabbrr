import type { EventKind, EventRule, LoggingChange, LoggingReport } from "@/protocol"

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
  return { saved, editor, summary, change, edit }
}
