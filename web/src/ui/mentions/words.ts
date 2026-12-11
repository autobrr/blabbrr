export const minLength = 2
export const maxLength = 64
export const maxWords = 50

export type Added = {
  readonly words: readonly string[]
  readonly added: readonly string[]
  readonly already: readonly string[]
  readonly problem: string | null
}

const separators = /[,;\n]+/

export function runes(text: string): number {
  return text.match(/./gsu)?.length ?? 0
}

export function cleaned(text: string): string {
  return text.trim().split(/\s+/).join(" ")
}

export function sameWord(a: string, b: string): boolean {
  return a.toLowerCase() === b.toLowerCase()
}

export function typedWords(text: string): string[] {
  return text.split(separators).map(cleaned).filter((word) => word !== "")
}

export function addTyped(list: readonly string[], text: string): Added {
  const words = [...list]
  const added: string[] = []
  const already: string[] = []
  for (const word of typedWords(text)) {
    const length = runes(word)
    if (length < minLength) {
      return { words: list, added: [], already: [], problem: `“${word}” is too short: a word needs at least ${minLength} characters, or it pings on almost every message.` }
    }
    if (length > maxLength) {
      return { words: list, added: [], already: [], problem: `A word can be at most ${maxLength} characters.` }
    }
    if (words.some((kept) => sameWord(kept, word))) {
      already.push(word)
      continue
    }
    words.push(word)
    added.push(word)
  }
  if (words.length > maxWords) {
    return { words: list, added: [], already: [], problem: `You can keep at most ${maxWords} words. Remove one to add another.` }
  }
  return { words, added, already, problem: null }
}

export type Saver = { readonly want: (words: readonly string[]) => void }

export type SaverReport = {
  readonly saved: (words: readonly string[]) => void
  readonly failed: (error: unknown) => void
}

export function createSaver(save: (words: readonly string[]) => Promise<readonly string[]>, report: SaverReport): Saver {
  let wanted: readonly string[] | null = null
  let running = false
  const take = () => {
    const words = wanted
    wanted = null
    return words
  }
  const settled = () => wanted === null
  const drain = async () => {
    running = true
    for (let words = take(); words !== null; words = take()) {
      try {
        const saved = await save(words)
        if (settled()) {
          report.saved(saved)
        }
      } catch (error) {
        if (settled()) {
          report.failed(error)
        }
      }
    }
    running = false
  }
  return {
    want(words) {
      wanted = words
      if (!running) {
        void drain()
      }
    },
  }
}
