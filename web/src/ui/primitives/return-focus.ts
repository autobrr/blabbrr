import { useRef } from "react"

export type FocusReturn = { readonly onOpenAutoFocus: (event: Event) => void; readonly onCloseAutoFocus: (event: Event) => void }

const dialogs = "[role='dialog'], [role='alertdialog']"
const openers = new WeakMap<Element, HTMLElement>()

function dialogOf(element: Element | null): HTMLElement | null {
  return element instanceof HTMLElement ? element.closest<HTMLElement>(dialogs) : null
}

export function useReturnFocus(returnTarget?: () => HTMLElement | null): FocusReturn {
  const opener = useRef<{ trigger: HTMLElement; parent: HTMLElement | null; root: HTMLElement } | null>(null)
  return {
    onOpenAutoFocus: (event) => {
      const active = document.activeElement
      if (!(active instanceof HTMLElement) || active === document.body) return
      const parent = dialogOf(active)
      const root = (parent && openers.get(parent)) ?? active
      opener.current = { trigger: active, parent, root }
      if (event.target instanceof Element) openers.set(event.target, root)
    },
    onCloseAutoFocus: (event) => {
      const preferred = returnTarget?.()
      const saved = opener.current
      opener.current = null
      const holder = dialogOf(document.activeElement)
      if (holder !== null && holder !== event.target && holder.isConnected) {
        event.preventDefault()
        return
      }
      if (preferred?.isConnected) {
        event.preventDefault()
        preferred.focus({ preventScroll: true })
        return
      }
      if (!saved) return
      const { trigger, parent, root } = saved
      let target = root
      if (parent?.isConnected && parent.dataset.state !== "closed") {
        target = parent.contains(trigger) ? trigger : parent
      }
      if (target.isConnected) {
        event.preventDefault()
        target.focus({ preventScroll: true })
      }
    },
  }
}
