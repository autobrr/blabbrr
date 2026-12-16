export * from "./wire"

const equivalents: Readonly<Record<string, string>> = { "[": "{", "]": "}", "\\": "|", "~": "^" }

export function folded(text: string): string {
  return text.toLowerCase().replace(/[[\]\\~]/g, (char) => equivalents[char] ?? char)
}
