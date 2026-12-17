type Viewport = Pick<VisualViewport, "height" | "scale" | "offsetTop" | "addEventListener">

type Host = Pick<EventTarget, "addEventListener"> & {
  matchMedia(query: string): Pick<MediaQueryList, "matches">
  readonly visualViewport: Viewport | null | undefined
  readonly innerHeight: number
  readonly document: {
    readonly activeElement: Element | null
    readonly documentElement: { readonly clientHeight: number }
    readonly body: { readonly style: Pick<CSSStyleDeclaration, "setProperty" | "removeProperty"> }
  }
}

const visibleTopProperty = "--visible-top"
export const visibleHeightProperty = "--visible-height"
export const keyboardHeightProperty = "--keyboard-height"

const typedIn = "input:read-write, textarea:read-write, [contenteditable]:not([contenteditable='false'])"

function revealField(field: Element) {
  const container = field.closest(".sheet-body, .gate, [data-slot='alert-dialog-content']")
  if (!container) return
  const bounds = container.getBoundingClientRect()
  const input = field.getBoundingClientRect()
  if (input.top < bounds.top) container.scrollTop += Math.floor(input.top - bounds.top)
  else if (input.bottom > bounds.bottom) container.scrollTop += Math.ceil(input.bottom - bounds.bottom)
}

export function followVisibleHeight(host: Host): () => void {
  const viewport = host.visualViewport
  if (viewport === null || viewport === undefined) {
    return () => {}
  }
  const page = host.document.documentElement
  const style = host.document.body.style
  const standalone = host.matchMedia("(display-mode: standalone)").matches
  let shown = 0
  const update = () => {
    const field = host.document.activeElement
    const editing = field?.matches(typedIn) === true
    const layoutHeight = page.clientHeight || host.innerHeight
    const height = standalone && !editing ? layoutHeight : Math.min(layoutHeight, Math.round(viewport.height * viewport.scale))
    const covered = layoutHeight - height
    style.setProperty(visibleHeightProperty, `${height}px`)
    style.setProperty(keyboardHeightProperty, `${covered}px`)
    const top = viewport.scale <= 1 ? Math.min(covered, Math.max(0, viewport.offsetTop)) : 0
    style.setProperty(visibleTopProperty, `${top}px`)
    if (height < shown && viewport.scale <= 1 && editing) {
      revealField(field)
    }
    shown = height
  }
  update()
  const controller = new AbortController()
  const { signal } = controller
  host.addEventListener("pageshow", update, { signal })
  host.addEventListener("resize", update, { signal })
  if (standalone) {
    host.addEventListener("focusin", update, { signal })
    host.addEventListener("focusout", update, { signal })
    host.addEventListener("visibilitychange", update, { capture: true, signal })
  }
  viewport.addEventListener("resize", update, { signal })
  viewport.addEventListener("scroll", update, { signal })
  return () => {
    controller.abort()
    style.removeProperty(visibleTopProperty)
    style.removeProperty(visibleHeightProperty)
    style.removeProperty(keyboardHeightProperty)
  }
}
