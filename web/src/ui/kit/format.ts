import type { Buffer, NetworkStatus } from "@/protocol"

const clock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
const day = new Intl.DateTimeFormat(undefined, { weekday: "long", day: "numeric", month: "long" })
const dayWithYear = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "long", year: "numeric" })
const shortDay = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" })
const full = new Intl.DateTimeFormat(undefined, { dateStyle: "full", timeStyle: "medium" })

const dayMs = 86_400_000

function startOfDay(ts: number): number {
  const date = new Date(ts)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
}

export function clockTime(ts: number): string {
  return clock.format(ts)
}

export function fullTime(ts: number): string {
  return full.format(ts)
}

export function sameDay(left: number, right: number): boolean {
  return startOfDay(left) === startOfDay(right)
}

export function dayLabel(ts: number, now: number): string {
  const age = Math.round((startOfDay(now) - startOfDay(ts)) / dayMs)
  if (age === 0) {
    return "Today"
  }
  if (age === 1) {
    return "Yesterday"
  }
  return new Date(ts).getFullYear() === new Date(now).getFullYear() ? day.format(ts) : dayWithYear.format(ts)
}

export function resultTime(ts: number, now: number): string {
  if (sameDay(ts, now)) {
    return clock.format(ts)
  }
  const date = new Date(ts).getFullYear() === new Date(now).getFullYear() ? shortDay.format(ts) : dayWithYear.format(ts)
  return `${date}, ${clock.format(ts)}`
}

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

export function placeName(buffer: Pick<Buffer, "kind" | "name" | "network">, networks: ReadonlyArray<Pick<NetworkStatus, "id" | "name">>): string {
  return buffer.kind === "server" ? (networks.find((network) => network.id === buffer.network)?.name ?? "Server") : buffer.name
}
