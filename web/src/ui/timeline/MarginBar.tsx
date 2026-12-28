import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type RefObject } from "react"

import { buildRows, marginKeys, type MarginLine } from "@/core/presentation"
import type { RowBlock } from "@/core/timeline"

import { fullTime, KeyHints } from "../kit"
import { slideFrom } from "./slide"

const reach = 30
const inset = 8

type Props = { readonly blocks: readonly RowBlock[]; readonly scroller: RefObject<HTMLDivElement | null> }

function nearest(box: HTMLElement, y: number, most: number) {
  const { top, bottom } = box.getBoundingClientRect()
  let found: HTMLElement | null = null
  let distance = most
  for (const marks of box.querySelectorAll<HTMLElement>(".content .margin-marks")) {
    const rect = marks.getBoundingClientRect()
    const center = (rect.top + rect.bottom) / 2
    if (center < top || center > bottom) continue
    const away = Math.abs(center - y)
    if (away < distance) {
      found = marks
      distance = away
    }
  }
  return found
}

function linesAt(blocks: readonly RowBlock[], id: number): readonly MarginLine[] {
  const block = blocks.find(({ chunk }) => chunk.messages.some((message) => message.id === id))
  const rows = block ? buildRows(block.chunk.messages, block.before, block.divider, "margin") : []
  const groups = rows.flatMap((row) => row.kind === "activity" && row.activity.kind === "margin" ? [row.activity.lines] : [])
  return groups.find((lines) => lines.some((line) => line.id === id)) ?? []
}

export function MarginBar({ blocks, scroller }: Props) {
  const bar = useRef<HTMLDivElement>(null)
  const callout = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const pointer = useRef<number | null>(null)
  const resting = useRef(false)
  const keys = useRef<HTMLDivElement>(null)
  const [pinned, setPinned] = useState(false)
  const [clicked, setClicked] = useState(false)
  const [held, setHeld] = useState<HTMLElement | null>(null)

  const track = (y: number) => {
    if (scroller.current) setHeld(nearest(scroller.current, y, held === null ? reach : Infinity))
  }
  const release = () => {
    pointer.current = null
    resting.current = false
    setPinned(false)
    setHeld(null)
  }
  const pin = (next: HTMLElement) => {
    pointer.current = null
    resting.current = false
    setPinned(true)
    setHeld(next)
  }
  const place = () => {
    const box = callout.current
    if (!box || !held?.isConnected || !list.current || !scroller.current || !bar.current) return null
    const { top, bottom } = scroller.current.getBoundingClientRect()
    const marks = held.getBoundingClientRect()
    const words = list.current.offsetHeight + box.offsetHeight - box.clientHeight
    const hints = keys.current?.offsetHeight ?? 0
    const height = words + hints
    const y = Math.max(top + inset, Math.min((marks.top + marks.bottom - words) / 2, bottom - inset - height))
    const seated = { held, top: y - bar.current.getBoundingClientRect().top, height, hints }
    box.style.insetBlockStart = `${seated.top}px`
    box.style.blockSize = `calc(${height}px + var(--taller))`
    return seated
  }
  const onScroll = useEffectEvent(() => {
    if (pointer.current !== null) track(pointer.current)
    else if (!pinned && !resting.current) setHeld(null)
    place()
  })
  const onOutside = useEffectEvent((event: PointerEvent) => {
    if (!(event.target instanceof Node) || !bar.current?.contains(event.target)) release()
  })
  const onMove = useEffectEvent((event: PointerEvent) => {
    if (pinned || event.pointerType !== "mouse" || event.target === bar.current) return
    const box = callout.current?.getBoundingClientRect()
    const edge = bar.current?.getBoundingClientRect()
    if (!box || !edge || !scroller.current || !(event.target instanceof Node)) return
    const { top, bottom } = scroller.current.getBoundingClientRect()
    const between = event.clientX >= box.right && event.clientX <= edge.left && event.clientY >= top && event.clientY <= bottom
    if (between || callout.current?.contains(event.target)) {
      pointer.current = null
      resting.current = true
    } else release()
  })
  const onLeave = useEffectEvent(() => { if (!pinned) release() })
  const onEscape = useEffectEvent((event: KeyboardEvent) => {
    if (event.key === "Escape") release()
  })
  const onRows = useEffectEvent(() => {
    if (held === null || held.isConnected) return
    const [first] = linesAt(blocks, Number(held.dataset.margin))
    const next = first && scroller.current?.querySelector<HTMLElement>(`.content [data-margin="${first.id}"]`)
    if (next) setHeld(next)
    else release()
  })
  const step = (by: -1 | 1) => {
    const box = scroller.current
    if (!box) return
    const all = Array.from(box.querySelectorAll<HTMLElement>(".content .margin-marks"))
    const at = held === null ? -1 : all.indexOf(held)
    const next = at < 0 ? nearest(box, box.getBoundingClientRect().bottom, Infinity) ?? all.at(-1) : all[at + by]
    if (!next) return
    next.scrollIntoView({ block: "nearest" })
    pin(next)
  }
  const onKeyDown = (event: React.KeyboardEvent) => {
    if (event.ctrlKey || event.metaKey || event.altKey) return
    const page = list.current
    if (event.key === "ArrowUp" || event.key === "ArrowDown") step(event.key === "ArrowUp" ? -1 : 1)
    else if (held !== null && event.key === "Escape") release()
    else if (page && (event.key === "PageUp" || event.key === "PageDown")) page.scrollBy({ top: page.clientHeight * (event.key === "PageUp" ? -0.9 : 0.9) })
    else return
    event.preventDefault()
    event.stopPropagation()
  }

  useEffect(() => {
    const box = scroller.current
    if (!box) return
    const listener = () => onScroll()
    box.addEventListener("scroll", listener, { passive: true })
    return () => box.removeEventListener("scroll", listener)
  }, [scroller])

  useEffect(() => {
    if (held === null || !scroller.current) return
    const rows = new MutationObserver(() => onRows())
    rows.observe(scroller.current, { childList: true, subtree: true })
    const outside = (event: PointerEvent) => onOutside(event)
    const move = (event: PointerEvent) => onMove(event)
    const leave = (event: PointerEvent) => { if (event.pointerType === "mouse") onLeave() }
    const escape = (event: KeyboardEvent) => onEscape(event)
    document.addEventListener("pointerdown", outside)
    document.addEventListener("pointermove", move)
    document.documentElement.addEventListener("pointerleave", leave)
    document.addEventListener("keydown", escape)
    return () => {
      rows.disconnect()
      document.removeEventListener("pointerdown", outside)
      document.removeEventListener("pointermove", move)
      document.documentElement.removeEventListener("pointerleave", leave)
      document.removeEventListener("keydown", escape)
    }
  }, [held, scroller])

  useLayoutEffect(() => {
    if (!held) return
    held.toggleAttribute("data-held", true)
    return () => { held.toggleAttribute("data-held", false) }
  }, [held])

  const seat = useRef<ReturnType<typeof place>>(null)
  useLayoutEffect(() => {
    const before = seat.current
    const now = place()
    seat.current = now
    if (callout.current && before && now && (before.held !== now.held || before.height !== now.height)) {
      slideFrom(callout.current, before.top - now.top, before.height - now.height)
      if (keys.current && before.hints > 0) slideFrom(keys.current, before.height - now.height, 0)
    }
  })

  return (
    <div
      ref={bar}
      className="margin-bar"
      data-clicked={clicked ? "" : undefined}
      role="group"
      tabIndex={0}
      aria-label="Joins and leaves"
      onMouseDown={(event) => { if (event.target === event.currentTarget && !pinned) event.preventDefault() }}
      onFocus={(event) => { if (!pinned && event.currentTarget.matches(":focus-visible")) step(1) }}
      onBlur={() => {
        setPinned(false)
        setClicked(false)
        if (pointer.current === null && !resting.current) setHeld(null)
      }}
      onKeyDown={onKeyDown}
      onPointerMove={(event) => {
        if (pinned || event.target !== event.currentTarget) return
        resting.current = false
        if (event.pointerType === "mouse") pointer.current = event.clientY
        track(event.clientY)
      }}
      onPointerDown={(event) => {
        if (event.button !== 0 || event.target !== event.currentTarget || !scroller.current) return
        const mouse = event.pointerType === "mouse"
        const next = nearest(scroller.current, event.clientY, mouse && held !== null ? Infinity : reach)
        if (next === null || (next === held && (pinned || !mouse))) release()
        else if (mouse) {
          pin(next)
          setClicked(true)
        } else setHeld(next)
      }}
    >
      <span className="sr-only" aria-live="polite">{held?.getAttribute("aria-label")}</span>
      {held !== null && (
        <div ref={callout} className="margin-callout">
          <div key={held.dataset.margin} ref={list} className="margin-lines">
            {linesAt(blocks, Number(held.dataset.margin)).map((line) => (
              <p key={line.id} className="event-line" title={fullTime(line.ts)}>{line.text}</p>
            ))}
          </div>
          {pinned && <div ref={keys}><KeyHints hints={marginKeys} className="margin-keys" /></div>}
        </div>
      )}
    </div>
  )
}
