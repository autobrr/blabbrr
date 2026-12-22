import type { registerSW } from "virtual:pwa-register"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { registerServiceWorker } from "./pwa"

type Options = Parameters<typeof registerSW>[0]

const plugin = vi.hoisted(() => ({ options: undefined as Options }))
vi.mock("virtual:pwa-register", () => ({ registerSW: (options: Options) => { plugin.options = options } }))

beforeEach(() => vi.stubEnv("PROD", true))
afterEach(() => {
  vi.unstubAllEnvs()
  Reflect.deleteProperty(navigator, "serviceWorker")
})

function openTab({ controlled, active }: { controlled: boolean; active: boolean }) {
  const container = Object.assign(new EventTarget(), { controller: controlled ? {} : null })
  Object.defineProperty(navigator, "serviceWorker", { configurable: true, value: container })
  const updated = vi.fn()
  registerServiceWorker(updated)
  plugin.options?.onRegisteredSW?.("sw.js", { active: active ? {} : null } as ServiceWorkerRegistration)
  return { updated, takeOver: () => container.dispatchEvent(new Event("controllerchange")) }
}

it("takes no first installation for an update, and the next worker for one", () => {
  const { updated, takeOver } = openTab({ controlled: false, active: false })
  takeOver()
  expect(updated).not.toHaveBeenCalled()
  takeOver()
  expect(updated).toHaveBeenCalledOnce()
})

it.each([
  ["a tab that the old worker controls", { controlled: true, active: true }],
  ["a hard reload that skipped the old worker", { controlled: false, active: true }],
])("reports a new worker to %s", (_, tab) => {
  const { updated, takeOver } = openTab(tab)
  expect(updated).not.toHaveBeenCalled()
  takeOver()
  expect(updated).toHaveBeenCalledOnce()
})

it("takes over the reload that the plugin would do", () => {
  const { updated } = openTab({ controlled: true, active: true })
  plugin.options?.onNeedReload?.()
  expect(updated).toHaveBeenCalledOnce()
})
