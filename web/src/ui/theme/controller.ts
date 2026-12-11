import { paintKey, type Paint } from "./boot"
import type { Catalog, Scheme, Theme } from "./catalog"

export type Mode = "system" | Scheme

export type Choice = {
  readonly theme: string
  readonly mode: Mode
  readonly variations: Readonly<Record<string, string>>
}

export type ThemeState = {
  readonly choice: Choice
  readonly chosen: Theme
  readonly shown: Theme
  readonly scheme: Scheme
  readonly system: Scheme
  readonly variation: string | null
  readonly loading: string | null
  readonly failed: string | null
}

export type ThemeController = {
  readonly subscribe: (listener: () => void) => () => void
  readonly getState: () => ThemeState
  readonly choose: (change: { readonly theme?: string; readonly mode?: Mode; readonly variation?: string }) => void
  readonly preview: (theme: string | null) => void
  readonly start: () => () => void
}

export type ThemeEnvironment = {
  readonly document: Document
  readonly storage: Pick<Storage, "getItem" | "setItem"> | null
  readonly systemDark: Pick<MediaQueryList, "matches" | "addEventListener" | "removeEventListener">
  readonly catalog: Catalog
  readonly sheetTimeoutMs?: number
}

export const choiceKey = "snug.theme"

const defaultSheetTimeoutMs = 8000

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

export function readChoice(catalog: Catalog, stored: string | null): Choice {
  const fallback: Choice = { theme: catalog.themes[0].id, mode: "system", variations: {} }
  if (stored === null) {
    return fallback
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(stored)
  } catch {
    return fallback
  }
  if (typeof parsed !== "object" || parsed === null) {
    return fallback
  }
  const fields = parsed as Record<string, unknown>
  const theme = catalog.themes.find((entry) => entry.id === fields.theme)
  const mode = fields.mode === "light" || fields.mode === "dark" ? fields.mode : "system"
  const variations: Record<string, string> = {}
  if (typeof fields.variations === "object" && fields.variations !== null) {
    for (const [id, variation] of Object.entries(fields.variations)) {
      if (typeof variation === "string" && catalog.themes.some((entry) => entry.id === id && entry.variations.some((known) => known.id === variation))) {
        variations[id] = variation
      }
    }
  }
  return { theme: theme?.id ?? fallback.theme, mode, variations }
}

export function createThemeController(env: ThemeEnvironment): ThemeController {
  const { document: doc, storage, systemDark, catalog } = env
  const listeners = new Set<() => void>()
  const sheets = new Map<string, Promise<boolean>>()
  const ready = new Set<string>()
  let choice = readChoice(catalog, read(choiceKey))
  let previewing: string | null = null
  let shown = resolveTarget(catalog, choice, null, systemDark.matches)
  let loading: string | null = null
  let failed: string | null = null
  let turn = 0
  let state = snapshot()

  function read(key: string): string | null {
    try {
      return storage?.getItem(key) ?? null
    } catch {
      return null
    }
  }

  function write(key: string, value: string): void {
    try {
      storage?.setItem(key, value)
    } catch {
      return
    }
  }

  function snapshot(): ThemeState {
    const chosen = resolveTarget(catalog, choice, null, systemDark.matches)
    return {
      choice,
      chosen: chosen.theme,
      shown: shown.theme,
      scheme: shown.scheme,
      system: systemDark.matches ? "dark" : "light",
      variation: shown.variation,
      loading,
      failed,
    }
  }

  function publish(): void {
    state = snapshot()
    for (const listener of listeners) {
      listener()
    }
  }

  function sheet(theme: Theme): Promise<boolean> {
    if (theme.href === null) {
      return Promise.resolve(true)
    }
    const known = sheets.get(theme.id)
    if (known !== undefined) {
      return known
    }
    const href = theme.href
    const pending = new Promise<boolean>((resolve) => {
      const adopted = doc.querySelector<HTMLLinkElement>(`link[data-theme-sheet="${theme.id}"]`)
      const link = adopted ?? doc.createElement("link")
      if (adopted !== null && adopted.sheet !== null) {
        resolve(true)
        return
      }
      const settle = (loaded: boolean) => {
        clearTimeout(timer)
        link.removeEventListener("load", onLoad)
        link.removeEventListener("error", onError)
        if (!loaded) {
          link.remove()
          sheets.delete(theme.id)
        }
        resolve(loaded)
      }
      const onLoad = () => settle(true)
      const onError = () => settle(false)
      const timer = setTimeout(onError, env.sheetTimeoutMs ?? defaultSheetTimeoutMs)
      link.addEventListener("load", onLoad)
      link.addEventListener("error", onError)
      if (adopted === null) {
        link.rel = "stylesheet"
        link.href = href
        link.dataset.themeSheet = theme.id
        doc.head.append(link)
      }
    })
    sheets.set(theme.id, pending)
    return pending
  }

  function paint(target: Target): void {
    const root = doc.documentElement
    root.dataset.theme = target.paint.theme
    if (target.paint.variation === null) {
      delete root.dataset.variation
    } else {
      root.dataset.variation = target.paint.variation
    }
    doc.querySelector('meta[name="color-scheme"]')?.setAttribute("content", target.paint.scheme)
    shown = target
    tintBrowser(doc)
  }

  function show(): void {
    if (previewing === choice.theme) {
      previewing = null
    }
    const mine = ++turn
    const target = resolveTarget(catalog, choice, previewing, systemDark.matches)
    if (previewing === null) {
      write(paintKey, JSON.stringify(target.paint))
    }
    if (target.theme.href === null || ready.has(target.theme.id)) {
      loading = null
      failed = null
      paint(target)
      publish()
      return
    }
    loading = target.theme.id
    publish()
    void sheet(target.theme).then((loaded) => {
      if (loaded) {
        ready.add(target.theme.id)
      }
      if (mine !== turn) {
        return
      }
      loading = null
      failed = loaded ? null : target.theme.id
      if (loaded) {
        paint(target)
      }
      publish()
    })
  }

  return {
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    getState: () => state,
    choose(change) {
      const theme = change.theme === undefined ? choice.theme : (catalog.themes.find((entry) => entry.id === change.theme)?.id ?? choice.theme)
      const owner = catalog.themes.find((entry) => entry.id === theme)
      const variation = owner?.variations.find((entry) => entry.id === change.variation)?.id
      choice = {
        theme,
        mode: change.mode ?? choice.mode,
        variations: variation === undefined ? choice.variations : { ...choice.variations, [theme]: variation },
      }
      if (change.theme !== undefined) {
        previewing = null
      }
      write(choiceKey, JSON.stringify(choice))
      show()
    },
    preview(theme) {
      const next = theme !== null && catalog.themes.some((entry) => entry.id === theme) ? theme : null
      if (next === previewing) {
        return
      }
      previewing = next
      show()
    },
    start() {
      const onSystem = () => {
        if (shown.paint.scheme === "light dark") {
          shown = { ...shown, scheme: systemDark.matches ? "dark" : "light" }
        }
        tintBrowser(doc)
        publish()
      }
      const onStorage = (event: StorageEvent) => {
        if (event.key === choiceKey) {
          choice = readChoice(catalog, event.newValue)
          show()
        }
      }
      systemDark.addEventListener("change", onSystem)
      doc.defaultView?.addEventListener("storage", onStorage)
      show()
      return () => {
        turn++
        systemDark.removeEventListener("change", onSystem)
        doc.defaultView?.removeEventListener("storage", onStorage)
      }
    },
  }
}

function tintBrowser(doc: Document): void {
  const view = doc.defaultView
  if (view === null || !("OffscreenCanvas" in view)) {
    return
  }
  const color = view.getComputedStyle(doc.body).backgroundColor
  const context = new view.OffscreenCanvas(1, 1).getContext("2d", { willReadFrequently: true })
  if (color === "" || context === null) {
    return
  }
  context.fillStyle = color
  context.fillRect(0, 0, 1, 1)
  const [red = 0, green = 0, blue = 0] = context.getImageData(0, 0, 1, 1).data
  const hex = `#${[red, green, blue].map((channel) => channel.toString(16).padStart(2, "0")).join("")}`
  for (const meta of doc.querySelectorAll('meta[name="theme-color"]')) {
    meta.setAttribute("content", hex)
  }
}
