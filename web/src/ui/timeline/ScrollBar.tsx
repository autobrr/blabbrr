import { useEffect, useEffectEvent, useRef, useState, type RefObject } from "react"

const gap = 4
const shortest = 40
const idleMs = 800

export function ScrollBar({ scroller }: { readonly scroller: RefObject<HTMLDivElement | null> }) {
  const track = useRef<HTMLDivElement>(null)
  const view = useRef<HTMLDivElement>(null)
  const thumb = useRef<HTMLDivElement>(null)
  const grip = useRef<number | null>(null)
  const idle = useRef<number | undefined>(undefined)
  const [shown, setShown] = useState(false)

  const travel = (box: HTMLElement) => {
    const range = box.scrollHeight - box.clientHeight
    const room = box.clientHeight - 2 * gap
    const length = Math.max(shortest, room * box.clientHeight / box.scrollHeight)
    return { range, length, distance: room - length }
  }
  const place = useEffectEvent(() => {
    const box = scroller.current
    if (!box || !view.current || !thumb.current) return
    const { range, length, distance } = travel(box)
    view.current.style.blockSize = `${box.clientHeight}px`
    thumb.current.style.blockSize = `${length}px`
    thumb.current.style.translate = `0 ${gap + (range > 0 ? 1 + box.scrollTop / range : 0) * distance}px`
  })
  const rest = () => {
    window.clearTimeout(idle.current)
    idle.current = window.setTimeout(() => {
      if (grip.current === null && !track.current?.matches(":hover")) setShown(false)
    }, idleMs)
  }
  const onScroll = useEffectEvent(() => {
    place()
    setShown(true)
    rest()
  })
  const drag = (by: number) => {
    const box = scroller.current
    if (!box) return
    const { range, distance } = travel(box)
    if (distance > 0) box.scrollBy({ top: by / distance * range, behavior: "instant" })
  }
  const release = () => {
    grip.current = null
    rest()
  }

  useEffect(() => {
    const box = scroller.current
    if (!box || !track.current) return
    const listener = () => onScroll()
    const sizes = new ResizeObserver(() => place())
    sizes.observe(box)
    sizes.observe(track.current)
    box.addEventListener("scroll", listener, { passive: true })
    return () => {
      sizes.disconnect()
      box.removeEventListener("scroll", listener)
      window.clearTimeout(idle.current)
    }
  }, [scroller])

  return (
    <div
      ref={track}
      className="scroll-track"
      data-shown={shown ? "" : undefined}
      aria-hidden
      onMouseDown={(event) => event.preventDefault()}
      onPointerDown={(event) => {
        if (event.button !== 0 || !thumb.current) return
        event.currentTarget.setPointerCapture(event.pointerId)
        grip.current = event.clientY
        const { top, bottom } = thumb.current.getBoundingClientRect()
        if (event.clientY < top || event.clientY > bottom) drag(event.clientY - (top + bottom) / 2)
      }}
      onPointerMove={(event) => {
        if (grip.current === null) return
        drag(event.clientY - grip.current)
        grip.current = event.clientY
      }}
      onPointerLeave={rest}
      onLostPointerCapture={release}
    >
      <div ref={view} className="scroll-view">
        <div ref={thumb} className="scroll-thumb" />
      </div>
    </div>
  )
}
