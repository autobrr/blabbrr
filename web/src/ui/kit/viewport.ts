type Viewport = Pick<VisualViewport, "height" | "scale" | "offsetTop" | "addEventListener" | "removeEventListener">

type Host = Pick<EventTarget, "addEventListener" | "removeEventListener"> & {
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

const typedIn = "input, textarea, [contenteditable]:not([contenteditable='false'])"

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
  let shown = 0
  const update = () => {
    const layoutHeight = page.clientHeight || host.innerHeight
    const height = Math.min(layoutHeight, Math.round(viewport.height * viewport.scale))
    const covered = layoutHeight - height
    style.setProperty(visibleHeightProperty, `${height}px`)
    style.setProperty(keyboardHeightProperty, `${covered}px`)
    const top = viewport.scale <= 1 ? Math.min(covered, Math.max(0, viewport.offsetTop)) : 0
    style.setProperty(visibleTopProperty, `${top}px`)
    const field = host.document.activeElement
    if (height < shown && viewport.scale <= 1 && field?.matches(typedIn) === true) {
      revealField(field)
    }
    shown = height
  }
  update()
  host.addEventListener("pageshow", update)
  host.addEventListener("resize", update)
  viewport.addEventListener("resize", update)
  viewport.addEventListener("scroll", update)
  return () => {
    host.removeEventListener("pageshow", update)
    host.removeEventListener("resize", update)
    viewport.removeEventListener("resize", update)
    viewport.removeEventListener("scroll", update)
    style.removeProperty(visibleTopProperty)
    style.removeProperty(visibleHeightProperty)
    style.removeProperty(keyboardHeightProperty)
  }
}
