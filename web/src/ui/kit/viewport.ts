type Viewport = Pick<VisualViewport, "height" | "scale" | "offsetTop" | "addEventListener" | "removeEventListener">

type Focused = Pick<Element, "matches" | "scrollIntoView">

type Host = {
  readonly visualViewport: Viewport | null | undefined
  readonly innerHeight: number
  readonly scrollTo: (x: number, y: number) => void
  readonly document: {
    readonly activeElement: Focused | null
    readonly documentElement: { readonly clientHeight: number; readonly style: Pick<CSSStyleDeclaration, "setProperty" | "removeProperty"> }
  }
}

export const visibleHeightProperty = "--visible-height"
export const keyboardHeightProperty = "--keyboard-height"

const typedIn = "input, textarea, [contenteditable]:not([contenteditable='false'])"

export function followVisibleHeight(host: Host): () => void {
  const viewport = host.visualViewport
  if (viewport === null || viewport === undefined) {
    return () => {}
  }
  const page = host.document.documentElement
  const style = page.style
  let shown = 0
  const update = () => {
    const height = Math.round(viewport.height * viewport.scale)
    style.setProperty(visibleHeightProperty, `${height}px`)
    style.setProperty(keyboardHeightProperty, `${Math.max(0, Math.round(page.clientHeight || host.innerHeight) - height)}px`)
    if (viewport.scale <= 1 && viewport.offsetTop > 0) {
      host.scrollTo(0, 0)
    }
    const field = host.document.activeElement
    if (height < shown && field?.matches(typedIn) === true) {
      field.scrollIntoView({ block: "nearest" })
    }
    shown = height
  }
  update()
  viewport.addEventListener("resize", update)
  viewport.addEventListener("scroll", update)
  return () => {
    viewport.removeEventListener("resize", update)
    viewport.removeEventListener("scroll", update)
    style.removeProperty(visibleHeightProperty)
    style.removeProperty(keyboardHeightProperty)
  }
}
