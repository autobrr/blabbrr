import { gofileRead, gofileUpload, sameVersion, validAddress, type Destination, type DestinationList } from "@/protocol"

import { receivingAddress, uploadService } from "../uploads"
import type { SessionState } from "./session"

type Hosting = SessionState["localHosting"]
export type Route = { local: Hosting; external?: undefined } | { external: Destination; local?: undefined }

export function usable(list: DestinationList, d: Destination) {
  const ready = d.service === "gofile"
    ? d.credential !== "unreadable" && d.uploadBase === gofileUpload && d.readBase === gofileRead
    : d.credential === "saved"
  return d.allowed && ready && !!uploadService(d.service) && list.services.includes(d.service) &&
    validAddress(d.uploadBase) && validAddress(receivingAddress(d)) && validAddress(d.readBase)
}

export function routes({ localHosting, destinations }: Pick<SessionState, "localHosting" | "destinations">): Route[] {
  if (localHosting.status === "checking") return []
  const choices: Route[] = localHosting.limit > 0 ? [{ local: localHosting }] : []
  for (const external of destinations.destinations) if (usable(destinations, external)) choices.push({ external })
  return choices
}

export function available(route: Route, { localHosting, destinations }: SessionState) {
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
  if (state.localHosting.status === "checking") return "off"
  if (routes(state).length) return "ready"
  return state.destinations.services.some(uploadService) ? "setup" : "off"
}
