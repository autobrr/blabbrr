import type { ReactNode } from "react"

import { cn, Dialog, DialogContent, DialogTitle, Drawer, DrawerContent, DrawerTitle, useReturnFocus } from "../primitives"
import { useMediaQuery } from "./hooks"

type Props = {
  readonly open: boolean
  readonly onClose: () => void
  readonly name: string
  readonly title: string
  readonly phone?: "screen" | "drawer"
  readonly className?: string
  readonly children: ReactNode
}

const frame =
  "top-(--panel-gap) flex max-h-[min(46rem,calc(100dvh-2*var(--panel-gap)))] w-[min(44rem,calc(100vw-2rem))] max-w-none translate-y-0 flex-col gap-0 overflow-hidden p-0 sm:max-w-none max-sm:top-0 max-sm:h-[var(--visible-height,100dvh)] max-sm:max-h-none max-sm:w-screen max-sm:rounded-none max-sm:border-0"

export function Panel({ open, onClose, name, title, phone = "screen", className, children }: Props) {
  const small = !useMediaQuery("(min-width: 40rem)")
  const focus = useReturnFocus()
  if (small && phone === "drawer") {
    return (
      <Drawer open={open} onOpenChange={(next) => !next && onClose()} repositionInputs={false}>
        <DrawerContent {...focus} data-panel={name} aria-describedby={undefined} className="top-[calc(env(safe-area-inset-top)_+_0.75rem)] bottom-auto h-[calc(var(--visible-height,100dvh)_-_env(safe-area-inset-top)_-_0.75rem)] max-h-none">
          <DrawerTitle className="sr-only">{title}</DrawerTitle>
          {children}
        </DrawerContent>
      </Drawer>
    )
  }
  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent {...focus} data-panel={name} showCloseButton={false} aria-describedby={undefined} className={cn(frame, className)}>
        <DialogTitle className="sr-only">{title}</DialogTitle>
        {children}
      </DialogContent>
    </Dialog>
  )
}
