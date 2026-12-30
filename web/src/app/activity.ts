import type { Session } from "@/core/session"

const inputs = ["pointermove", "pointerdown", "keydown", "wheel"] as const

export function followInput(session: Session) {
  const input = (event: Event) => {
    if (event instanceof PointerEvent && event.type === "pointermove" && event.movementX === 0 && event.movementY === 0) return
    session.noteActivity("input")
  }
  for (const type of inputs) window.addEventListener(type, input, { capture: true, passive: true })
  const focused = () => {
    if (document.visibilityState === "visible" && document.hasFocus()) session.noteActivity("input")
  }
  window.addEventListener("focus", focused)
  focused()
}
