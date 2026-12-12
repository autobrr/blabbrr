export type Pane = "start" | "chat" | "end"

export const position = { start: 1, chat: 0, end: -1 } as const

export function nearest(offset: number): Pane {
  if (offset > 0.5) return "start"
  if (offset < -0.5) return "end"
  return "chat"
}

export function drag(origin: Pane, offset: number, hasEnd: boolean): number {
  const min = origin === "start" || !hasEnd ? 0 : -1
  const max = origin === "end" ? 0 : 1
  return Math.max(min, Math.min(max, offset))
}

export function release(origin: Pane, offset: number, velocity: number, hasEnd: boolean): Pane {
  return nearest(drag(origin, offset + velocity * 120, hasEnd))
}
