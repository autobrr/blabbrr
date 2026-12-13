import { closestCenter, DndContext, MouseSensor, TouchSensor, useSensor, useSensors, type Announcements, type DragEndEvent, type Modifier, type UniqueIdentifier } from "@dnd-kit/core"
import { SortableContext, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable"
import { CSS } from "@dnd-kit/utilities"
import { createContext, useContext, useRef, useState, type HTMLAttributes, type KeyboardEvent, type KeyboardEventHandler, type MouseEventHandler, type PointerEventHandler, type ReactNode, type TouchEventHandler } from "react"

import { layout, moved, stepped } from "@/core/presentation"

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
  readonly step: (id: Id, by: number, event: KeyboardEvent<HTMLElement>) => void
  readonly pressing: Id | null
  readonly press: () => void
  readonly dropped: (id: Id) => boolean
}

const ListContext = createContext<List | null>(null)

const holdMs = 250
const holdSlackPx = 6
const mouseSlackPx = layout.dragSlackPx
const slideMs = 180

const upAndDown: Modifier = ({ transform }) => ({ ...transform, x: 0 })

const stillMotion = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches

const asId = (id: UniqueIdentifier) => Number(id)

type ListProps = {
  readonly items: readonly Id[]
  readonly name: (id: Id) => string
  readonly onMove: (order: Id[]) => void
  readonly children: ReactNode
}

export function SortableList({ items, name, onMove, children }: ListProps) {
  const sensors = useSensors(useSensor(MouseSensor, { activationConstraint: { distance: mouseSlackPx } }), useSensor(TouchSensor, { activationConstraint: { delay: holdMs, tolerance: holdSlackPx } }))
  const dragged = useRef<Id | null>(null)
  const press = () => { dragged.current = null }
  const dropped = (id: Id) => dragged.current === id
  const [pressing, setPressing] = useState<Id | null>(null)
  const [said, setSaid] = useState<{ id: Id; text: string } | null>(null)
  const place = (id: Id, order: readonly Id[]) => `${name(id)} is now ${order.indexOf(id) + 1} of ${order.length}.`
  if (said && said.text !== place(said.id, items)) setSaid(null)
  const announcements: Announcements = {
    onDragStart: ({ active }) => `Picked up ${name(asId(active.id))}.`,
    onDragOver: ({ active, over }) => (over === null ? undefined : `${name(asId(active.id))} is over ${name(asId(over.id))}.`),
    onDragEnd: ({ active, over }) => {
      const order = over === null ? items : moved(items, items.indexOf(asId(active.id)), items.indexOf(asId(over.id)))
      return `Dropped. ${place(asId(active.id), order)}`
    },
    onDragCancel: ({ active }) => `${name(asId(active.id))} was put back.`,
  }
  const settle = ({ active, over }: DragEndEvent) => {
    setPressing(null)
    if (over === null || active.id === over.id) {
      return
    }
    onMove(moved(items, items.indexOf(asId(active.id)), items.indexOf(asId(over.id))))
  }
  const step = (id: Id, by: number, event: KeyboardEvent<HTMLElement>) => {
    const order = stepped(items, id, by)
    if (order === null) {
      return
    }
    event.preventDefault()
    const focused = document.activeElement
    onMove(order)
    setSaid({ id, text: place(id, order) })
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
    <DndContext
      sensors={sensors}
      collisionDetection={closestCenter}
      modifiers={[upAndDown]}
      autoScroll={{ threshold: { x: 0, y: 0.15 } }}
      accessibility={{ announcements, screenReaderInstructions: { draggable: "Press and hold, then drag to move it. Alt and the arrow keys move it too." } }}
      onDragPending={({ id, constraint }) => setPressing("delay" in constraint ? asId(id) : null)}
      onDragAbort={() => setPressing(null)}
      onDragStart={({ active, activatorEvent }) => {
        dragged.current = asId(active.id)
        setSaid(null)
        setPressing(null)
        if ("touches" in activatorEvent && "vibrate" in navigator) {
          navigator.vibrate(8)
        }
      }}
      onDragEnd={settle}
      onDragCancel={() => setPressing(null)}
    >
      <SortableContext items={[...items]} strategy={verticalListSortingStrategy}>
        <ListContext value={{ items, step, pressing, press, dropped }}>{children}</ListContext>
      </SortableContext>
      <p className="sr-only" aria-live="polite">
        {said?.text}
      </p>
    </DndContext>
  )
}

type ItemProps = Omit<HTMLAttributes<HTMLDivElement>, "children" | "style" | "id"> & {
  readonly id: Id
  readonly inert?: boolean
  readonly children: (grip: Grip) => ReactNode
}

export function SortableItem({ id, children, ...rest }: ItemProps) {
  const list = useContext(ListContext)
  const { setNodeRef, setActivatorNodeRef, listeners, transform, transition, isDragging } = useSortable({
    id,
    disabled: { draggable: rest.inert === true, droppable: rest.inert === true },
    transition: stillMotion() ? null : { duration: slideMs, easing: "cubic-bezier(0.25, 1, 0.5, 1)" },
  })
  const sensed = (listeners ?? {}) as Partial<Pick<Grip, "onMouseDown" | "onTouchStart">>
  const grip: Grip = {
    ref: setActivatorNodeRef,
    onPointerDownCapture: () => list?.press(),
    onClickCapture: (event) => {
      if (event.detail > 0 && list?.dropped(id)) {
        event.preventDefault()
        event.stopPropagation()
      }
    },
    onMouseDown: (event) => sensed.onMouseDown?.(event),
    onTouchStart: (event) => sensed.onTouchStart?.(event),
    onKeyDown: (event) => {
      if (event.defaultPrevented || (event.target instanceof Element && event.target.closest('[aria-haspopup="menu"]'))) return
      if (!event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || (event.key !== "ArrowUp" && event.key !== "ArrowDown")) {
        return
      }
      list?.step(id, event.key === "ArrowUp" ? -1 : 1, event)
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
      data-pressing={list?.pressing === id ? "" : undefined}
    >
      {children(grip)}
    </div>
  )
}
