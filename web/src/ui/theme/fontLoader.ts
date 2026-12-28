const loadTimeoutMs = 8000

const unquoted = (name: string) => name.trim().replaceAll(/^["']|["']$/g, "")

function reviveFailed(doc: Document, family: string) {
  if (![...doc.fonts].some((face) => face.status === "error" && unquoted(face.family) === family)) return
  for (const sheet of doc.styleSheets) {
    for (const [index, rule] of [...sheet.cssRules].entries()) {
      if (!(rule instanceof CSSFontFaceRule) || unquoted(rule.style.getPropertyValue("font-family")) !== family) continue
      const source = rule.cssText
      sheet.deleteRule(index)
      sheet.insertRule(source, index)
    }
  }
}

export function fontLoader(doc: Document) {
  return async (families: string): Promise<boolean> => {
    const family = unquoted(families.split(",")[0] ?? "")
    let timer: ReturnType<typeof setTimeout> | undefined
    const late = new Promise<false>((resolve) => { timer = setTimeout(() => resolve(false), loadTimeoutMs) })
    try {
      reviveFailed(doc, family)
      return await Promise.race([doc.fonts.load(`1rem "${family}"`).then((faces) => faces.length > 0), late])
    } catch {
      return false
    } finally {
      clearTimeout(timer)
    }
  }
}
