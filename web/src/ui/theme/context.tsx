import { createContext, use, useSyncExternalStore, type ReactNode } from "react"

import type { ChatFontController } from "./chatFont"
import type { ThemeController, ThemeState } from "./controller"

type Controllers = { readonly controller: ThemeController; readonly chatFont: ChatFontController }

const ThemeContext = createContext<Controllers | null>(null)

export function ThemeProvider({ controllers, children }: { controllers: Controllers; children: ReactNode }) {
  return <ThemeContext value={controllers}>{children}</ThemeContext>
}

function useControllers(): Controllers {
  const controllers = use(ThemeContext)
  if (controllers === null) {
    throw new Error("ThemeProvider is missing above this component")
  }
  return controllers
}

export function useThemeController(): ThemeController {
  return useControllers().controller
}

export function useThemeState(): ThemeState {
  const controller = useThemeController()
  return useSyncExternalStore(controller.subscribe, controller.getState)
}

export function useChatFont() {
  const { chatFont } = useControllers()
  const state = useSyncExternalStore(chatFont.subscribe, chatFont.getState)
  return { ...state, controller: chatFont }
}
