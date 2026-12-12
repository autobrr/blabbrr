export type Pane = "start" | "chat" | "end"

export type Span = { readonly left: number; readonly right: number }

export type Shares = { readonly start: number; readonly end: number }

const shown = 0.98
const half = 0.5
const hidden = 0.02

export function share(pane: Span | null, port: Span): number {
  if (pane === null || pane.right <= pane.left) {
    return 0
  }
  const overlap = Math.min(pane.right, port.right) - Math.max(pane.left, port.left)
  return Math.min(1, Math.max(0, overlap / (pane.right - pane.left)))
}

export function settled(shares: Shares): Pane | null {
  if (shares.start >= shown) {
    return "start"
  }
  if (shares.end >= shown) {
    return "end"
  }
  if (shares.start <= hidden && shares.end <= hidden) {
    return "chat"
  }
  return null
}

export function nearest(shares: Shares): Pane {
  if (shares.start > half) {
    return "start"
  }
  if (shares.end > half) {
    return "end"
  }
  return "chat"
}

export function dimming(shares: Shares): number {
  return Math.max(shares.start, shares.end)
}
