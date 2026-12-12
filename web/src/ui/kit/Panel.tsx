import type { ReactNode } from "react"

import { layout, panels } from "@/core/presentation"

import { Dialog, DialogContent, DialogTitle, Drawer, DrawerContent, DrawerTitle, useReturnFocus } from "../primitives"
import { useMediaQuery } from "./hooks"

type Props = {
  readonly open: boolean
  readonly onClose: () => void
  readonly name: keyof typeof panels
  readonly title: string
  readonly children: ReactNode
}

const frame =
  "top-(--panel-gap) flex max-h-[min(46rem,calc(100dvh-2*var(--panel-gap)))] max-w-none translate-y-0 flex-col gap-0 overflow-hidden p-0 sm:max-w-none max-sm:top-[var(--visible-top,0px)] max-sm:h-[var(--visible-height,100dvh)] max-sm:max-h-none max-sm:w-screen max-sm:rounded-none max-sm:border-0"

export function Panel({ open, onClose, name, title, children }: Props) {
  const small = !useMediaQuery("(min-width: " + String(layout.split) + "rem)")
  const { width, height, drawer } = panels[name]
  const style = small ? undefined : {
    width: `min(${String(width)}rem, calc(100vw - 2rem))`,
    height: height === null ? undefined : `min(${String(height)}rem, calc(100dvh - 2 * var(--panel-gap)))`,
  }
  const focus = useReturnFocus()
  if (small && drawer) {
    return (
      <Drawer open={open} onOpenChange={(next) => !next && onClose()} repositionInputs={false}>
        <DrawerContent
          onCloseAutoFocus={focus.onCloseAutoFocus}
          onOpenAutoFocus={(event) => {
            focus.onOpenAutoFocus(event)
            if (event.target instanceof HTMLElement) event.target.focus({ preventScroll: true })
          }}
          data-panel={name}
          aria-describedby={undefined}
          className="top-[calc(var(--visible-top,0px)_+_env(safe-area-inset-top)_+_0.75rem)] bottom-auto h-[calc(var(--visible-height,100dvh)_-_env(safe-area-inset-top)_-_0.75rem)] max-h-none"
        >
          <DrawerTitle className="sr-only">{title}</DrawerTitle>
          {children}
        </DrawerContent>
      </Drawer>
    )
  }
  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent {...focus} data-panel={name} showCloseButton={false} aria-describedby={undefined} className={frame} style={style}>
        <DialogTitle className="sr-only">{title}</DialogTitle>
        {children}
      </DialogContent>
    </Dialog>
  )
}
