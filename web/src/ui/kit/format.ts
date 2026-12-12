import { calendar, dateFormats, type DateFormat } from "@/core/presentation"
export { placeName, sameDay } from "@/core/presentation"

const dates = new Map<DateFormat, Intl.DateTimeFormat>()
export const { clockTime, fullTime, dayLabel, filterDate, checkedDay } = calendar((style, ts) => {
  let formatter = dates.get(style)
  if (!formatter) {
    formatter = new Intl.DateTimeFormat(undefined, dateFormats[style])
    dates.set(style, formatter)
  }
  return formatter.format(ts)
})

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

const applePlatform = /Mac|iPhone|iPad/.test(navigator.platform)

export function keys(letter: string): string {
  return applePlatform ? `⌘${letter}` : `Ctrl ${letter}`
}
