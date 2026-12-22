import type { Preset } from "@/protocol"
import { toolLabels } from "./layout.ts"
import { matchScore } from "./match.ts"

export const sojuTitle = "Import from soju"

export const trackerPanel = {
  title: toolLabels.add,
  loading: "Loading the tracker list",
  error: "The tracker list could not be loaded.",
  retry: "Load it again",
  soju: sojuTitle,
  detail: "Every network at once",
}

type Tracker = Pick<Preset, "id" | "name" | "network">

export function trackerPicker<T extends Tracker>(trackers: readonly T[], open: boolean, query: string) {
  return {
    ...trackerPanel,
    label: "Your tracker",
    placeholder: "Find your tracker",
    toggle: open ? "Hide the list" : "Show the list",
    hint: `${trackers.length} trackers, each with its server already filled in.`,
    empty: "No tracker in the list has that name.",
    choices: choices(trackers, open, query),
  }
}

function choices<T extends Tracker>(trackers: readonly T[], open: boolean, query: string) {
  if (!open) return []
  return trackers.map((tracker, index) => ({ tracker, index, score: matchScore(tracker.id, query, [tracker.name, tracker.network]) }))
    .filter(({ score }) => score > 0)
    .sort((a, b) => b.score - a.score)
}
