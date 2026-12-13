import type { Target, Timeline } from "@/core/timeline"

import { layout } from "./layout"

export function targetMemory() {
  const handled = new WeakSet<Target>()
  return (status: Timeline["status"], target: Target | null) => {
    if (status !== "ready" || target === null || handled.has(target)) return null
    handled.add(target)
    return target
  }
}

export function scheduleFlashEnd(clear: () => void) {
  const timer = setTimeout(clear, layout.flashMs)
  return () => clearTimeout(timer)
}
