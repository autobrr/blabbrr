import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react"

export function useMediaQuery(query: string): boolean {
  const list = useMemo(() => window.matchMedia(query), [query])
  const subscribe = useCallback((notify: () => void) => {
    list.addEventListener("change", notify)
    return () => list.removeEventListener("change", notify)
  }, [list])
  return useSyncExternalStore(subscribe, () => list.matches)
}

export function useDebounced<T>(value: T, delayMs: number): T {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), delayMs)
    return () => clearTimeout(timer)
  }, [value, delayMs])
  return settled
}
