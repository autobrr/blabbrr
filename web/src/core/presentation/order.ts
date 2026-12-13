export function moved<Id>(items: readonly Id[], from: number, to: number): Id[] {
  const next = [...items]
  const [item] = next.splice(from, 1)
  if (item === undefined || to < 0 || to > next.length) {
    return [...items]
  }
  next.splice(to, 0, item)
  return next
}

export function stepped<Id>(items: readonly Id[], id: Id, by: number): Id[] | null {
  const from = items.indexOf(id)
  const to = from + by
  if (from < 0 || by === 0 || to < 0 || to >= items.length) {
    return null
  }
  return moved(items, from, to)
}
