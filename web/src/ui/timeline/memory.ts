import { targetMemory } from "@/core/presentation"
import type { BufferId } from "@/protocol"

export type Anchor = { readonly key: string; readonly offset: number; readonly scrollTop: number }

const anchors = new Map<BufferId, Anchor>()

export const scrollMemory = {
  anchor: (buffer: BufferId): Anchor | null => anchors.get(buffer) ?? null,
  remember(buffer: BufferId, anchor: Anchor | null) {
    if (anchor === null) {
      anchors.delete(buffer)
    } else {
      anchors.set(buffer, anchor)
    }
  },
  takeTarget: targetMemory(),
}
