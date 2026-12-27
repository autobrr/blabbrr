import { Ellipsis, type LucideIcon } from "lucide-react"
import { useLayoutEffect, useRef, useState, type ComponentProps, type ComponentType, type ReactElement, type ReactNode } from "react"

import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "../primitives"

export type Action = {
  readonly label: string
  readonly icon: LucideIcon
  readonly run: () => void
  readonly opensDialog?: boolean
  readonly takesFocus?: boolean
  readonly destructive?: boolean
  readonly checked?: boolean | undefined
}

export type Actions = ReadonlyArray<ReadonlyArray<Action>>

type ItemProps = { readonly variant: "default" | "destructive"; readonly checked: boolean | undefined; readonly onSelect: () => void; readonly children: ReactNode }

const openMenus = new Set<() => void>()

export function dismissActionMenus() {
  for (const dismiss of openMenus) dismiss()
}

function useActionMenu(initiallyOpen = false) {
  const [open, setOpen] = useState(initiallyOpen)
  const after = useRef<Action | null>(null)
  useLayoutEffect(() => {
    if (!open) return
    const dismiss = () => {
      after.current = null
      setOpen(false)
    }
    openMenus.add(dismiss)
    return () => { openMenus.delete(dismiss) }
  }, [open])
  return {
    open, setOpen,
    run: (action: Action) => {
      if (action.opensDialog === true || action.takesFocus === true) {
        after.current = action
      } else {
        action.run()
      }
    },
    closed: (event: Event) => {
      const next = after.current
      after.current = null
      if (next?.takesFocus === true) event.preventDefault()
      next?.run()
    },
  }
}

function Entries({ actions, Item, Separator, run }: {
  actions: Actions
  Item: ComponentType<ItemProps>
  Separator: ComponentType
  run: (action: Action) => void
}) {
  return actions
    .filter((group) => group.length > 0)
    .flatMap((group, index) => [
      ...(index > 0 ? [<Separator key={`gap ${index}`} />] : []),
      ...group.map((action) => (
        <Item key={action.label} variant={action.destructive === true ? "destructive" : "default"} checked={action.checked} onSelect={() => run(action)}>
          <action.icon aria-hidden />
          {action.label}
        </Item>
      )),
    ])
}

const hasAny = (actions: Actions) => actions.some((group) => group.length > 0)

type ActionMenuProps = {
  readonly actions: Actions
  readonly holdOpens?: boolean
  readonly children: ReactElement
}

export function ActionMenu({ actions, holdOpens = true, children }: ActionMenuProps) {
  const menu = useActionMenu()
  const touched = useRef(false)
  if (!hasAny(actions)) {
    return children
  }
  const skipTouch = (event: { preventDefault(): void }) => {
    if (touched.current) {
      event.preventDefault()
    }
  }
  return (
    <ContextMenu open={menu.open} onOpenChange={menu.setOpen}>
      <ContextMenuTrigger
        asChild
        onKeyDown={(event) => {
          if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey) return
          if (event.key !== "ContextMenu" && !(event.shiftKey && event.key === "F10")) return
          if (!(event.target instanceof HTMLElement) || !event.currentTarget.contains(event.target)) return
          event.preventDefault()
          if (event.repeat) return
          touched.current = false
          const { left, bottom } = event.target.getBoundingClientRect()
          event.currentTarget.dispatchEvent(new MouseEvent("contextmenu", {
            bubbles: true, cancelable: true, button: 2, clientX: left, clientY: bottom,
          }))
        }}
        onPointerDown={
          holdOpens
            ? undefined
            : (event) => {
                touched.current = event.pointerType !== "mouse"
                skipTouch(event)
              }
        }
        onContextMenu={holdOpens ? undefined : skipTouch}
      >
        {children}
      </ContextMenuTrigger>
      <ContextMenuContent onCloseAutoFocus={menu.closed}>
        <Entries actions={actions} Item={ContextMenuItem} Separator={ContextMenuSeparator} run={menu.run} />
      </ContextMenuContent>
    </ContextMenu>
  )
}

type AreaProps = {
  readonly actionsFor: (target: Element) => Actions
  readonly className: string
  readonly children: ReactNode
}

export function ActionMenuArea({ actionsFor, className, children }: AreaProps) {
  const menu = useActionMenu()
  const pending = useRef<Actions>([])
  const [actions, setActions] = useState<Actions>([])
  const prepare = (target: EventTarget) => {
    if (!(target instanceof Element)) return false
    const next = actionsFor(target)
    if (!hasAny(next)) return false
    pending.current = next
    return true
  }
  const change = (open: boolean) => {
    if (open) setActions(pending.current)
    menu.setOpen(open)
  }
  return (
    <ContextMenu open={menu.open} onOpenChange={change}>
      <ContextMenuTrigger asChild>
        <AreaTrigger prepare={prepare} className={className}>{children}</AreaTrigger>
      </ContextMenuTrigger>
      <ContextMenuContent onCloseAutoFocus={menu.closed}>
        <Entries actions={actions} Item={ContextMenuItem} Separator={ContextMenuSeparator} run={menu.run} />
      </ContextMenuContent>
    </ContextMenu>
  )
}

function AreaTrigger({ prepare, className, children, ref, onPointerDown, onPointerUp, onPointerMove, onPointerCancel, onContextMenu }:
  ComponentProps<"div"> & { readonly prepare: (target: EventTarget) => boolean }) {
  return (
    <div
      ref={ref}
      className={className}
      onContextMenu={(event) => {
        if (!event.defaultPrevented && prepare(event.target)) onContextMenu?.(event)
      }}
      onPointerDown={(event) => {
        if (event.pointerType !== "mouse" && prepare(event.target)) onPointerDown?.(event)
      }}
      onPointerMove={onPointerMove}
      onPointerCancel={onPointerCancel}
      onPointerUp={onPointerUp}
    >
      {children}
    </div>
  )
}

type ButtonProps = {
  readonly actions: Actions
  readonly label: string
  readonly className?: string
  readonly initiallyOpen?: boolean
  readonly waitForTap?: boolean
  readonly align?: "start" | "end"
  readonly edgeGap?: number
}

export function ActionMenuButton({ actions, label, className, initiallyOpen, waitForTap = false, align = "end", edgeGap = 0 }: ButtonProps) {
  const menu = useActionMenu(initiallyOpen)
  const tapping = useRef(false)
  if (!hasAny(actions)) return null
  return (
    <DropdownMenu open={menu.open} onOpenChange={menu.setOpen}>
      <DropdownMenuTrigger
        className={className}
        aria-label={label}
        onPointerDown={event => {
          tapping.current = waitForTap && event.pointerType === "touch"
          if (tapping.current) event.preventDefault()
        }}
        onPointerCancel={() => { tapping.current = false }}
        onClick={event => {
          if (tapping.current && event.detail) menu.setOpen(true)
          tapping.current = false
        }}
      >
        <Ellipsis aria-hidden />
      </DropdownMenuTrigger>
      <DropdownMenuContent align={align} collisionPadding={edgeGap} onCloseAutoFocus={menu.closed}>
        <Entries actions={actions} Item={DropdownMenuItem} Separator={DropdownMenuSeparator} run={menu.run} />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
