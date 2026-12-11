export const textKey = "snug.text"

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

export function textScript(key: string): string {
  const stored = `(function(){try{return localStorage.getItem(${JSON.stringify(key)})}catch(error){return null}})()`
  return `(${textStored.toString()})(document,${stored})`
}
