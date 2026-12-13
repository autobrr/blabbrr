import { paneWheel } from "@/core/presentation"

import { drag, nearest, position, release, type Pane } from "./settle"

const glideMs = 150
const releaseMs = 200
const frameMs = 1000 / 60
const catchUpMs = 25
const maxSlideMs = 250
const slop = 8

type Swipe = {
  readonly origin: Pane
  readonly x: number
  readonly y: number
  width: number
  direction: number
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

  const stop = () => {
    cancelAnimationFrame(frame)
    frame = 0
  }

  function paint(value: number, width = 0, dir = 1) {
    offset = value
    if (width > 0) {
      track.style.transform = `translate3d(${String((value - 1) * dir * width)}px, 0, 0)`
    } else {
      track.style.setProperty("--pane-offset", String(value))
    }
    scrim.style.opacity = String(Math.abs(value))
  }

  function rest(value: number) {
    offset = value
    track.style.setProperty("--pane-offset", String(value))
    track.style.removeProperty("transform")
    scrim.style.opacity = String(Math.abs(value))
  }

  function flush() {
    frame = 0
    if (swipe?.moving) {
      paint(offset, swipe.width, swipe.direction)
    }
  }

  function interactivePane(): Pane {
    return target === "chat" ? nearest(offset) : target
  }

  const direction = () => getComputedStyle(track).direction === "rtl" ? -1 : 1

  function move(pane: Pane, animate = true, time?: number, width?: number, dir?: number, velocity?: number) {
    const now = performance.now()
    const started = time === undefined ? now : Math.min(time, now)
    stop()
    target = pane
    const from = offset
    const to = position[pane]
    const finish = () => {
      stop()
      rest(to)
      land(pane)
      settle(pane)
    }
    if (!animate || from === to || matchMedia("(prefers-reduced-motion: reduce)").matches) {
      finish()
      return
    }
    if (pane !== "chat") land(pane)
    const span = width ?? start.getBoundingClientRect().width
    const sign = dir ?? direction()
    const delay = now - started
    const late = delay > catchUpMs
    const baseMs = velocity === undefined ? glideMs : releaseMs
    const remainingMs = late ? Math.max(frameMs, baseMs - delay) : baseMs
    const delta = to - from
    const slope = velocity === undefined ? 3 : Math.min(3, Math.max(1.5, (velocity * remainingMs) / delta))
    const factor = late ? Math.max(0.5, remainingMs / baseMs) ** 3 : 1
    const distance = (from - to) * factor
    const tick = () => {
      frame = 0
      const current = performance.now()
      const t = (current - now) / remainingMs
      if (t >= 1 || current - started >= maxSlideMs - frameMs) {
        finish()
        return
      }
      const ease = (1 - t) ** 2 * (1 + (2 - slope) * t)
      paint(to + distance * ease, span, sign)
      frame = requestAnimationFrame(tick)
    }
    if (late) {
      tick()
    } else {
      paint(from, span, sign)
      frame = requestAnimationFrame(tick)
    }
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
    const active = swipe
    swipe = null
    if (active?.moving) move(target, true, undefined, active.width, active.direction)
  }

  function down(event: TouchEvent) {
    const point = event.touches[0]
    if (event.touches.length !== 1 || !point || (window.visualViewport?.scale ?? 1) > 1) {
      cancel()
      return
    }
    swipe = {
      origin: interactivePane(), start: offset, width: 0, direction: 1,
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
      if (Math.abs(dx) <= Math.abs(dy) || track.querySelector("[data-lifted]")) {
        swipe = null
        return
      }
      const width = start.getBoundingClientRect().width
      if (!width) {
        swipe = null
        return
      }
      stop()
      swipe.width = width
      swipe.direction = direction()
      swipe.start = offset
      swipe.moving = true
    }
    if (event.cancelable) event.preventDefault()
    const elapsed = event.timeStamp - swipe.time
    if (elapsed > 0) swipe.speed = swipe.direction * (point.clientX - swipe.last) / (swipe.width * elapsed)
    swipe.last = point.clientX
    swipe.time = event.timeStamp
    offset = drag(swipe.origin, swipe.start + swipe.direction * dx / swipe.width, hasEnd)
    if (frame === 0) {
      frame = requestAnimationFrame(flush)
    }
  }

  function up(event: TouchEvent) {
    const active = swipe
    swipe = null
    if (active?.moving) {
      const speed = event.timeStamp - active.time > 80 ? 0 : active.speed
      const pane = release(active.origin, offset, speed, hasEnd)
      move(pane, true, event.timeStamp, active.width, active.direction, speed)
      choose(pane)
    }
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
    stop()
    scrim.removeEventListener("click", back)
    track.removeEventListener("touchstart", down)
    track.removeEventListener("touchmove", slide)
    track.removeEventListener("touchend", up)
    track.removeEventListener("touchcancel", cancel)
    track.removeEventListener("wheel", wheel)
  }

  return { sync, destroy }
}
