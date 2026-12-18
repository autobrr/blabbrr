import { useRef, type TouchEvent } from "react"

export function useEmojiTap() {
  const start = useRef<{ clientX: number; clientY: number } | null>(null)
  return {
    onTouchStart(event: TouchEvent) {
      start.current = event.touches.length === 1 ? event.touches[0] ?? null : null
    },
    onTouchMove(event: TouchEvent) {
      const first = start.current
      const next = event.touches[0]
      if (first && next && Math.hypot(next.clientX - first.clientX, next.clientY - first.clientY) > 10) start.current = null
    },
    onTouchEnd(event: TouchEvent) {
      const first = start.current
      start.current = null
      if (!first || !event.cancelable || event.touches.length || !(event.target instanceof HTMLElement)) return
      event.preventDefault()
      event.target.click()
    },
  }
}
