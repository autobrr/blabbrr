export const resumePrefix = "blabbrr.appearance:resume:"

export function savedScript(field: string): string {
  return `(function(){try{var site=document.baseURI.split(/[?#]/)[0].replace(/[^/]*$/,"");return JSON.stringify(JSON.parse(localStorage.getItem(${JSON.stringify(resumePrefix)}+site)).${field})||null}catch(error){return null}})()`
}

export function applyScheme(doc: Document, scheme: "light" | "dark" | "light dark"): void {
  doc.documentElement.dataset.scheme = scheme
  doc.querySelector('meta[name="color-scheme"]')?.setAttribute("content", scheme)
}

export function paintStored(doc: Document, stored: string | null, apply = applyScheme): void {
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
    apply(doc, fields.scheme)
  }
}

export function bootScript(): string {
  return `(${paintStored.toString()})(document,${savedScript("paint")},${applyScheme.toString()})`
}
