import { useSyncExternalStore } from "react"

export type Stored<T> = {
  readonly useValue: () => T
  readonly read: () => T
  readonly write: (next: T) => void
}

export function stored<T>(key: string, decode: (value: unknown) => T, fallback: T): Stored<T> {
  const listeners = new Set<() => void>()
  let cache: { readonly raw: string | null; readonly value: T } = { raw: null, value: fallback }
  let unsaved: string | null = null

  const raw = (): string | null => {
    if (unsaved !== null) {
      return unsaved
    }
    try {
      return localStorage.getItem(key)
    } catch {
      return cache.raw
    }
  }

  const read = (): T => {
    const now = raw()
    if (now !== cache.raw) {
      cache = { raw: now, value: decoded(now) }
    }
    return cache.value
  }

  const decoded = (text: string | null): T => {
    if (text === null) {
      return fallback
    }
    try {
      return decode(JSON.parse(text))
    } catch {
      return fallback
    }
  }

  const subscribe = (listener: () => void): (() => void) => {
    listeners.add(listener)
    const elsewhere = (event: StorageEvent) => {
      if (event.key === key || event.key === null) {
        listener()
      }
    }
    addEventListener("storage", elsewhere)
    return () => {
      listeners.delete(listener)
      removeEventListener("storage", elsewhere)
    }
  }

  const write = (next: T): void => {
    const text = JSON.stringify(next)
    try {
      localStorage.setItem(key, text)
      unsaved = null
    } catch {
      unsaved = text
    }
    for (const listener of listeners) {
      listener()
    }
  }

  function useValue(): T {
    return useSyncExternalStore(subscribe, read)
  }

  return { useValue, read, write }
}
