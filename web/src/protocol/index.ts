export * from "./wire"

const equivalents: Readonly<Record<string, string>> = { "[": "{", "]": "}", "\\": "|", "~": "^", "İ": "i", "Σ": "σ" }

export function folded(text: string): string {
  return text.replace(/[[\]\\~İΣ]/g, (char) => equivalents[char] ?? char).toLowerCase()
}
