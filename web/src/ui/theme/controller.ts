import { applyScheme } from "./boot"
import { resolveTarget, themeChoice, type AppearanceChoices, type Catalog, type Choice, type Mode, type Scheme, type Theme } from "@/core/presentation"

export type { Choice, Mode } from "@/core/presentation"
export { resolveTarget } from "@/core/presentation"

export type ThemeState = {
  readonly choice: Choice
  readonly chosen: Theme
  readonly shown: Theme
  readonly scheme: Scheme
  readonly system: Scheme
  readonly variation: string | null
  readonly canEditAccent: boolean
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

export type AppearanceSource = {
  readonly getState: () => { readonly owner: number; readonly choices: AppearanceChoices; readonly own: AppearanceChoices }
  readonly subscribe: (listener: () => void) => () => void
  readonly choose: (change: AppearanceChoices) => void
  readonly painted: (paint: unknown) => void
}

export type ThemeEnvironment = {
  readonly document: Document
  readonly source: AppearanceSource
  readonly systemDark: Pick<MediaQueryList, "matches" | "addEventListener" | "removeEventListener">
  readonly catalog: Catalog
  readonly sheetTimeoutMs?: number
}

const defaultSheetTimeoutMs = 8000

export function createThemeController(env: ThemeEnvironment): ThemeController {
  const { document: doc, source, systemDark, catalog } = env
  const listeners = new Set<() => void>()
  const sheets = new Map<string, Promise<boolean>>()
  const ready = new Set<string>()
  let kept = source.getState()
  let choice = themeChoice(catalog, kept.choices)
  let pendingChoice: { theme: string; change: AppearanceChoices } | null = null
  let previewing: string | null = null
  let shown = resolveTarget(catalog, choice, null, systemDark.matches)
  let loading: string | null = null
  let failed: string | null = null
  let turn = 0
  let state = snapshot()

  function snapshot(): ThemeState {
    const chosen = resolveTarget(catalog, choice, null, systemDark.matches)
    return {
      choice,
      chosen: chosen.theme,
      shown: shown.theme,
      scheme: shown.scheme,
      system: systemDark.matches ? "dark" : "light",
      variation: shown.variation,
      canEditAccent: shown.theme.id === chosen.theme.id || shown.theme.id === previewing,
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

  function loaded(theme: Theme): boolean {
    return theme.href === null || ready.has(theme.id)
  }

  function rememberPaint(): void {
    const { theme, paint } = resolveTarget(catalog, choice, null, systemDark.matches)
    if (loaded(theme)) source.painted(paint)
  }

  function follow(): void {
    const next = source.getState()
    if (next === kept) return
    const replaced = next.owner !== kept.owner
    const resumed = kept.own.theme !== undefined && next.own.theme === undefined
    const elsewhere = next.own.theme !== undefined && next.own.theme !== kept.own.theme && themeChoice(catalog, next.choices).theme !== choice.theme
    if (replaced || resumed || elsewhere) pendingChoice = null
    if (replaced) previewing = null
    kept = next
    choice = themeChoice(catalog, next.choices)
    if (replaced) paint(resolveTarget(catalog, choice, catalog.themes[0].id, systemDark.matches))
    show()
    rememberPaint()
  }

  function keep(change: AppearanceChoices): void {
    const before = turn
    source.choose(change)
    follow()
    if (turn === before) show()
  }

  function show(): void {
    if (previewing === choice.theme) {
      previewing = null
    }
    const mine = ++turn
    const target = resolveTarget(catalog, choice, previewing, systemDark.matches)
    if (loaded(target.theme)) {
      loading = null
      failed = null
      paint(target)
      publish()
      return
    }
    loading = target.theme.id
    publish()
    void sheet(target.theme).then((arrived) => {
      if (mine !== turn) {
        return
      }
      loading = null
      failed = arrived ? null : target.theme.id
      if (!arrived) previewing = null
      const current = resolveTarget(catalog, choice, previewing, systemDark.matches)
      if (loaded(current.theme)) paint(current)
      rememberPaint()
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
      const mode = change.mode === undefined ? {} : { mode: change.mode }
      const variations = variation === undefined ? {} : { variations: { [theme]: variation } }
      if (change.theme === undefined) {
        if (pendingChoice) pendingChoice.change = { ...pendingChoice.change, ...mode }
        keep({ ...mode, ...variations })
        return
      }
      previewing = null
      pendingChoice = null
      const accentOnly = change.variation !== undefined && theme === state.chosen.id
      const next = { theme, change: { ...(accentOnly ? {} : { theme }), ...mode, ...variations } }
      if (loaded(owner)) {
        keep(next.change)
        return
      }
      pendingChoice = next
      show()
      void sheet(owner).then((arrived) => {
        if (pendingChoice !== next) return
        pendingChoice = null
        if (arrived) {
          keep(next.change)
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
      systemDark.addEventListener("change", onSystem)
      const unfollow = source.subscribe(follow)
      show()
      rememberPaint()
      return () => {
        turn++
        pendingChoice = null
        systemDark.removeEventListener("change", onSystem)
        unfollow()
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
