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

const typedIn = "input:read-write, textarea:read-write, .secret-input [data-focused] iframe, [contenteditable]:not([contenteditable='false'])"

function revealField(field: Element, keyboardOpen: boolean) {
  const container = field.closest(".sheet-body, .gate, [data-slot='alert-dialog-content']")
  if (!container) return
  const bounds = container.getBoundingClientRect()
  const style = getComputedStyle(container)
  const top = bounds.top + (parseFloat(style.scrollPaddingTop) || 0)
  const bottom = bounds.bottom - (parseFloat(style.scrollPaddingBottom) || 0)
  const group = field.closest(".form-field")?.getBoundingClientRect()
  const input = group && group.height <= bottom - top ? group : field.getBoundingClientRect()
  const form = keyboardOpen ? field.closest("form") : null
  const end = form && container.contains(form) ? form.getBoundingClientRect().bottom : input.bottom
  const target = end - input.top <= bottom - top ? end : input.bottom
  if (input.top < top) container.scrollTop += Math.floor(input.top - top)
  else if (target > bottom) container.scrollTop += Math.ceil(target - bottom)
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
  const update = (event?: Event) => {
    const field = host.document.activeElement
    const editing = field?.matches(typedIn) === true
    const layoutHeight = page.clientHeight || host.innerHeight
    const height = standalone && !editing ? layoutHeight : Math.min(layoutHeight, Math.round(viewport.height * viewport.scale))
    const covered = layoutHeight - height
    style.setProperty(visibleHeightProperty, `${height}px`)
    style.setProperty(keyboardHeightProperty, `${covered}px`)
    const top = viewport.scale <= 1 ? Math.min(covered, Math.max(0, viewport.offsetTop)) : 0
    style.setProperty(visibleTopProperty, `${top}px`)
    if (viewport.scale <= 1 && editing && (height < shown || (covered > 0 && event?.type === "focusin"))) {
      revealField(field, covered > 0)
    }
    shown = height
  }
  update()
  const controller = new AbortController()
  const { signal } = controller
  host.addEventListener("pageshow", update, { signal })
  host.addEventListener("resize", update, { signal })
  host.addEventListener("focusin", update, { signal })
  if (standalone) {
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
