import { applyScheme, paintKey } from "./boot"
import { resolveTarget, type Catalog, type Choice, type Mode, type Scheme, type Theme } from "@/core/presentation"

export type { Choice, Mode } from "@/core/presentation"
export { resolveTarget } from "@/core/presentation"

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
  let pendingChoice: { theme: string; mode: Mode } | null = null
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
      loading: loading ?? pendingChoice?.theme ?? null,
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
    void pending.then((loaded) => {
      if (loaded) ready.add(theme.id)
    })
    sheets.set(theme.id, pending)
    return pending
  }

  function paint(target: ReturnType<typeof resolveTarget>): void {
    const root = doc.documentElement
    root.dataset.theme = target.paint.theme
    if (target.paint.variation === null) {
      delete root.dataset.variation
    } else {
      root.dataset.variation = target.paint.variation
    }
    applyScheme(doc, target.paint.scheme)
    shown = target
    tintBrowser(doc)
  }

  function showChoice(): void {
    const saved = resolveTarget(catalog, choice, null, systemDark.matches)
    write(paintKey, JSON.stringify(saved.paint))
    show()
  }

  function show(): void {
    if (previewing === choice.theme) {
      previewing = null
    }
    const mine = ++turn
    const target = resolveTarget(catalog, choice, previewing, systemDark.matches)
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
      if (mine !== turn) {
        return
      }
      loading = null
      failed = loaded ? null : target.theme.id
      if (!loaded) previewing = null
      const current = resolveTarget(catalog, choice, previewing, systemDark.matches)
      if (current.theme.href === null || ready.has(current.theme.id)) paint(current)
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
      const owner = catalog.themes.find((entry) => entry.id === change.theme) ?? state.chosen
      const theme = owner.id
      const variation = owner.variations.find((entry) => entry.id === change.variation)?.id
      const next = { theme, mode: change.mode ?? choice.mode }
      const keep = () => {
        choice = { ...next, variations: variation === undefined ? choice.variations : { ...choice.variations, [theme]: variation } }
        write(choiceKey, JSON.stringify(choice))
        showChoice()
      }
      if (change.theme === undefined) {
        if (pendingChoice && change.mode !== undefined) pendingChoice.mode = change.mode
        keep()
        return
      }
      previewing = null
      pendingChoice = null
      if (owner.href === null || ready.has(theme)) {
        keep()
        return
      }
      pendingChoice = next
      show()
      void sheet(owner).then((loaded) => {
        if (pendingChoice !== next) return
        pendingChoice = null
        if (loaded) {
          keep()
        } else {
          failed = theme
          publish()
        }
      })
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
          pendingChoice = null
          choice = readChoice(catalog, event.newValue)
          showChoice()
        }
      }
      systemDark.addEventListener("change", onSystem)
      doc.defaultView?.addEventListener("storage", onStorage)
      showChoice()
      return () => {
        turn++
        pendingChoice = null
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
