import { closestCenter, DndContext, MouseSensor, TouchSensor, useDndMonitor, useDraggable, useSensor, useSensors, type Active, type Announcements, type CollisionDetection, type Modifier } from "@dnd-kit/core"
import { SortableContext, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable"
import { CSS } from "@dnd-kit/utilities"
import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type HTMLAttributes, type KeyboardEventHandler, type MouseEventHandler, type PointerEventHandler, type ReactNode, type TouchEventHandler } from "react"

import { dragWords, layout, moved, stepped, type ConversationDrop, type DropTarget } from "@/core/presentation"

type Id = number

export type Grip = {
  readonly ref: (element: HTMLElement | null) => void
  readonly onPointerDownCapture: PointerEventHandler<HTMLElement>
  readonly onClickCapture: MouseEventHandler<HTMLElement>
  readonly onMouseDown: MouseEventHandler<HTMLElement>
  readonly onTouchStart: TouchEventHandler<HTMLElement>
  readonly onKeyDown: KeyboardEventHandler<HTMLElement>
}

type List = {
  readonly items: readonly Id[]
  readonly name: (id: Id) => string
  readonly onMove: (order: Id[]) => void
}

type Row = { readonly room: Id }

type Area = {
  readonly pressing: Id | null
  readonly lifted: Id | null
  readonly press: () => void
  readonly dropped: (id: Id | string) => boolean
}

const ListContext = createContext<(List & { readonly step: (id: Id, by: number) => void }) | null>(null)
const AreaContext = createContext<Area | null>(null)

const holdMs = 250
const holdSlackPx = 6
const mouseSlackPx = layout.dragSlackPx
const slide = { duration: 180, easing: "cubic-bezier(0.25, 1, 0.5, 1)" }
const mouseStart = { activationConstraint: { distance: mouseSlackPx } }
const touchStart = { activationConstraint: { delay: holdMs, tolerance: holdSlackPx } }

const upAndDown: Modifier = ({ transform }) => ({ ...transform, x: 0 })

const stillMotion = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches

class HandleTouchSensor extends TouchSensor {
  constructor(props: ConstructorParameters<typeof TouchSensor>[0]) {
    const { target } = props.event
    const atOnce = target instanceof Element && target.closest("[data-drag-handle]")
    super(atOnce ? { ...props, options: { ...props.options, ...mouseStart } } : props)
  }
}

const listOf = (active: Active) => active.data.current?.["list"] as List | undefined
const rowOf = (active: Active) => active.data.current as Row

const ownList: CollisionDetection = (args) => closestCenter({
  ...args,
  droppableContainers: args.droppableContainers.filter(({ id }) => listOf(args.active)?.items.includes(Number(id))),
})

const position = (name: string, id: Id, order: readonly Id[]) => `${name} is now ${order.indexOf(id) + 1} of ${order.length}.`

export type RowDrag = {
  readonly name: (id: Id) => string
  readonly targets: (id: Id) => readonly DropTarget[]
  readonly drop: (id: Id, list: string, index: number) => ConversationDrop | null
  readonly onDrop: (id: Id, drop: ConversationDrop) => void
}

type Rest = { readonly top: number; readonly bottom: number }
type Shift = { readonly below: number; readonly by: number }
type Gap = { readonly list: Element; readonly from: number; readonly to: number | null; readonly height: number; readonly emptied: Shift | null; readonly added: Shift | null }
type Aim = { readonly drop: ConversationDrop; readonly gap: Gap | null }

function restOf(area: HTMLElement, element: HTMLElement): Rest {
  let top = 0
  for (let at: Element | null = element; at instanceof HTMLElement && at !== area; at = at.offsetParent) top += at.offsetTop
  return { top, bottom: top + element.offsetHeight }
}

const middle = ({ top, bottom }: Rest) => (top + bottom) / 2
const hits = ({ top, bottom }: Rest, y: number) => Math.max(top - y, y - bottom, 0)

function emptiedBy(area: HTMLElement, row: HTMLElement): Shift | null {
  const group = row.closest<HTMLElement>("[data-emptied]")
  const next = group?.nextElementSibling
  if (!group) return null
  const { top, bottom } = restOf(area, group)
  const hint = group.querySelector<HTMLElement>(".left-hint")
  const after = next instanceof HTMLElement ? restOf(area, next).top : bottom
  return { below: bottom, by: hint ? hint.offsetHeight : row.offsetHeight + top - after }
}

function addedBy(area: HTMLElement, hint: Element, { top: below, bottom }: Rest): Shift | null {
  if (!hint.hasAttribute("data-over")) return { below, by: below - bottom }
  const label = hint.querySelector<HTMLElement>(".added-label")
  if (!label) return null
  return { below, by: label.offsetHeight + parseFloat(getComputedStyle(area).rowGap) }
}

const shiftAt = (shift: Shift | null, top: number) => (shift && top >= shift.below ? shift.by : 0)

function slideOf(top: number, { from, to, height }: Gap) {
  if (to === null) return top > from ? -height : 0
  if (top >= to && top < from) return height
  return top > from && top < to ? -height : 0
}

function slideRows(area: HTMLElement, gap: Gap | null) {
  const lifted = area.querySelector("[data-lifted][data-row]")
  for (const group of area.querySelectorAll("[data-emptied]")) group.toggleAttribute("data-leaving", !!gap?.emptied && group.contains(lifted))
  for (const hint of area.querySelectorAll(".empty-list")) hint.toggleAttribute("data-added", !!gap?.added && hint.contains(gap.list))
  for (const element of area.querySelectorAll<HTMLElement>("[data-slide]")) {
    const network = element.closest<HTMLElement>(".network")
    const split = !!network && !!gap && (network.contains(gap.list) || network.contains(lifted))
    const nested = !!element.parentElement?.closest("[data-slide]:not(.network)")
    const still = nested || element === lifted || (network && element !== network && !split)
    const { top } = restOf(area, element)
    const shift = gap && !still && !(element === network && split) ? shiftAt(gap.emptied, top) + shiftAt(gap.added, top) : null
    const by = gap && shift !== null ? slideOf(top, gap) + shift : 0
    element.style.translate = by ? `0 ${String(by)}px` : ""
    if (element.matches(".network-row")) {
      network?.style.setProperty("--guide-start", `${String(by)}px`)
      const removed = split && gap.to === null ? gap.height : 0
      network?.style.setProperty("--guide-end", `${String((shift ?? 0) - removed)}px`)
    }
  }
}

function aimAt(area: HTMLElement, id: Id, { targets, drop }: RowDrag): Aim | null {
  const row = area.querySelector<HTMLElement>("[data-lifted][data-row]")
  if (!row) return null
  const drawn = row.getBoundingClientRect()
  const y = drawn.top + drawn.height / 2 - area.getBoundingClientRect().top
  const emptied = emptiedBy(area, row)
  const lists = [...area.querySelectorAll<HTMLElement>("[data-drop-list]")]
    .filter((element) => !element.closest("[inert]") && element.offsetHeight > 1)
    .map((element) => {
      const rest = restOf(area, element)
      const label = element.closest(".empty-list[data-added]:not([data-closed])")?.querySelector<HTMLElement>(".added-label")
      const bounds = label ? { top: rest.top, bottom: rest.top + label.offsetHeight + row.offsetHeight } : rest
      return { element, rest, bounds }
    })
  const aim = (shifted: Shift | null): Aim | null => {
    const at = ({ top }: Rest) => y - shiftAt(shifted, top)
    const over = lists.reduce<typeof lists[number] | null>((best, each) => (best && hits(best.bounds, at(best.rest)) <= hits(each.bounds, at(each.rest)) ? best : each), null)
    const key = over?.element.dataset["dropList"]
    if (!over || key === undefined) return null
    const target = targets(id).find((entry) => entry.list === key)
    const restsOf = (rooms: readonly Id[]) => rooms.flatMap((room) => {
      const peer = over.element.querySelector<HTMLElement>(`[data-row="${String(room)}"]`)
      const rest = peer && restOf(area, peer)
      return rest && rest.bottom - rest.top > 1 ? [rest] : []
    })
    const others = restsOf((target?.rooms ?? []).filter((room) => room !== id))
    const [below] = restsOf(target?.next ? [target.next] : [])
    const index = others.filter((rest) => middle(rest) < at(rest)).length
    const result = drop(id, key, index)
    if (!result) return null
    if (result.refusal !== undefined) return { drop: result, gap: null }
    const from = restOf(area, row).top
    const hint = over.element.closest(".empty-list")
    const empty = hint && over.rest.top < from ? over.rest.top : over.rest.bottom
    const added = hint && addedBy(area, hint, over.rest)
    const closed = (hint ?? over.element).hasAttribute("data-closed")
    const hidden = closed && !(over.element.matches(".network") && row.querySelector(".room[aria-current], .room[data-unread]"))
    const to = hidden ? null : others[index]?.top ?? others.at(-1)?.bottom ?? below?.top ?? empty
    return { drop: result, gap: { list: over.element, from, to, height: drawn.height, emptied: over.element.contains(row) ? null : emptied, added } }
  }
  const next = aim(emptied)
  return !emptied || next?.gap?.emptied ? next : aim(null)
}

const slideMotion = { "--slide": `${String(slide.duration)}ms ${slide.easing}` } as CSSProperties

export function SortableArea({ rows, children, ...rest }: Omit<HTMLAttributes<HTMLDivElement>, "children"> & { readonly rows: RowDrag; readonly children: ReactNode }) {
  const sensors = useSensors(useSensor(MouseSensor, mouseStart), useSensor(HandleTouchSensor, touchStart))
  const area = useRef<HTMLDivElement>(null)
  const dragged = useRef<Id | string | null>(null)
  const aimed = useRef<Aim | null>(null)
  const [refused, setRefused] = useState(false)
  const [pressing, setPressing] = useState<Id | null>(null)
  const [lifted, setLifted] = useState<Id | null>(null)
  const context = useMemo<Area>(() => ({
    pressing, lifted,
    press: () => { dragged.current = null },
    dropped: (id) => dragged.current === id,
  }), [pressing, lifted])
  const settling = useRef<number | undefined>(undefined)
  const take = (id: Id) => {
    if (!area.current) return
    const next = aimAt(area.current, id, rows)
    aimed.current = next
    slideRows(area.current, next?.gap ?? null)
    setRefused(next?.drop.refusal !== undefined)
  }
  const still = () => {
    clearTimeout(settling.current)
    area.current?.removeAttribute("data-sliding")
  }
  useLayoutEffect(() => { if (lifted !== null) take(lifted) })
  useLayoutEffect(() => {
    const list = area.current
    if (lifted === null || !list) return
    still()
    list.setAttribute("data-sliding", "")
    return () => {
      if (aimed.current?.drop.move) still()
      else settling.current = window.setTimeout(still, 2 * slide.duration)
      slideRows(list, null)
    }
  }, [lifted])
  useEffect(() => still, [])
  const reset = () => {
    setPressing(null)
    setLifted(null)
    setRefused(false)
  }
  const announcements: Announcements = {
    onDragStart: ({ active }) => {
      const list = listOf(active)
      return dragWords.lifted(list ? list.name(Number(active.id)) : rows.name(rowOf(active).room))
    },
    onDragMove: ({ active }) => {
      if (listOf(active) || !aimed.current) return undefined
      const { refusal, place } = aimed.current.drop
      return refusal ?? dragWords.over(rows.name(rowOf(active).room), place)
    },
    onDragOver: ({ active, over }) => {
      const list = listOf(active)
      return list && over ? `${list.name(Number(active.id))} is over ${list.name(Number(over.id))}.` : undefined
    },
    onDragEnd: ({ active, over }) => {
      const list = listOf(active)
      if (list) {
        const id = Number(active.id)
        const order = over === null ? list.items : moved(list.items, list.items.indexOf(id), list.items.indexOf(Number(over.id)))
        return `Dropped. ${position(list.name(id), id, order)}`
      }
      const name = rows.name(rowOf(active).room)
      const drop = aimed.current?.drop
      return drop ? drop.refusal ?? dragWords.dropped(name, drop.place) : dragWords.back(name)
    },
    onDragCancel: ({ active }) => {
      const list = listOf(active)
      return dragWords.back(list ? list.name(Number(active.id)) : rows.name(rowOf(active).room))
    },
  }
  return (
    <DndContext
      sensors={sensors}
      collisionDetection={ownList}
      modifiers={[upAndDown]}
      autoScroll={{ threshold: { x: 0, y: 0.15 } }}
      accessibility={{ announcements, screenReaderInstructions: { draggable: "Press and hold, then drag to move it. Alt and the arrow keys move it too." } }}
      onDragPending={({ id, constraint }) => setPressing("delay" in constraint ? Number(id) : null)}
      onDragAbort={() => setPressing(null)}
      onDragStart={({ active, activatorEvent }) => {
        still()
        dragged.current = active.id
        aimed.current = null
        setPressing(null)
        if (!listOf(active)) setLifted(rowOf(active).room)
        if ("touches" in activatorEvent && "vibrate" in navigator) {
          navigator.vibrate(8)
        }
      }}
      onDragMove={({ active }) => { if (!listOf(active)) take(rowOf(active).room) }}
      onDragEnd={({ active, over }) => {
        reset()
        const list = listOf(active)
        if (!list) {
          if (aimed.current) rows.onDrop(rowOf(active).room, aimed.current.drop)
        } else if (over !== null && active.id !== over.id) {
          list.onMove(moved(list.items, list.items.indexOf(Number(active.id)), list.items.indexOf(Number(over.id))))
        }
      }}
      onDragCancel={() => {
        aimed.current = null
        reset()
      }}
    >
      <AreaContext value={context}>
        <div {...rest} ref={area} data-refused={refused ? "" : undefined} style={slideMotion}>
          {children}
        </div>
      </AreaContext>
    </DndContext>
  )
}

export const useLifted = () => useContext(AreaContext)?.lifted ?? null

export function SortableList({ items, name, onMove, children }: List & { readonly children: ReactNode }) {
  const [said, setSaid] = useState<{ id: Id; text: string } | null>(null)
  if (said && said.text !== position(name(said.id), said.id, items)) setSaid(null)
  useDndMonitor({ onDragStart: () => setSaid(null) })
  const step = (id: Id, by: number) => {
    const order = stepped(items, id, by)
    if (order === null) {
      return
    }
    const focused = document.activeElement
    onMove(order)
    setSaid({ id, text: position(name(id), id, order) })
    requestAnimationFrame(() => {
      if (focused instanceof HTMLElement && focused.isConnected && document.activeElement !== focused) {
        focused.focus({ preventScroll: true })
      }
      if (focused instanceof HTMLElement) {
        focused.scrollIntoView({ block: "nearest" })
      }
    })
  }
  return (
    <>
      <SortableContext items={[...items]} strategy={verticalListSortingStrategy}>
        <ListContext value={{ items, name, onMove, step }}>{children}</ListContext>
      </SortableContext>
      <p className="sr-only" aria-live="polite">
        {said?.text}
      </p>
    </>
  )
}

export function useDragRow(room: Id, disabled: boolean) {
  const area = useContext(AreaContext)
  const id = `row:${String(room)}`
  const { setNodeRef, listeners, transform, isDragging } = useDraggable({ id, disabled, data: { room } satisfies Row })
  const sensed = (listeners ?? {}) as Partial<Pick<Grip, "onMouseDown" | "onTouchStart">>
  return {
    row: {
      ref: setNodeRef,
      style: isDragging && transform ? { transform: `translateY(${String(transform.y)}px)` } : undefined,
      "data-row": room,
      "data-slide": "",
      "data-lifted": isDragging ? "" : undefined,
      onPointerDownCapture: () => area?.press(),
      onClickCapture: ((event) => {
        if (event.detail > 0 && area?.dropped(id)) {
          event.preventDefault()
          event.stopPropagation()
        }
      }) satisfies MouseEventHandler<HTMLElement>,
      onMouseDown: sensed.onMouseDown,
    },
    handle: { "data-drag-handle": "", onTouchStart: sensed.onTouchStart },
  }
}

type ItemProps = Omit<HTMLAttributes<HTMLDivElement>, "children" | "style" | "id"> & {
  readonly id: Id
  readonly inert?: boolean
  readonly children: (grip: Grip) => ReactNode
}

export function SortableItem({ id, children, ...rest }: ItemProps) {
  const list = useContext(ListContext)
  const area = useContext(AreaContext)
  const { setNodeRef, setActivatorNodeRef, listeners, transform, transition, isDragging } = useSortable({
    id,
    data: { list },
    disabled: { draggable: rest.inert === true, droppable: rest.inert === true },
    transition: stillMotion() ? null : slide,
  })
  const sensed = (listeners ?? {}) as Partial<Pick<Grip, "onMouseDown" | "onTouchStart">>
  const grip: Grip = {
    ref: setActivatorNodeRef,
    onPointerDownCapture: () => area?.press(),
    onClickCapture: (event) => {
      if (event.detail > 0 && area?.dropped(id)) {
        event.preventDefault()
        event.stopPropagation()
      }
    },
    onMouseDown: (event) => sensed.onMouseDown?.(event),
    onTouchStart: (event) => sensed.onTouchStart?.(event),
    onKeyDown: (event) => {
      if (event.defaultPrevented) return
      if (!event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || (event.key !== "ArrowUp" && event.key !== "ArrowDown")) {
        return
      }
      event.preventDefault()
      if (event.target instanceof Element && event.target.closest('[aria-haspopup="menu"]')) return
      list?.step(id, event.key === "ArrowUp" ? -1 : 1)
    },
  }
  return (
    <div
      {...rest}
      ref={setNodeRef}
      style={isDragging && transform
        ? { translate: `0 ${String(transform.y)}px` }
        : { transform: CSS.Translate.toString(transform), transition }}
      data-lifted={isDragging ? "" : undefined}
      data-pressing={area?.pressing === id ? "" : undefined}
    >
      {children(grip)}
    </div>
  )
}
