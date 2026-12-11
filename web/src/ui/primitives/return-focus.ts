import { useRef } from "react"

export type FocusReturn = { readonly onOpenAutoFocus: (event: Event) => void; readonly onCloseAutoFocus: (event: Event) => void }

const dialogs = "[role='dialog'], [role='alertdialog']"
const openers = new WeakMap<Element, HTMLElement>()

function dialogOf(element: Element | null): Element | null {
  return element instanceof HTMLElement ? element.closest(dialogs) : null
}

export function useReturnFocus(): FocusReturn {
  const opener = useRef<HTMLElement | null>(null)
  return {
    onOpenAutoFocus: (event) => {
      const active = document.activeElement
      const from = dialogOf(active)
      const inherited = from === null ? undefined : openers.get(from)
      const found = inherited ?? (active instanceof HTMLElement && active !== document.body ? active : null)
      opener.current = found
      if (found !== null && event.target instanceof Element) {
        openers.set(event.target, found)
      }
    },
    onCloseAutoFocus: (event) => {
      const target = opener.current
      opener.current = null
      const holder = dialogOf(document.activeElement)
      if (holder !== null && holder !== event.target && holder.isConnected) {
        event.preventDefault()
        return
      }
      if (target?.isConnected === true) {
        event.preventDefault()
        target.focus({ preventScroll: true })
      }
    },
  }
}
