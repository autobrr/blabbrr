import type { ListEntry } from "@/protocol"

import { credit } from "../topic"

export function entryCredit(entry: ListEntry, now: number): string {
  const at = entry.at === undefined ? undefined : Date.parse(entry.at)
  return credit("Set", { by: entry.by, at: at !== undefined && Number.isFinite(at) ? at : undefined }, now)
}
