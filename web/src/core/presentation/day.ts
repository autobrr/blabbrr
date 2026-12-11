export function startOfDay(ts: number): number {
  const date = new Date(ts)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
}

export function sameDay(left: number, right: number): boolean {
  return startOfDay(left) === startOfDay(right)
}
