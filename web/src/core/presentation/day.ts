export function startOfDay(ts: number): number {
  const date = new Date(ts)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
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
