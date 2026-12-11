const glideMs = 180

const easing = "cubic-bezier(0.2, 0.9, 0.1, 1)"

export type Stage = {
  readonly box: HTMLElement
  readonly panes: readonly HTMLElement[]
  readonly scrim: HTMLElement | null
}

type Place = {
  readonly target: HTMLElement
  readonly inline: ScrollLogicalPosition
}

const running = new WeakMap<HTMLElement, readonly Animation[]>()

const shifted = (pane: HTMLElement | undefined) => (pane === undefined ? 0 : Number.parseFloat(getComputedStyle(pane).translate) || 0)

const distance = (box: HTMLElement, { target, inline }: Place, offset: number) => {
  const rect = target.getBoundingClientRect()
  const port = box.getBoundingClientRect()
  const rightward = (inline === "end") !== (getComputedStyle(box).direction === "rtl")
  return Math.round((rightward ? rect.right - port.right : rect.left - port.left) - offset)
}

const still = () => matchMedia("(prefers-reduced-motion: reduce)").matches

export function settle(box: HTMLElement) {
  for (const animation of running.get(box) ?? []) {
    animation.cancel()
  }
  running.delete(box)
  delete box.dataset.gliding
}

export function jump(stage: Stage, { target, inline }: Place) {
  settle(stage.box)
  target.scrollIntoView({ block: "nearest", inline, behavior: "instant" })
}

export function glide(stage: Stage, place: Place, shade: () => number) {
  const { box, panes, scrim } = stage
  const offset = shifted(panes[0])
  const step = distance(box, place, offset)
  if (step === 0) {
    return
  }
  const dim = scrim === null ? 0 : Number(getComputedStyle(scrim).opacity)
  const from = box.scrollLeft
  settle(box)
  box.scrollBy({ left: step, behavior: "instant" })
  const moved = box.scrollLeft - from
  if (moved === 0 || still()) {
    return
  }
  box.dataset.gliding = ""
  const timing = { duration: glideMs, easing }
  const start = `${offset + moved}px 0`
  const animations = panes.map((pane) => pane.animate({ translate: [start, "0 0"] }, timing))
  if (scrim !== null) {
    animations.push(scrim.animate({ opacity: [dim, shade()] }, timing))
  }
  running.set(box, animations)
  void Promise.all(animations.map((animation) => animation.finished)).then(
    () => {
      if (running.get(box) === animations) {
        settle(box)
      }
    },
    () => undefined,
  )
}
