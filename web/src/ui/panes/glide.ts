import type { Pane } from "./settle"

const glideMs = 180

export function paneMotion(box: HTMLElement, chat: HTMLElement) {
  let frame: number | null = null

  function stop() {
    if (frame !== null) {
      cancelAnimationFrame(frame)
      frame = null
      delete box.dataset.gliding
    }
  }

  function move(pane: Pane, animate: boolean) {
    const from = box.scrollLeft
    const port = box.getBoundingClientRect()
    const rtl = getComputedStyle(box).direction === "rtl"
    const rect = chat.getBoundingClientRect()
    const center = from + (rtl ? rect.right - port.right : rect.left - port.left)
    const end = (box.scrollWidth - box.clientWidth) * (rtl ? -1 : 1)
    const target = pane === "start" ? 0 : pane === "end" ? end : center
    stop()
    if (!animate || Math.abs(from - target) < 1 || matchMedia("(prefers-reduced-motion: reduce)").matches) {
      box.scrollLeft = target
      return
    }
    box.dataset.gliding = ""
    const start = performance.now()
    const tick = (now: number) => {
      const t = Math.max(0, Math.min(1, (now - start) / glideMs))
      box.scrollLeft = target + (from - target) * (1 - t) ** 3
      if (t < 1) frame = requestAnimationFrame(tick)
      else stop()
    }
    frame = requestAnimationFrame(tick)
  }

  return { stop, move, gliding: () => frame !== null }
}
