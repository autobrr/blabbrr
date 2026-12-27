import { trackerPicker, trackerWording } from "@/core/presentation"
import type { Preset } from "@/protocol"

import { answer, configure, type QueryInput } from "./rune"

type TrackerQuery = { kind: "trackers"; trackers: Pick<Preset, "id" | "name" | "network">[]; open: boolean; query: string }

configure({
  wording: trackerWording,
  api: (server) => server,
  presets: (catalog) => catalog,
})

export function query(raw: string) {
  const request = JSON.parse(raw) as QueryInput | TrackerQuery
  if (request.kind !== "trackers") return JSON.stringify(answer(request))
  const picker = trackerPicker(request.trackers, request.open, request.query)
  return JSON.stringify({ ...picker, choices: picker.choices.map(({ index }) => index) })
}

export { appearanceRecord, drain, frames, input, response } from "./rune"
