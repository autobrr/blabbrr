import type { BufferId } from "@/protocol"

export type Anchor = { readonly key: string; readonly offset: number; readonly scrollTop: number }

const anchors = new Map<BufferId, Anchor>()
const handledTargets = new Map<BufferId, number>()

export const scrollMemory = {
  anchor: (buffer: BufferId): Anchor | null => anchors.get(buffer) ?? null,
  remember(buffer: BufferId, anchor: Anchor | null) {
    if (anchor === null) {
      anchors.delete(buffer)
    } else {
      anchors.set(buffer, anchor)
    }
  },
  handled: (buffer: BufferId): number => handledTargets.get(buffer) ?? 0,
  handle(buffer: BufferId, serial: number) {
    handledTargets.set(buffer, serial)
  },
}
