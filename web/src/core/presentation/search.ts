import type { BufferId, SearchQuery } from "@/protocol"

export type SearchScope = "here" | "everywhere" | "mentions"

export function searchPlan(text: string, room: BufferId | null, wanted: string, move = 0) {
  const places: readonly SearchScope[] = room === null ? ["everywhere", "mentions"] : ["here", "everywhere", "mentions"]
  const current = places.find((place) => place === wanted) ?? "everywhere"
  const where = places[(places.indexOf(current) + move + places.length) % places.length] ?? "everywhere"
  const asked = (where === "mentions" ? "is:mention " + text.trim() : text).trim()
  return { places, where, asked, inside: where === "here" ? room : null }
}

export function filters(query: SearchQuery, place: SearchScope): string[] {
  return [
    ...query.from.map((nick) => `from ${nick}`),
    ...query.in.map((name) => `in ${name}`),
    ...query.excluded.map((term) => `without "${term}"`),
    ...(query.hasLink ? ["with a link"] : []),
    ...(query.mentions && place !== "mentions" ? ["mentions you"] : []),
    ...(query.after === undefined ? [] : [`after ${new Date(query.after).toLocaleDateString()}`]),
    ...(query.before === undefined ? [] : [`before ${new Date(query.before).toLocaleDateString()}`]),
  ]
}

export const searchTips: ReadonlyArray<{ example: string; meaning: string }> = [
  { example: "from:zeph", meaning: "what one nick said" },
  { example: "in:#help", meaning: "one channel" },
  { example: '"whole words"', meaning: "only those words, in that order" },
  { example: "-word", meaning: "leave out a word" },
  { example: "has:link", meaning: "lines with a link" },
  { example: "after:7d", meaning: "the last 7 days, or a date" },
]
