export const paintKey = "snug.paint"

export type Paint = {
  readonly theme: string
  readonly sheet: boolean
  readonly variation: string | null
  readonly scheme: "light dark" | "light" | "dark"
}

export function paintStored(doc: Document, stored: string | null): void {
  if (stored === null) {
    return
  }
  let paint: unknown
  try {
    paint = JSON.parse(stored)
  } catch {
    return
  }
  if (typeof paint !== "object" || paint === null) {
    return
  }
  const fields = paint as Record<string, unknown>
  const name = /^[a-z0-9][a-z0-9-]*$/
  const root = doc.documentElement
  if (typeof fields.theme === "string" && name.test(fields.theme)) {
    root.dataset.theme = fields.theme
    if (fields.sheet === true) {
      const link = doc.createElement("link")
      link.rel = "stylesheet"
      link.href = "themes/" + fields.theme + ".css"
      link.dataset.themeSheet = fields.theme
      link.setAttribute("blocking", "render")
      doc.head.append(link)
    }
  }
  if (typeof fields.variation === "string" && name.test(fields.variation)) {
    root.dataset.variation = fields.variation
  }
  if (fields.scheme === "light" || fields.scheme === "dark") {
    doc.querySelector('meta[name="color-scheme"]')?.setAttribute("content", fields.scheme)
  }
}

export function bootScript(): string {
  const stored = `(function(){try{return localStorage.getItem(${JSON.stringify(paintKey)})}catch(error){return null}})()`
  return `(${paintStored.toString()})(document,${stored})`
}
