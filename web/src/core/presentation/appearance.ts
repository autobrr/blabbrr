import type { Catalog, Scheme, Theme } from "./catalog"

type Paint = {
  readonly theme: string
  readonly sheet: boolean
  readonly variation: string | null
  readonly scheme: "light dark" | "light" | "dark"
}

export type Mode = "system" | Scheme

export type Choice = {
  readonly theme: string
  readonly mode: Mode
  readonly variations: Readonly<Record<string, string>>
}

type Target = { readonly theme: Theme; readonly scheme: Scheme; readonly variation: string | null; readonly paint: Paint }

export function resolveTarget(catalog: Catalog, choice: Choice, previewing: string | null, systemDark: boolean): Target {
  const fallback = catalog.themes[0]
  const wanted = previewing ?? choice.theme
  const theme = catalog.themes.find((entry) => entry.id === wanted) ?? fallback
  const pinned = theme.scheme === "both" ? (choice.mode === "system" ? null : choice.mode) : theme.scheme
  const stored = choice.variations[theme.id]
  const variation = theme.variations.find((entry) => entry.id === stored)?.id ?? theme.variations[0]?.id ?? null
  return {
    theme,
    scheme: pinned ?? (systemDark ? "dark" : "light"),
    variation,
    paint: { theme: theme.id, sheet: theme.href !== null, variation, scheme: pinned ?? "light dark" },
  }
}

export const appearance = {
  title: "Appearance",
  theme: "Theme",
  search: "Find a theme",
  hint: "Move through the list to try a theme on. It is kept when you pick it.",
  empty: "No theme has that name.",
  singleAccent: "One accent colour",
  inUse: "In use",
} as const

export const appearanceHeadings = { mode: "Color mode", accent: "Accent" } as const

export const appearanceKeys = [
  { keys: ["↑", "↓"], meaning: "try on" },
  { keys: ["Enter"], meaning: "keep" },
  { keys: ["Esc"], meaning: "go back" },
] as const

export function themeModes(theme: Theme, mode: Mode, system: Scheme) {
  const single = theme.scheme === "both" ? null : theme.scheme
  return {
    accents: `Accent colour of ${theme.name}`,
    locked: single !== null,
    selected: single ?? mode,
    restriction: single === null ? null : single === "dark" ? "Dark only" : "Light only",
    buttons: [
      { id: "system", label: `System (${system})` },
      { id: "light", label: "Light" },
      { id: "dark", label: "Dark" },
    ] as const,
  }
}

export function matchingThemes(score: (value: string, query: string, keywords: string[]) => number, themes: readonly Theme[], query: string) {
  return query === "" ? themes : themes.filter((theme) => score(theme.id, query, [theme.name]) > 0)
}
