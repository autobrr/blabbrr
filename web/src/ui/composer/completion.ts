export type Completion = {
  readonly text: string
  readonly caret: number
  readonly stem: string
  readonly start: number
  readonly rest: string
  readonly index: number
}

export function completeNick(text: string, caret: number, candidates: readonly string[], previous: Completion | null): Completion | null {
  const cycling = previous !== null && previous.text === text && previous.caret === caret
  const start = cycling ? previous.start : wordStart(text, caret)
  const stem = cycling ? previous.stem : text.slice(start, caret)
  const rest = cycling ? previous.rest : text.slice(caret)
  if (stem === "") {
    return null
  }
  const wanted = stem.toLowerCase()
  const seen = new Set<string>()
  const matches = candidates.filter((candidate) => {
    const folded = candidate.toLowerCase()
    if (!folded.startsWith(wanted) || seen.has(folded)) {
      return false
    }
    seen.add(folded)
    return true
  })
  if (matches.length === 0) {
    return null
  }
  const index = cycling ? (previous.index + 1) % matches.length : 0
  const pick = matches[index]
  if (pick === undefined) {
    return null
  }
  const completed = `${text.slice(0, start)}${pick}${start === 0 ? ": " : " "}`
  return { text: completed + rest, caret: completed.length, stem, start, rest, index }
}

function wordStart(text: string, caret: number): number {
  let start = caret
  while (start > 0 && !/\s/.test(text[start - 1] ?? " ")) {
    start--
  }
  return start
}
