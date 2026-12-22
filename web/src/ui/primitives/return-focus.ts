const dialogs = "[role='dialog'], [role='alertdialog']"
const openers = new WeakMap<Element, { trigger: HTMLElement; parent: HTMLElement | null; root: HTMLElement }>()

export function dialogOf(element: Element | null): HTMLElement | null {
  return element instanceof HTMLElement ? element.closest<HTMLElement>(dialogs) : null
}

function rememberOpener(dialog: HTMLElement | null) {
  if (!dialog) return
  const active = document.activeElement
  if (!(active instanceof HTMLElement) || active === document.body || dialog.contains(active)) return
  const parent = dialogOf(active)
  const root = (parent && openers.get(parent)?.root) ?? active
  openers.set(dialog, { trigger: active, parent, root })
  active.blur()
}

export function dialogFocus(returnTarget?: () => HTMLElement | null) {
  return {
    ref: rememberOpener,
    onOpenAutoFocus: (event: Event) => {
      const first = event.target instanceof HTMLElement ? event.target.querySelector<HTMLElement>("[data-first-field]") : null
      if (first !== null) {
        event.preventDefault()
        first.focus()
      }
    },
    onCloseAutoFocus: (event: Event) => {
      const preferred = returnTarget?.()
      const saved = event.target instanceof Element ? openers.get(event.target) : undefined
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
