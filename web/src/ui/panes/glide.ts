import { paneWheel } from "@/core/presentation"

import { drag, nearest, position, release, type Pane } from "./settle"

const glideMs = 150
const frameMs = 1000 / 60
const maxSlideMs = 250
const slop = 8

type Swipe = {
  readonly origin: Pane
  readonly x: number
  readonly y: number
  readonly width: number
  readonly direction: number
  start: number
  time: number
  last: number
  speed: number
  moving: boolean
}

type View = {
  readonly track: HTMLElement
  readonly start: HTMLElement
  readonly scrim: HTMLElement
  readonly land: (pane: Pane) => void
  readonly settle: (pane: Pane) => void
  readonly choose: (pane: Pane) => void
}

export function paneMotion({ track, start, scrim, land, settle, choose }: View) {
  let offset = 0
  let target: Pane = "chat"
  let frame = 0
  let swipe: Swipe | null = null
  const scroll = paneWheel()
  let hasEnd = false

  function paint(value: number) {
    offset = value
    track.style.setProperty("--pane-offset", String(value))
    scrim.style.opacity = String(Math.abs(value))
  }

  function interactivePane(): Pane {
    return target === "chat" ? nearest(offset) : target
  }

  function move(pane: Pane, animate = true, time?: number) {
    const now = performance.now()
    const started = time === undefined ? now : Math.min(time, now)
    cancelAnimationFrame(frame)
    target = pane
    const from = offset
    const to = position[pane]
    const finish = () => {
      paint(to)
      land(pane)
      settle(pane)
    }
    if (!animate || from === to || matchMedia("(prefers-reduced-motion: reduce)").matches) {
      finish()
      return
    }
    if (pane !== "chat") land(pane)
    const remainingMs = Math.max(frameMs, glideMs - (now - started))
    const distance = (from - to) * Math.max(0.5, remainingMs / glideMs) ** 3
    const tick = () => {
      const current = performance.now()
      const t = (current - now) / remainingMs
      if (t >= 1 || current - started >= maxSlideMs - frameMs) {
        finish()
        return
      }
      paint(to + distance * (1 - t) ** 3)
      frame = requestAnimationFrame(tick)
    }
    tick()
  }

  function sync(shown: Pane, members: boolean, started?: number) {
    hasEnd = members
    const pane = !members && shown === "end" ? "chat" : shown
    if (pane !== shown) choose(pane)
    if (target !== pane || (!members && offset < 0)) {
      swipe = null
      move(pane, members || offset >= 0, started)
    }
  }

  function cancel() {
    if (swipe?.moving) move(target)
    swipe = null
  }

  const direction = () => getComputedStyle(track).direction === "rtl" ? -1 : 1
  function down(event: TouchEvent) {
    const point = event.touches[0]
    if (event.touches.length !== 1 || !point || (window.visualViewport?.scale ?? 1) > 1) {
      cancel()
      return
    }
    swipe = {
      origin: interactivePane(), start: offset, width: start.getBoundingClientRect().width, direction: direction(),
      x: point.clientX, y: point.clientY, time: event.timeStamp, last: point.clientX, speed: 0, moving: false,
    }
  }

  function slide(event: TouchEvent) {
    const point = event.touches[0]
    if (!swipe || !point) return
    if (event.touches.length !== 1 || event.defaultPrevented) {
      cancel()
      return
    }
    const dx = point.clientX - swipe.x
    const dy = point.clientY - swipe.y
    if (!swipe.moving) {
      if (Math.max(Math.abs(dx), Math.abs(dy)) < slop) return
      if (Math.abs(dx) <= Math.abs(dy) || track.querySelector("[data-lifted]") || !swipe.width) {
        swipe = null
        return
      }
      cancelAnimationFrame(frame)
      swipe.start = offset
      swipe.moving = true
    }
    if (event.cancelable) event.preventDefault()
    const elapsed = event.timeStamp - swipe.time
    if (elapsed > 0) swipe.speed = swipe.direction * (point.clientX - swipe.last) / (swipe.width * elapsed)
    swipe.last = point.clientX
    swipe.time = event.timeStamp
    paint(drag(swipe.origin, swipe.start + swipe.direction * dx / swipe.width, hasEnd))
  }

  function up(event: TouchEvent) {
    if (swipe?.moving) {
      const speed = event.timeStamp - swipe.time > 80 ? 0 : swipe.speed
      const pane = release(swipe.origin, offset, speed, hasEnd)
      move(pane, true, event.timeStamp)
      choose(pane)
    }
    swipe = null
  }

  function back(event: MouseEvent) {
    if (target === "chat") return
    swipe = null
    move("chat", true, event.timeStamp)
    choose("chat")
  }

  function wheel(event: WheelEvent) {
    if (event.ctrlKey || Math.abs(event.deltaX) <= Math.abs(event.deltaY) || swipe) return
    if (event.cancelable) event.preventDefault()
    const pane = scroll(target, hasEnd, event.deltaX * direction(), event.timeStamp)
    if (pane !== null) {
      move(pane)
      choose(pane)
    }
  }

  scrim.addEventListener("click", back)
  track.addEventListener("touchstart", down, { passive: true })
  track.addEventListener("touchmove", slide, { passive: false })
  track.addEventListener("touchend", up, { passive: true })
  track.addEventListener("touchcancel", cancel)
  track.addEventListener("wheel", wheel, { passive: false })

  function destroy() {
    cancelAnimationFrame(frame)
    scrim.removeEventListener("click", back)
    track.removeEventListener("touchstart", down)
    track.removeEventListener("touchmove", slide)
    track.removeEventListener("touchend", up)
    track.removeEventListener("touchcancel", cancel)
    track.removeEventListener("wheel", wheel)
  }

  return { sync, destroy }
}
