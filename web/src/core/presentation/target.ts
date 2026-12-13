import type { Target, Timeline } from "@/core/timeline"
import type { StatusMode } from "@/protocol"

import { layout } from "./layout"
import { landingRow } from "./rows"

export function targetMemory() {
  const handled = new WeakSet<Target>()
  return (timeline: Timeline, mode: StatusMode) => {
    const { target } = timeline
    if (timeline.status !== "ready" || target === null || handled.has(target)) return null
    const hit = target.row === "latest" ? null : landingRow(timeline, mode, target.row, target.unread)
    if (hit === undefined) return null
    handled.add(target)
    return { target, hit }
  }
}

export function scheduleFlashEnd(clear: () => void) {
  const timer = setTimeout(clear, layout.flashMs)
  return () => clearTimeout(timer)
}
