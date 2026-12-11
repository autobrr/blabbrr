import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react"
import { flushSync } from "react-dom"

import { glide, jump, settle } from "./glide"
import { dimming, edges, nearest, settled as settledPane, share, strip, type Pane, type Shares } from "./settle"

type Props = {
  readonly shown: Pane
  readonly onShown: (pane: Pane) => void
  readonly start: ReactNode
  readonly startLabel: string
  readonly end: ReactNode | null
  readonly endLabel: string
  readonly children: ReactNode
}

const typed = "input, textarea, [contenteditable]:not([contenteditable='false'])"
const restMs = 150
const inline = (pane: Pane): ScrollLogicalPosition => (pane === "end" ? "end" : "start")

export function Panes({ shown, onShown, start, startLabel, end, endLabel, children }: Props) {
  const scroller = useRef<HTMLDivElement>(null)
  const startPane = useRef<HTMLElement>(null)
  const chatPane = useRef<HTMLDivElement>(null)
  const endPane = useRef<HTMLElement>(null)
  const scrim = useRef<HTMLButtonElement>(null)
  const current = useRef<Pane>("chat")
  const aim = useRef<Pane>("chat")
  const lastFocus = useRef<HTMLElement | null>(null)
  const kept = useRef<number | null>(null)
  const following = useRef(false)
  const report = useRef(onShown)
  const wanted = useRef(shown)
  const landed = useRef<Pane>("chat")
  const holding = useRef<Pane>("chat")
  const [settled, setSettled] = useState<Pane>("chat")
  const [landing, setLanding] = useState<Pane>("chat")
  const [held, setHeld] = useState<Pane>("chat")
  const hasEnd = end !== null
  const lineup = strip({ shown, held, hasEnd })
  const startIn = lineup !== "end"
  const open = shown !== "chat" || settled !== "chat"
  const measure = useCallback((): Shares => {
    const box = scroller.current
    if (box === null) {
      return { start: 0, end: 0 }
    }
    const port = box.getBoundingClientRect()
    const span = (pane: HTMLElement | null) => share(pane?.getBoundingClientRect() ?? null, port)
    return { start: span(startPane.current), end: span(endPane.current) }
  }, [])
  const move = useCallback(
    (pane: Pane, motion: "glide" | "jump") => {
      const box = scroller.current
      const chat = chatPane.current
      const target = pane === "start" ? startPane.current : pane === "end" ? endPane.current : chat
      if (box === null || chat === null || target === null) {
        return
      }
      const stage = { box, panes: [chat, startPane.current, endPane.current].filter((side) => side !== null), scrim: scrim.current }
      const place = { target, inline: inline(pane) }
      if (motion === "glide") {
        glide(stage, place, () => dimming(measure()))
      } else {
        jump(stage, place)
      }
    },
    [measure],
  )

  useLayoutEffect(() => {
    report.current = onShown
    wanted.current = shown
  })

  useLayoutEffect(() => {
    const box = scroller.current
    const chat = chatPane.current
    if (kept.current !== null && box !== null && chat !== null) {
      box.scrollBy({ left: chat.getBoundingClientRect().left - kept.current, behavior: "instant" })
      return
    }
    move(current.current, "jump")
  }, [startIn, move])

  useEffect(() => {
    const box = scroller.current
    const chat = chatPane.current
    if (box === null || chat === null) {
      return
    }
    let touching = 0
    let moving = false
    let idle: ReturnType<typeof setTimeout> | undefined
    const hold = (pane: Pane) => {
      if (pane === holding.current) {
        return
      }
      holding.current = pane
      kept.current = chat.getBoundingClientRect().left
      flushSync(() => setHeld(pane))
      kept.current = null
    }
    const rest = () => {
      if (touching > 0) {
        return
      }
      moving = false
      if (following.current) {
        following.current = false
        aim.current = nearest(measure())
      }
      hold(aim.current)
      move(aim.current, "glide")
      if (aim.current === current.current && wanted.current !== current.current) {
        report.current(current.current)
      }
    }
    const later = () => {
      moving = true
      clearTimeout(idle)
      idle = setTimeout(rest, restMs)
    }
    const land = (shares: Shares) => {
      if (touching > 0) {
        return
      }
      const pane = nearest(shares)
      if (pane !== landed.current) {
        landed.current = pane
        setLanding(pane)
      }
      if (following.current && pane !== wanted.current) {
        aim.current = pane
        report.current(pane)
      }
    }
    const touched = (event: TouchEvent) => {
      if (event.type === "touchstart" && event.touches.length === 1) {
        if (moving) {
          settle(box)
          hold(nearest(measure()))
        }
        following.current = true
      }
      touching = event.touches.length
      land(measure())
      later()
    }
    const seen = new Map<Element, number>()
    const shares = () => ({ start: startPane.current === null ? 0 : (seen.get(startPane.current) ?? 0), end: endPane.current === null ? 0 : (seen.get(endPane.current) ?? 0) })
    const watch = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          seen.set(entry.target, entry.intersectionRatio)
        }
        later()
        land(shares())
        const pane = settledPane(shares())
        if (pane === null || pane === current.current || (!following.current && pane !== aim.current)) {
          return
        }
        current.current = pane
        aim.current = pane
        setSettled(pane)
        report.current(pane)
      },
      { root: box, threshold: edges },
    )
    for (const pane of [startPane.current, endPane.current]) {
      if (pane !== null) {
        watch.observe(pane)
      }
    }
    const remember = (event: FocusEvent) => {
      if (event.target instanceof HTMLElement) {
        lastFocus.current = event.target
      }
    }
    chat.addEventListener("focusin", remember)
    box.addEventListener("scroll", later, { passive: true })
    box.addEventListener("scrollend", rest)
    for (const type of ["touchstart", "touchend", "touchcancel"] as const) {
      box.addEventListener(type, touched, { passive: true })
    }
    let frame = 0
    const paint = () => {
      frame = 0
      scrim.current?.style.setProperty("opacity", String(dimming(measure())))
    }
    const moved = () => {
      if (frame === 0) {
        frame = requestAnimationFrame(paint)
      }
    }
    const timed = CSS.supports("animation-timeline: scroll()")
    if (!timed) {
      paint()
      box.addEventListener("scroll", moved, { passive: true })
    }
    return () => {
      watch.disconnect()
      chat.removeEventListener("focusin", remember)
      box.removeEventListener("scroll", later)
      box.removeEventListener("scrollend", rest)
      for (const type of ["touchstart", "touchend", "touchcancel"] as const) {
        box.removeEventListener(type, touched)
      }
      box.removeEventListener("scroll", moved)
      cancelAnimationFrame(frame)
      clearTimeout(idle)
    }
  }, [hasEnd, measure, move])

  useEffect(() => {
    const target = shown === "end" && !hasEnd ? "chat" : shown
    if (target !== shown) {
      report.current(target)
      return
    }
    if (target === aim.current) {
      return
    }
    aim.current = target
    following.current = false
    move(target, "glide")
  }, [shown, hasEnd, lineup, move])

  useEffect(() => {
    const active = document.activeElement
    if (settled === "chat") {
      const back = lastFocus.current
      const lost = active === null || active === document.body || startPane.current?.contains(active) === true || endPane.current?.contains(active) === true
      if (lost && back !== null && back.isConnected && !back.matches(typed)) {
        back.focus({ preventScroll: true })
      }
      return
    }
    const pane = settled === "start" ? startPane.current : endPane.current
    if (pane !== null && !pane.contains(active)) {
      pane.focus({ preventScroll: true })
    }
  }, [settled])

  useLayoutEffect(() => {
    if (!open) {
      return
    }
    const back = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) {
        event.preventDefault()
        report.current("chat")
      }
    }
    document.addEventListener("keydown", back)
    return () => document.removeEventListener("keydown", back)
  }, [open])

  return (
    <div ref={scroller} className="panes" data-shown={settled} data-landing={landing} data-strip={lineup}>
      <aside ref={startPane} className="pane-side" data-pane="start" role="dialog" aria-modal="true" aria-label={startLabel} tabIndex={-1} inert={landing !== "start"}>
        {start}
      </aside>
      <div ref={chatPane} className="pane-chat" data-pane="chat">
        <div className="pane-chat-body" inert={landing !== "chat"}>
          {children}
        </div>
        <button
          ref={scrim}
          type="button"
          className="panes-scrim"
          aria-label="Back to the chat"
          aria-hidden={landing === "chat"}
          tabIndex={landing === "chat" ? -1 : 0}
          onClick={() => report.current("chat")}
        />
      </div>
      {end !== null && (
        <aside ref={endPane} className="pane-side" data-pane="end" role="dialog" aria-modal="true" aria-label={endLabel} tabIndex={-1} inert={landing !== "end"}>
          {end}
        </aside>
      )}
    </div>
  )
}
