import { registerSW } from "virtual:pwa-register"

export function registerServiceWorker(updated: () => void) {
  if (!import.meta.env.PROD || !("serviceWorker" in navigator)) return
  const worker = navigator.serviceWorker
  let controlled = worker.controller !== null
  worker.addEventListener("controllerchange", () => {
    if (controlled) updated()
    controlled = true
  })
  registerSW({
    immediate: true,
    onNeedReload: updated,
    onRegisteredSW: (_, registration) => { controlled ||= !!registration?.active },
  })
}
