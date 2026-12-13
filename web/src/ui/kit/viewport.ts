type Viewport = Pick<VisualViewport, "height" | "scale" | "offsetTop" | "addEventListener" | "removeEventListener">

type Host = {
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
    const height = Math.round(viewport.height * viewport.scale)
    const covered = Math.max(0, Math.round(page.clientHeight || host.innerHeight) - height)
    style.setProperty(visibleHeightProperty, `${height}px`)
    style.setProperty(keyboardHeightProperty, `${covered}px`)
    const top = viewport.scale <= 1 ? Math.max(0, viewport.offsetTop) : 0
    style.setProperty(visibleTopProperty, `${top}px`)
    const field = host.document.activeElement
    if (height < shown && viewport.scale <= 1 && field?.matches(typedIn) === true) {
      revealField(field)
    }
    shown = height
  }
  update()
  viewport.addEventListener("resize", update)
  viewport.addEventListener("scroll", update)
  return () => {
    viewport.removeEventListener("resize", update)
    viewport.removeEventListener("scroll", update)
    style.removeProperty(visibleTopProperty)
    style.removeProperty(visibleHeightProperty)
    style.removeProperty(keyboardHeightProperty)
  }
}
