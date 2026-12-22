import { sameVersion } from "@/protocol"

import { receivingAddress, uploadService, usable, type Route } from "../uploads"
import type { SessionState } from "./session"

export function routes({ localHosting, destinations }: Pick<SessionState, "localHosting" | "destinations">): Route[] {
  if (localHosting.status === "checking" || !destinations) return []
  const choices: Route[] = localHosting.limit > 0 ? [{ local: localHosting }] : []
  for (const external of destinations.destinations) if (usable(destinations, external)) choices.push({ external })
  return choices
}

export function available(route: Route, { localHosting, destinations }: SessionState) {
  if (!destinations) return false
  const d = route.external
  if (d) return destinations.destinations.some(next =>
    sameVersion(next.version, d.version) && next.service === d.service && next.uploadBase === d.uploadBase && receivingAddress(next) === receivingAddress(d) && next.region === d.region && next.readBase === d.readBase && usable(destinations, next))
  const saved = route.local
  if (localHosting.status === "checking") return true
  if (!localHosting.limit || saved.status !== localHosting.status) return false
  return saved.status !== "enabled" || (localHosting.status === "enabled" &&
    saved.readBase === localHosting.readBase && saved.configuration === localHosting.configuration)
}

export function uploadAccess(state: Pick<SessionState, "localHosting" | "destinations">): "ready" | "setup" | "off" {
  if (state.localHosting.status === "checking" || !state.destinations) return "off"
  if (routes(state).length) return "ready"
  return state.destinations.services.some(uploadService) ? "setup" : "off"
}
