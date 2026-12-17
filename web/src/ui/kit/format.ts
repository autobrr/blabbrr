export function nickHue(nick: string): number {
  let hash = 0
  for (const char of nick.toLowerCase()) {
    hash = (hash * 31 + (char.codePointAt(0) ?? 0)) >>> 0
  }
  return 20 + (hash % 12) * 28
}

export function plural(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`
}

export const applePlatform = /Mac|iPhone|iPad/.test(navigator.platform)

export function keys(letter: string): string {
  return applePlatform ? `⌘${letter}` : `Ctrl ${letter}`
}
