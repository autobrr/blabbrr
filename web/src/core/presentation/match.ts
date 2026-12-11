const exact = 1
const leading = 0.8
const everyWord = 0.7
const inside = 0.5

function fold(text: string): string {
  return text.normalize("NFKD").replace(/\p{M}/gu, "").toLowerCase()
}

function wordsOf(text: string): string[] {
  return fold(text.replace(/(\p{Ll})(\p{Lu})/gu, "$1 $2"))
    .split(/[^\p{L}\p{N}]+/u)
    .filter((word) => word !== "")
}

function compact(text: string): string {
  return fold(text).replace(/[^\p{L}\p{N}]+/gu, "")
}

export function matchScore(value: string, search: string, keywords: readonly string[] = []): number {
  const wanted = compact(search)
  if (wanted === "") {
    return exact
  }
  const fields = [value, ...keywords]
  let best = 0
  for (const field of fields.map(compact)) {
    if (field === wanted) {
      return exact
    }
    best = Math.max(best, field.startsWith(wanted) ? leading : field.includes(wanted) ? inside : 0)
  }
  const words = fields.flatMap(wordsOf)
  if (wordsOf(search).every((part) => words.some((word) => word.startsWith(part)))) {
    best = Math.max(best, everyWord)
  }
  return best
}

export function trackerChoices<T extends { id: string; name: string; network: string }>(trackers: readonly T[], open: boolean, query: string) {
  if (!open) return []
  return trackers.map((tracker, index) => ({ tracker, index, score: matchScore(tracker.id, query, [tracker.name, tracker.network]) }))
    .filter(({ score }) => score > 0)
    .sort((a, b) => b.score - a.score)
}
