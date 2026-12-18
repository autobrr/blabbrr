import type { EmojiCatalog, Entry } from "@/core/emoji"

import { isCommand } from "./command"

function glyph(row: Entry, tone: number) {
  return row.variants?.[tone - 1] ?? row.base
}

function near(value: string, query: string) {
  if (Math.abs(value.length - query.length) > 1) return false
  let i = 0
  while (i < query.length && value[i] === query[i]) i++
  return value.slice(i + Number(value.length >= query.length)) === query.slice(i + Number(value.length <= query.length))
}

function rank(row: Entry, query: string, terms: string[]) {
  if (row.aliases.includes(query)) return 0
  if (row.aliases.some(alias => alias.startsWith(query))) return 1
  let tier = 2
  for (const term of terms) {
    if (row.words.some(word => word.startsWith(term))) continue
    if (!row.keywords.some(tag => tag.startsWith(term))) {
      tier = -1
      break
    }
    tier = 3
  }
  if (tier !== -1) return tier
  if (query.length >= 4 && row.aliases.some(alias => near(alias, query))) return 4
  return -1
}

function matchesFor(entries: EmojiCatalog, query: string, recent: readonly string[]) {
  const terms = query.split(/\s+/)
  const recentOrder = new Map(recent.map((base, i) => [base, i]))
  const matches = []
  for (const row of entries().rows.values()) {
    const tier = rank(row, query, terms)
    if (tier !== -1) matches.push({ row, tier, order: recentOrder.get(row.base) ?? recent.length })
  }
  matches.sort((a, b) => a.tier - b.tier || a.order - b.order)
  return matches
}

const groups = [
  ["Smileys & emotion", "😀"], ["People & body", "👋"], null, ["Animals & nature", "🐻"],
  ["Food & drink", "🍎"], ["Travel & places", "🚗"], ["Activities", "⚽"], ["Objects", "💡"], ["Symbols", "❤️"], ["Flags", "🏁"],
] as const

function choice(row: Entry, tone: number) {
  const code = row.aliases[0] ?? ""
  return { base: row.base, code, name: row.name, glyph: glyph(row, tone), title: row.name + "  :" + code + ":" }
}

export function emojiPicker(entries: EmojiCatalog, search: string, category: number, recent: readonly string[], tone: number) {
  const { rows } = entries()
  const query = search.trim().toLowerCase().replace(/^:|:$/g, "")
  const sections: (readonly [string, string] | null)[] = [...groups]
  if (recent.length) sections[0] = ["Recent & smileys", "🕘"]
  const categories = query ? [] : sections.flatMap((group, id) =>
    group ? [{ id, label: group[0], icon: group[1], selected: category === id }] : [])
  const labels = ["Default", "Light", "Medium-light", "Medium", "Medium-dark", "Dark"] as const
  const thumb = rows.get("👍")
  const tones = ([0, 1, 2, 3, 4, 5] as const).map(id => ({
    id, label: labels[id], glyph: thumb ? glyph(thumb, id) : "👍", selected: id === tone,
  }))
  const items = []
  if (query) {
    for (const { row } of matchesFor(entries, query, recent)) items.push(choice(row, tone))
  } else if (category === 0) {
    const seen = new Set(recent)
    for (const base of seen) {
      const row = rows.get(base)
      if (row) items.push(choice(row, tone))
    }
    for (const row of rows.values()) if (row.group === 0 && !seen.has(row.base)) items.push(choice(row, tone))
  } else {
    for (const row of rows.values()) if (row.group === category) items.push(choice(row, tone))
  }
  return { categories, tones, items, heading: query ? "Search results" : sections[category]?.[0], empty: "No emoji found" }
}

function allowed(text: string, start: number) {
  if (isCommand(text)) return false
  let width = 0
  for (const [run] of text.slice(0, start).matchAll(/`+/g)) {
    if (width === 0) width = run.length
    else if (width === run.length) width = 0
  }
  return width === 0
}

export function emojiAt(text: string, caret: number) {
  const match = /(?:^|\s):([a-z0-9_+-]{2,})$/i.exec(text.slice(0, caret))
  const stem = match?.[1]
  if (!stem) return null
  const start = caret - stem.length - 1
  if (!allowed(text, start)) return null
  const suffix = /^[a-z0-9_+-]*:?/i.exec(text.slice(caret))?.[0] ?? ""
  return { start, end: caret + suffix.length, stem: stem.toLowerCase() }
}

export function closedEmojiAt(text: string, caret: number) {
  if (text[caret - 1] !== ":") return null
  const code = /(?:^|\s):([a-z0-9_+-]+):$/i.exec(text.slice(0, caret))?.[1]
  if (!code) return null
  const start = caret - code.length - 2
  return allowed(text, start) ? { start, code: code.toLowerCase() } : null
}

export function emojiSuggestions(entries: EmojiCatalog, text: string, caret: number, recent: readonly string[], tone: number) {
  const token = emojiAt(text, caret)
  if (!token) return null
  const { start, stem } = token
  const options = matchesFor(entries, stem, recent).slice(0, 8).map(({ row }) => {
    const { base, glyph, code, name } = choice(row, tone)
    const alias = row.aliases.find(value => value.startsWith(stem)) ?? row.aliases.find(value => value.includes(stem)) ?? code
    const nick = ":" + alias + ":"
    const at = nick.indexOf(stem)
    return {
      nick, base, glyph, mark: null, activity: at < 0 ? name : null,
      highlight: at < 0 ? null : { before: nick.slice(0, at), text: stem, after: nick.slice(at + stem.length) },
    }
  })
  return options.length ? { start, key: `emoji:${start}:${stem}`, label: "Emoji", command: false, options, note: null } : null
}

const faces = new Map([
  [":D", "😄"], [":-D", "😄"], [":)", "🙂"], [":-)", "🙂"], [";)", "😉"], [";-)", "😉"],
  [":(", "🙁"], [":-(", "🙁"], ["<3", "❤️"], [":P", "😛"], [":-P", "😛"],
])

export type EmojiAction =
  | { kind: "input" | "paste" | "composition" | "undo" | "send" }
  | { kind: "pick"; base: string }
  | { kind: "insert"; base: string; start: number }

type Preferences = { emojiTone: number; emoticons: boolean }
type Pending = { text: string; caret: number } & (
  | { kind: "undo"; literal: string; position: number }
  | { kind: "face"; start: number; base: string }
)

export function createEmojiEditor() {
  const pending = new Map<number, Pending>()
  return (room: number, text: string, caret: number, action: EmojiAction, prefs: Preferences, recent: readonly string[], entries?: EmojiCatalog) => {
    const last = pending.get(room)
    pending.delete(room)
    function replace(start: number, end: number, base: string) {
      const row = entries?.().rows.get(base)
      const before = text.slice(0, start) + (row ? glyph(row, prefs.emojiTone) : base)
      const next = { text: before + text.slice(end), caret: before.length + caret - Math.min(caret, end) }
      if (action.kind === "input") pending.set(room, { kind: "undo", ...next, literal: text, position: caret })
      return { ...next, recent: [base, ...recent.filter(value => value !== base)].slice(0, 32) }
    }
    if (action.kind === "undo") {
      return last?.kind === "undo" && last.text === text && last.caret === caret
        ? { text: last.literal, caret: last.position, recent: null } : null
    }
    if (action.kind === "insert") return replace(action.start, caret, action.base)
    if (action.kind === "pick") {
      const token = emojiAt(text, caret)
      return token && replace(token.start, token.end, action.base)
    }
    if (action.kind === "send") {
      return prefs.emoticons && last?.kind === "face" && last.text === text
        ? replace(last.start, last.caret, last.base) : null
    }
    if (action.kind !== "input") return null
    const before = text.slice(0, caret)
    const closed = closedEmojiAt(text, caret)
    if (closed) {
      const row = entries?.().aliases.get(closed.code)
      if (row) return replace(closed.start, caret, row.base)
    }
    if (!prefs.emoticons) return null
    if (last?.kind === "face" && last.caret + 1 === caret && /[\s!?,.;]$/.test(before) &&
        last.text === text.slice(0, caret - 1) + text.slice(caret)) return replace(last.start, last.caret, last.base)
    const face = /(?:^|\s)([:;<]\S{1,2})$/.exec(before)?.[1]
    const base = face && faces.get(face)
    if (base && (!text[caret] || /[\s!?,.;]/.test(text[caret]))) {
      const start = caret - face.length
      if (allowed(text, start)) pending.set(room, { kind: "face", text, caret, start, base })
    }
    return null
  }
}
