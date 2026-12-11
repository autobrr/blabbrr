import { registerSW } from "virtual:pwa-register"

export function registerServiceWorker() {
  if (import.meta.env.PROD && "serviceWorker" in navigator) {
    registerSW({ immediate: true })
  }
}
