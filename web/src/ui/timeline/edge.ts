const minimumMarginPx = 1500
const restingViewports = 2.5
const farthestViewports = 8
const lookaheadMs = 600
export const quietGapMs = 200
const carriedSpeed = 0.5

export type Speed = { readonly at: number; readonly scrollTop: number; readonly olderPxPerMs: number }

export const stillSpeed: Speed = { at: 0, scrollTop: 0, olderPxPerMs: 0 }

export function scrollSpeed(last: Speed, now: number, scrollTop: number): Speed {
  const elapsed = now - last.at
  if (elapsed <= 0 || elapsed >= quietGapMs) {
    return { at: now, scrollTop, olderPxPerMs: 0 }
  }
  const measured = (last.scrollTop - scrollTop) / elapsed
  const carried = last.olderPxPerMs * carriedSpeed
  const keepCarried = measured === 0 || (Math.sign(measured) === Math.sign(carried) && Math.abs(carried) > Math.abs(measured))
  return { at: now, scrollTop, olderPxPerMs: keepCarried ? carried : measured }
}

export function currentSpeed(speed: Speed, now: number): number {
  return now - speed.at < quietGapMs ? speed.olderPxPerMs : 0
}

export function edgeMargin(viewportPx: number, towardEdgePxPerMs: number): number {
  const resting = Math.max(minimumMarginPx, viewportPx * restingViewports)
  return Math.max(resting, Math.min(towardEdgePxPerMs * lookaheadMs, viewportPx * farthestViewports))
}

export type Direction = "older" | "newer"

export function pageToward(height: number, top: number, bottom: number, speed: number, direction?: Direction) {
  const distance = direction === "older" ? top : bottom
  const margin = Math.min(edgeMargin(height, Math.abs(speed)), (top + bottom) / 3)
  return distance <= Math.max(1, margin) ? direction : undefined
}
