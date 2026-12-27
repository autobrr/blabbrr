export type Pane = "start" | "chat" | "end"

export const backToChat = "Back to the chat"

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

export const slop = 8

const idleMs = 150
const threshold = 40

export function paneWheel() {
  let last = Number.NEGATIVE_INFINITY
  let distance = 0
  return (origin: Pane, hasEnd: boolean, dx: number, at: number): Pane | null => {
    if (at - last >= idleMs || at < last) distance = 0
    last = at
    if (Math.abs(distance) >= threshold) return null
    distance += dx
    if (Math.abs(distance) < threshold) return null
    const target = nearest(drag(origin, position[origin] - Math.sign(distance), hasEnd))
    return target === origin ? null : target
  }
}
