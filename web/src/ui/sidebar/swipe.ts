import { slop } from "@/core/presentation"

type Drag = { readonly x: number; readonly y: number; width: number; direction: number; offset: number; moving: boolean }

export function swipeToReveal(button: HTMLElement | null) {
  const row = button?.parentElement
  return button && row ? rowSwipe(row, button) : undefined
}

function rowSwipe(row: HTMLElement, button: HTMLElement) {
  let open = false
  let drag: Drag | null = null

  function settle(next: boolean) {
    open = next
    row.style.removeProperty("--swipe")
    row.style.removeProperty("--revealed")
    if (next) {
      row.setAttribute("data-swipe", "open")
      document.addEventListener("pointerdown", outside, true)
    } else {
      row.removeAttribute("data-swipe")
      document.removeEventListener("pointerdown", outside, true)
    }
  }

  function outside(event: Event) {
    if (event.target instanceof Node && !row.contains(event.target)) settle(false)
  }

  function down(event: TouchEvent) {
    const point = event.touches[0]
    if (drag?.moving) cancel()
    drag = event.touches.length === 1 && point && (window.visualViewport?.scale ?? 1) <= 1
      ? { x: point.clientX, y: point.clientY, width: 0, direction: 1, offset: 0, moving: false }
      : null
  }

  function move(event: TouchEvent) {
    const point = event.touches[0]
    if (!drag || !point) return
    const dx = point.clientX - drag.x
    const dy = point.clientY - drag.y
    if (!drag.moving) {
      if (Math.max(Math.abs(dx), Math.abs(dy)) < slop) return
      drag.direction = getComputedStyle(row).direction === "rtl" ? 1 : -1
      if (Math.abs(dx) <= Math.abs(dy) || !event.cancelable || (!open && dx * drag.direction < 0)) {
        drag = null
        return
      }
      drag.moving = true
      row.setAttribute("data-swipe", "moving")
      drag.width = button.offsetWidth
    }
    event.preventDefault()
    drag.offset = Math.max(0, Math.min(drag.width, dx * drag.direction + (open ? drag.width : 0)))
    row.style.setProperty("--revealed", `${String(drag.offset)}px`)
    row.style.setProperty("--swipe", `${String((drag.offset - drag.width) * drag.direction)}px`)
  }

  function up() {
    const last = drag
    drag = null
    if (!last?.moving) return
    settle(last.offset >= last.width / 2)
  }

  function cancel() {
    if (drag?.moving) settle(false)
    drag = null
  }

  function click(event: MouseEvent) {
    if (!open) return
    settle(false)
    if (event.target instanceof Node && button.contains(event.target)) return
    event.preventDefault()
    event.stopPropagation()
  }

  row.addEventListener("touchstart", down, { passive: true })
  row.addEventListener("touchmove", move, { passive: false })
  row.addEventListener("touchend", up)
  row.addEventListener("touchcancel", cancel)
  row.addEventListener("click", click, true)
  return () => {
    settle(false)
    row.removeEventListener("touchstart", down)
    row.removeEventListener("touchmove", move)
    row.removeEventListener("touchend", up)
    row.removeEventListener("touchcancel", cancel)
    row.removeEventListener("click", click, true)
  }
}
