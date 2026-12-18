import data from "./emoji.txt?raw"

export type Entry = {
  group: number
  base: string
  name: string
  aliases: string[]
  words: string[]
  keywords: string[]
  variants: string[] | undefined
}

function catalog() {
  const aliases = new Map<string, Entry>()
  const rows = new Map<string, Entry>()
  for (const line of data.trimEnd().split("\n")) {
    const [group, base = "", name = "", codes = "", tags = "", skins] = line.split("\t")
    const names = codes.split(" ")
    const variants = skins?.split(" ")
    const words = [...new Set((name.toLowerCase() + " " + codes).split(/[ _-]/))]
    const row = { group: Number(group), base, name, aliases: names, words, keywords: tags.split(" "), variants }
    for (const alias of names) aliases.set(alias, row)
    rows.set(base, row)
  }
  return { rows, aliases }
}

let index: ReturnType<typeof catalog> | undefined
export function emojiCatalog() {
  return index ??= catalog()
}

export type EmojiCatalog = typeof emojiCatalog
