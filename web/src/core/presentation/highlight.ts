export type Segment = { readonly text: string; readonly hit: boolean }

const wordChar = "[\\p{L}\\p{N}_]"
const startsWithWord = new RegExp(`^${wordChar}`, "u")
const endsWithWord = new RegExp(`${wordChar}$`, "u")

function wholeWords(words: string): RegExp {
  const escaped = words.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&")
  const before = startsWithWord.test(words) ? `(?<!${wordChar})` : ""
  const after = endsWithWord.test(words) ? `(?!${wordChar})` : ""
  return new RegExp(`${before}${escaped}${after}`, "giu")
}

export function highlight(text: string, terms: readonly string[], words: readonly string[]): Segment[] {
  const needles = terms.map((term) => term.toLowerCase()).filter((term) => term !== "")
  const phrases = words.filter((phrase) => phrase !== "")
  if ((needles.length === 0 && phrases.length === 0) || text === "") {
    return text === "" ? [] : [{ text, hit: false }]
  }
  const folded = text.toLowerCase()
  const marked = new Array<boolean>(text.length).fill(false)
  for (const needle of needles) {
    let from = folded.indexOf(needle)
    while (from !== -1) {
      marked.fill(true, from, from + needle.length)
      from = folded.indexOf(needle, from + needle.length)
    }
  }
  for (const phrase of phrases) {
    for (const found of text.matchAll(wholeWords(phrase))) {
      marked.fill(true, found.index, found.index + found[0].length)
    }
  }
  const segments: Segment[] = []
  let start = 0
  for (let index = 1; index <= text.length; index++) {
    if (index === text.length || marked[index] !== marked[start]) {
      segments.push({ text: text.slice(start, index), hit: marked[start] === true })
      start = index
    }
  }
  return segments
}
