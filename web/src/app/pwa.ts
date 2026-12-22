import { registerSW } from "virtual:pwa-register"

export function registerServiceWorker(updated: () => void) {
  if (import.meta.env.PROD && "serviceWorker" in navigator) {
    registerSW({ immediate: true, onNeedReload: updated })
  }
}
