
export type View = { readonly scale: number; readonly x: number; readonly y: number }
export type Size = readonly [number, number]
export type Rect = readonly [number, number, number, number]

export type Frame = {
  readonly body: Rect
  readonly fitted: Size
  readonly fit: number
  readonly maxScale: number
}

export const fitView: View = { scale: 1, x: 0, y: 0 }

const pad = 12
const maxNatural = 8

export function measure(window: Size, natural: Size, band: number): Frame {
  const finite = (value: number, least: number) => (Number.isFinite(value) ? Math.max(value, least) : least)
  const [ww, wh] = [finite(window[0], 0), finite(window[1], 0)]
  const side = Math.min(Math.max(ww * 0.03, 8), 36)
  const body: Rect = [side, band, Math.max(ww - 2 * side, 1), Math.max(wh - 2 * band, 1)]
  const [nw, nh] = [finite(natural[0], 1), finite(natural[1], 1)]
  const fit = Math.min(Math.max(body[2] - 2 * pad, 1) / nw, Math.max(body[3] - 2 * pad, 1) / nh, 1)
  return { body, fitted: [nw * fit, nh * fit], fit, maxScale: Math.max(maxNatural / fit, 1) }
}

function clampAxis(offset: number, size: number, viewport: number) {
  const limit = Math.max((size - viewport) / 2, 0)
  return Math.min(Math.max(offset, -limit), limit) + 0
}

export function clamp(view: View, frame: Frame): View {
  return {
    scale: view.scale,
    x: clampAxis(view.x, frame.fitted[0] * view.scale, frame.body[2]),
    y: clampAxis(view.y, frame.fitted[1] * view.scale, frame.body[3]),
  }
}

export function zoomAt(view: View, scale: number, at: Size, frame: Frame): View {
  const next = Math.min(Math.max(scale, 1), Math.max(frame.maxScale, 1))
  const ratio = next / view.scale
  return clamp({ scale: next, x: at[0] - (at[0] - view.x) * ratio, y: at[1] - (at[1] - view.y) * ratio }, frame)
}

export function panBy(view: View, delta: Size, frame: Frame): View {
  return clamp({ scale: view.scale, x: view.x + delta[0], y: view.y + delta[1] }, frame)
}

export function detailScale(fit: number) {
  const actual = 1 / fit
  return actual >= 1.5 ? actual : 2
}

export function toggle(view: View, at: Size, frame: Frame): View {
  return view.scale > 1 ? fitView : zoomAt(view, detailScale(frame.fit), at, frame)
}

export function wheelFactor(deltaY: number) {
  return Math.exp(-Math.min(Math.max(deltaY, -30), 30) / 100)
}

export function imageRect(view: View, frame: Frame): Rect {
  const shown = clamp(view, frame)
  const [bx, by, bw, bh] = frame.body
  const w = frame.fitted[0] * shown.scale
  const h = frame.fitted[1] * shown.scale
  return [bx + (bw - w) / 2 + shown.x, by + (bh - h) / 2 + shown.y, w, h]
}

export function hitsImage(view: View, at: Size, frame: Frame) {
  const [x, y, w, h] = imageRect(view, frame)
  return at[0] >= x && at[0] <= x + w && at[1] >= y && at[1] <= y + h
}

export function centred(at: Size, frame: Frame): Size {
  const [bx, by, bw, bh] = frame.body
  return [at[0] - bx - bw / 2, at[1] - by - bh / 2]
}
