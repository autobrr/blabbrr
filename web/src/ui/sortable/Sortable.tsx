import { closestCenter, DndContext, MouseSensor, TouchSensor, useDndMonitor, useDraggable, useSensor, useSensors, type Active, type Announcements, type CollisionDetection, type Modifier } from "@dnd-kit/core"
import { SortableContext, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable"
import { CSS } from "@dnd-kit/utilities"
import { createContext, useContext, useLayoutEffect, useMemo, useRef, useState, type HTMLAttributes, type KeyboardEventHandler, type MouseEventHandler, type PointerEventHandler, type ReactNode, type TouchEventHandler } from "react"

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
const slideMs = 180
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

type Line = { readonly top: number; readonly start: number; readonly width: number }
type Aim = { readonly drop: ConversationDrop; readonly line: Line | null }

const hits = (element: Element, y: number) => {
  const { top, bottom } = element.getBoundingClientRect()
  return Math.max(top - y, y - bottom, 0)
}

function aimAt(area: HTMLElement, id: Id, { targets, drop }: RowDrag): Aim | null {
  const row = area.querySelector("[data-lifted][data-row]")?.getBoundingClientRect()
  if (!row) return null
  const y = row.top + row.height / 2
  const lists = [...area.querySelectorAll<HTMLElement>("[data-drop-list]")].filter((list) => list.getBoundingClientRect().height > 1)
  const list = lists.reduce<HTMLElement | null>((best, each) => (best && hits(best, y) <= hits(each, y) ? best : each), null)
  const key = list?.dataset["dropList"]
  if (!list || key === undefined) return null
  const others = (targets(id).find((target) => target.list === key)?.rooms ?? []).filter((room) => room !== id).flatMap((room) => {
    const rect = list.querySelector(`[data-row="${String(room)}"]`)?.getBoundingClientRect()
    return rect && rect.height > 1 ? [rect] : []
  })
  const index = others.filter((rect) => rect.top + rect.height / 2 < y).length
  const result = drop(id, key, index)
  if (!result) return null
  if (result.refusal !== undefined) return { drop: result, line: null }
  const frame = area.getBoundingClientRect()
  const zone = list.getBoundingClientRect()
  const edge = others[index]?.top ?? others.at(-1)?.bottom ?? zone.bottom
  const overhang = layout.dropLineOverhangPx
  return { drop: result, line: {
    top: Math.round(edge - frame.top),
    start: zone.left - frame.left - overhang,
    width: zone.width + 2 * overhang,
  } }
}

const sameAim = (left: Aim | null, right: Aim | null) =>
  left?.drop.place === right?.drop.place && left?.drop.refusal === right?.drop.refusal && left?.line?.top === right?.line?.top

export function SortableArea({ rows, children, ...rest }: Omit<HTMLAttributes<HTMLDivElement>, "children"> & { readonly rows: RowDrag; readonly children: ReactNode }) {
  const sensors = useSensors(useSensor(MouseSensor, mouseStart), useSensor(HandleTouchSensor, touchStart))
  const area = useRef<HTMLDivElement>(null)
  const dragged = useRef<Id | string | null>(null)
  const aimed = useRef<Aim | null>(null)
  const [aim, setAim] = useState<Aim | null>(null)
  const [pressing, setPressing] = useState<Id | null>(null)
  const [lifted, setLifted] = useState<Id | null>(null)
  const context = useMemo<Area>(() => ({
    pressing, lifted,
    press: () => { dragged.current = null },
    dropped: (id) => dragged.current === id,
  }), [pressing, lifted])
  const take = (id: Id) => {
    const next = area.current && aimAt(area.current, id, rows)
    aimed.current = next
    if (!sameAim(aim, next)) setAim(next)
  }
  useLayoutEffect(() => { if (lifted !== null) take(lifted) })
  const reset = () => {
    setPressing(null)
    setLifted(null)
    setAim(null)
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
      onDragCancel={reset}
    >
      <AreaContext value={context}>
        <div {...rest} ref={area} data-refused={aim?.drop.refusal === undefined ? undefined : ""}>
          {children}
          {aim?.line && <div className="drop-line" aria-hidden style={{ insetBlockStart: aim.line.top, left: aim.line.start, inlineSize: aim.line.width }} />}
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
    transition: stillMotion() ? null : { duration: slideMs, easing: "cubic-bezier(0.25, 1, 0.5, 1)" },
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
