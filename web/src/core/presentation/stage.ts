import type { BufferId } from "@/protocol"

import { toolLabels } from "./layout"
import { trackerWording } from "./wording"

type StageState = {
  readonly active: BufferId | null
  readonly buffers: readonly { id: BufferId }[]
  readonly timelines: ReadonlyMap<BufferId, unknown>
  readonly synced: boolean
  readonly networks: readonly unknown[]
}

const welcome = {
  kind: "welcome",
  title: "Pull up a chair.",
  description: trackerWording.welcome,
  action: toolLabels.add,
} as const
const conversation = { kind: "conversation" } as const
const waiting = { kind: "waiting" } as const
const blank = { kind: "blank" } as const

export function stageContent({ active, buffers, timelines, synced, networks }: StageState) {
  if (active !== null && timelines.has(active) && buffers.some((room) => room.id === active)) return conversation
  if (!synced) return waiting
  return networks.length === 0 ? welcome : blank
}

export function stageBanner({ offline }: { offline: boolean }) {
  return offline ? "The connection to blabbrr dropped. Reconnecting. What you see stays readable." : null
}
