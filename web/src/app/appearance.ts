import { catalog, previousAppearance, textSizeFor } from "@/core/presentation"
import type { Session, SessionOptions } from "@/core/session"
import type { AppearanceSource } from "@/ui/theme"

const prefix = "blabbrr.appearance:"
const legacyKeys = ["snug.theme", "snug.text", "blabbrr.chatFont", "snug.paint"] as const

type Store = NonNullable<SessionOptions["appearance"]>

export function appearanceStore(view: Window): Store {
  const unsaved = new Map<string, string | null>()

  const text = (key: string) => {
    const waiting = unsaved.get(key)
    if (waiting !== undefined) return waiting
    try {
      return view.localStorage.getItem(key)
    } catch {
      return null
    }
  }

  const put = (key: string, value: string | null) => {
    try {
      if (value === null) view.localStorage.removeItem(key)
      else view.localStorage.setItem(key, value)
      unsaved.delete(key)
      return true
    } catch {
      unsaved.set(key, value)
      return false
    }
  }

  const parsed = (value: string | null): unknown => {
    if (value === null) return null
    try {
      return JSON.parse(value) as unknown
    } catch {
      return null
    }
  }

  const legacy = () => {
    const theme = parsed(text("snug.theme"))
    const choices = previousAppearance(catalog, {
      ...(typeof theme === "object" ? theme : {}), size: parsed(text("snug.text")), font: text("blabbrr.chatFont") ?? undefined,
    })
    return choices && { choices }
  }

  return {
    read: (key) => parsed(text(prefix + key)) ?? (key === "legacy" ? legacy() : null),
    write(key, value) {
      const saved = put(prefix + key, value === null ? null : JSON.stringify(value))
      if (key === "legacy" && !saved) for (const old of legacyKeys) put(old, null)
      return saved
    },
    follow(changed) {
      const elsewhere = ({ key }: StorageEvent) => {
        if (key === null) unsaved.clear()
        else if (key.startsWith(prefix)) unsaved.delete(key)
        else return
        changed()
      }
      view.addEventListener("storage", elsewhere)
      return () => view.removeEventListener("storage", elsewhere)
    },
    async exclusive(run) {
      if (!("locks" in view.navigator)) {
        run()
        return
      }
      await view.navigator.locks.request(prefix + "offer", run)
    },
  }
}

export function appearanceSource(session: Session): AppearanceSource {
  return {
    getState: () => session.getState().appearance,
    subscribe: session.subscribe,
    choose: session.chooseAppearance,
    painted: session.paintedAppearance,
  }
}

export function followTextSize(root: HTMLElement, session: Session) {
  let shown: string | null = null
  const show = () => {
    const size = textSizeFor(session.getState().appearance.choices.size)
    if (size === shown) return
    shown = size
    if (size === "default") delete root.dataset.text
    else root.dataset.text = size
  }
  show()
  return session.subscribe(show)
}
