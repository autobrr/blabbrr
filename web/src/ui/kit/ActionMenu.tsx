import { Ellipsis, type LucideIcon } from "lucide-react"
import { useRef, type ComponentType, type ReactElement, type ReactNode } from "react"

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
}

export type Actions = ReadonlyArray<ReadonlyArray<Action>>

type ItemProps = { readonly variant: "default" | "destructive"; readonly onSelect: () => void; readonly children: ReactNode }

function useAfterClose() {
  const after = useRef<Action | null>(null)
  return {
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

function entries(actions: Actions, Item: ComponentType<ItemProps>, Separator: ComponentType, run: (action: Action) => void) {
  return actions
    .filter((group) => group.length > 0)
    .flatMap((group, index) => [
      ...(index > 0 ? [<Separator key={`gap ${index}`} />] : []),
      ...group.map((action) => (
        <Item key={action.label} variant={action.destructive === true ? "destructive" : "default"} onSelect={() => run(action)}>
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
  const after = useAfterClose()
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
    <ContextMenu>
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
      <ContextMenuContent onCloseAutoFocus={after.closed}>{entries(actions, ContextMenuItem, ContextMenuSeparator, after.run)}</ContextMenuContent>
    </ContextMenu>
  )
}

export function ActionMenuButton({ actions, label, className }: { readonly actions: Actions; readonly label: string; readonly className?: string }) {
  const after = useAfterClose()
  if (!hasAny(actions)) {
    return null
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger className={className} aria-label={label}>
        <Ellipsis aria-hidden />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" onCloseAutoFocus={after.closed}>
        {entries(actions, DropdownMenuItem, DropdownMenuSeparator, after.run)}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
