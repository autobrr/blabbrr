import type { Timeline } from "@/core/timeline"
import type { BufferId } from "@/protocol"

export function targetMemory() {
  const handled = new Map<BufferId, number>()
  return (buffer: BufferId, status: Timeline["status"], target: Timeline["target"]) => {
    if (status !== "ready" || target === null || target.serial <= (handled.get(buffer) ?? 0)) return null
    handled.set(buffer, target.serial)
    return target
  }
}
