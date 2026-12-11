import { createContext, use, useSyncExternalStore, type ReactNode } from "react"

import type { ThemeController, ThemeState } from "./controller"

const ThemeContext = createContext<ThemeController | null>(null)

export function ThemeProvider({ controller, children }: { controller: ThemeController; children: ReactNode }) {
  return <ThemeContext value={controller}>{children}</ThemeContext>
}

export function useThemeController(): ThemeController {
  const controller = use(ThemeContext)
  if (controller === null) {
    throw new Error("ThemeProvider is missing above this component")
  }
  return controller
}

export function useThemeState(): ThemeState {
  const controller = useThemeController()
  return useSyncExternalStore(controller.subscribe, controller.getState)
}
