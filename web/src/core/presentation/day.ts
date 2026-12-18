export function startOfDay(ts: number): number {
  const date = new Date(ts)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
}

export function dayBounds(ts: number): readonly [number, number] {
  const date = new Date(ts)
  date.setHours(0, 0, 0, 0)
  const start = date.getTime()
  date.setDate(date.getDate() + 1)
  date.setHours(0, 0, 0, 0)
  return [start, date.getTime()]
}

export function sameDay(left: number, right: number): boolean {
  return startOfDay(left) === startOfDay(right)
}

export function relativeDay(ts: number, now: number): string | null {
  const age = Math.round((startOfDay(now) - startOfDay(ts)) / 86_400_000)
  if (age === 0) return "Today"
  if (age === 1) return "Yesterday"
  return null
}

export const dateFormats = {
  clock: { hour: "2-digit", minute: "2-digit", hourCycle: "h23" },
  full: { dateStyle: "full", timeStyle: "medium" },
  weekday: { weekday: "long", day: "numeric", month: "long" },
  year: { day: "numeric", month: "long", year: "numeric" },
  checked: { day: "numeric", month: "short", year: "numeric" },
  filter: { year: "numeric", month: "numeric", day: "numeric" },
} satisfies Record<string, Intl.DateTimeFormatOptions>

export type DateFormat = keyof typeof dateFormats

export function calendar(format: (style: DateFormat, ts: number) => string) {
  return {
    clockTime: (ts: number) => format("clock", ts),
    fullTime: (ts: number) => format("full", ts),
    filterDate: (ts: number) => format("filter", ts),
    dayLabel: (ts: number, now: number) => {
      const relative = relativeDay(ts, now)
      if (relative !== null) return relative
      return format(new Date(ts).getFullYear() === new Date(now).getFullYear() ? "weekday" : "year", ts)
    },
    checkedDay: (day: string) => {
      const noon = new Date(`${day}T12:00:00`).getTime()
      return Number.isNaN(noon) ? day : format("checked", noon)
    },
  }
}
