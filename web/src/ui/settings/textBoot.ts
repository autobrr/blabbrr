export function textStored(doc: Document, stored: string | null): void {
  let size: unknown
  try {
    size = stored === null ? null : JSON.parse(stored)
  } catch {
    return
  }
  if (size === "small" || size === "large" || size === "larger") {
    doc.documentElement.dataset.text = size
  }
}

export function textScript(stored: string): string {
  return `(${textStored.toString()})(document,${stored})`
}
