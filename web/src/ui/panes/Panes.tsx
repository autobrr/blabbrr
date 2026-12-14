import { useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type ReactNode, type Ref } from "react"

import { backToChat } from "@/core/presentation"

import { paneMotion } from "./glide"
import type { Pane } from "./settle"

export type ShowPane = (pane: Pane, started?: number) => void

type Destination = { pane: Pane; started?: number; focus?: HTMLElement | null; editing?: string | null }

type Props = {
  readonly returnTarget: () => HTMLElement | null
  readonly ref: Ref<ShowPane>
  readonly start: ReactNode
  readonly startLabel: string
  readonly end: ReactNode | null
  readonly endLabel: string
  readonly children: ReactNode
}

const typed = "input, textarea, [contenteditable]:not([contenteditable='false'])"

function editingPane() {
  const field = document.activeElement
  return field?.matches(typed) ? field.closest("[data-pane]")?.getAttribute("data-pane") : null
}

export function Panes({ ref, returnTarget, start, startLabel, end, endLabel, children }: Props) {
  const track = useRef<HTMLDivElement>(null)
  const startPane = useRef<HTMLElement>(null)
  const endPane = useRef<HTMLElement>(null)
  const scrim = useRef<HTMLButtonElement>(null)
  const motion = useRef<ReturnType<typeof paneMotion> | null>(null)
  const lastFocus = useRef<HTMLElement | null>(null)
  const [{ pane: shown, started, focus, editing }, show] = useState<Destination>({ pane: "chat" })
  const [settled, setSettled] = useState<Pane>("chat")
  const [landing, setLanding] = useState<Pane>("chat")
  const hasEnd = end !== null
  const open = shown !== "chat"
  const holding = !focus && editing === settled ? editing : null

  useImperativeHandle(ref, () => (pane, started) => {
    show({ pane, started, focus: pane === "chat" ? returnTarget() : null, editing: editingPane() })
  }, [returnTarget])

  useLayoutEffect(() => {
    const row = track.current
    const start = startPane.current
    const dim = scrim.current
    if (!row || !start || !dim) return
    const slide = paneMotion({
      track: row,
      start,
      scrim: dim,
      choose: (pane) => show({ pane, editing: editingPane() }),
      land: setLanding,
      settle: setSettled,
    })
    motion.current = slide
    return () => {
      slide.destroy()
      motion.current = null
    }
  }, [])

  useLayoutEffect(() => {
    motion.current?.sync(shown, hasEnd, started)
  }, [shown, hasEnd, started])

  useLayoutEffect(() => {
    focus?.focus({ preventScroll: true })
  }, [focus])

  useEffect(() => {
    if (settled !== landing || settled !== shown) return
    const active = document.activeElement
    if (settled === "chat") {
      const back = lastFocus.current
      const lost = active === null || active === document.body || active === scrim.current || startPane.current?.contains(active) === true || endPane.current?.contains(active) === true
      if (!lost) return
      if (focus?.isConnected) {
        focus.focus({ preventScroll: true })
      } else if (back !== null && back.isConnected && !back.matches(typed)) {
        back.focus({ preventScroll: true })
      }
      return
    }
    const pane = settled === "start" ? startPane.current : endPane.current
    if (pane !== null && !pane.contains(active)) {
      pane.focus({ preventScroll: true })
    }
  }, [focus, landing, settled, shown])

  useLayoutEffect(() => {
    if (!open) {
      return
    }
    const back = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) {
        event.preventDefault()
        show({ pane: "chat" })
      }
    }
    document.addEventListener("keydown", back)
    return () => document.removeEventListener("keydown", back)
  }, [open])

  return (
    <div
      className="panes"
      data-shown={settled}
      data-landing={landing}
      onPointerDownCapture={(event) => {
        if (event.pointerType !== "touch" || !(event.target instanceof Element)) return
        const toggle = event.target.closest("[data-pane-toggle]")
        if (toggle !== null && (toggle === scrim.current || editingPane())) {
          event.preventDefault()
        }
      }}
    >
      <div ref={track} className="pane-track">
        <aside ref={startPane} className="pane-side" data-pane="start" role="dialog" aria-modal={shown === "start"} aria-label={startLabel} tabIndex={-1} inert={shown !== "start" && holding !== "start"}>
          {start}
        </aside>
        <div className="pane-chat" data-pane="chat">
          <div className="pane-chat-body" inert={settled !== "chat" && !focus} onFocus={(event) => { lastFocus.current = event.target }}>
            {children}
          </div>
          <button
            ref={scrim}
            type="button"
            className="panes-scrim"
            data-pane-toggle=""
            aria-label={backToChat}
            inert={landing === "chat"}
          />
        </div>
        {end !== null && (
          <aside ref={endPane} className="pane-side" data-pane="end" role="dialog" aria-modal={shown === "end"} aria-label={endLabel} tabIndex={-1} inert={shown !== "end" && holding !== "end"}>
            {end}
          </aside>
        )}
      </div>
    </div>
  )
}
