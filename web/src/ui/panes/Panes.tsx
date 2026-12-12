import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react"

import { paneMotion } from "./glide"
import { dimming, nearest, settled as settledPane, share, type Pane, type Shares } from "./settle"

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
export function Panes({ shown, onShown, start, startLabel, end, endLabel, children }: Props) {
  const scroller = useRef<HTMLDivElement>(null)
  const startPane = useRef<HTMLElement>(null)
  const chatPane = useRef<HTMLDivElement>(null)
  const endPane = useRef<HTMLElement>(null)
  const scrim = useRef<HTMLButtonElement>(null)
  const motion = useRef<ReturnType<typeof paneMotion> | null>(null)
  const lastFocus = useRef<HTMLElement | null>(null)
  const report = useRef(onShown)
  const aim = useRef<Pane>("chat")
  const [settled, setSettled] = useState<Pane>("chat")
  const [landing, setLanding] = useState<Pane>("chat")
  const hasEnd = end !== null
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

  useLayoutEffect(() => {
    report.current = onShown
  })

  useLayoutEffect(() => {
    const box = scroller.current
    const chat = chatPane.current
    if (box === null || chat === null) return
    const slide = paneMotion(box, chat)
    motion.current = slide
    slide.move(aim.current, false)
    let touching = false
    let idle: ReturnType<typeof setTimeout> | undefined
    const timed = CSS.supports("animation-timeline: scroll()")
    const track = () => {
      const shares = measure()
      if (!timed) scrim.current?.style.setProperty("opacity", String(dimming(shares)))
      if (touching) return
      const pane = nearest(shares)
      setLanding(pane)
      if (!slide.gliding() && pane !== aim.current) {
        aim.current = pane
        report.current(pane)
      }
      const arrived = settledPane(shares)
      if (arrived === aim.current) setSettled(arrived)
    }
    const rest = () => {
      if (touching || slide.gliding()) return
      clearTimeout(idle)
      track()
      delete box.dataset.from
      const shares = measure()
      if (settledPane(shares) === null) slide.move(nearest(shares), true)
    }
    const scrolled = () => {
      track()
      clearTimeout(idle)
      idle = setTimeout(rest, restMs)
    }
    const touched = (event: TouchEvent) => {
      touching = event.touches.length > 0
      if (touching) {
        clearTimeout(idle)
        slide.stop()
        box.dataset.from = nearest(measure())
      } else {
        scrolled()
      }
    }
    const remember = (event: FocusEvent) => {
      if (event.target instanceof HTMLElement) lastFocus.current = event.target
    }
    track()
    chat.addEventListener("focusin", remember)
    box.addEventListener("scroll", scrolled, { passive: true })
    box.addEventListener("scrollend", rest)
    for (const type of ["touchstart", "touchend", "touchcancel"] as const) {
      box.addEventListener(type, touched, { passive: true })
    }
    return () => {
      slide.stop()
      motion.current = null
      clearTimeout(idle)
      chat.removeEventListener("focusin", remember)
      box.removeEventListener("scroll", scrolled)
      box.removeEventListener("scrollend", rest)
      for (const type of ["touchstart", "touchend", "touchcancel"] as const) {
        box.removeEventListener(type, touched)
      }
    }
  }, [measure])

  useLayoutEffect(() => {
    const target = shown === "end" && !hasEnd ? "chat" : shown
    if (target !== shown) report.current(target)
    if (target !== aim.current) {
      aim.current = target
      motion.current?.move(target, true)
    }
  }, [shown, hasEnd])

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
    <div ref={scroller} className="panes" data-shown={settled} data-landing={landing} data-strip={hasEnd ? "both" : "start"}>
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
          inert={landing === "chat"}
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
