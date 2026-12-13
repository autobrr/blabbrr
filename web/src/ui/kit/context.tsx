import { createContext, use, useEffect, useSyncExternalStore, type ReactNode } from "react"

import type { Alerts, AlertsState } from "@/core/alerts"
import type { Session, SessionState } from "@/core/session"
import type { Lookups } from "@/core/transport"

type Services = {
  readonly session: Session
  readonly lookups: Lookups
  readonly alerts: Alerts
  readonly onNotification: (jump: Session["jump"]) => () => void
}

const ServicesContext = createContext<Services | null>(null)

export function ServicesProvider({ services, children }: { services: Services; children: ReactNode }) {
  return <ServicesContext value={services}>{children}</ServicesContext>
}

function useServices(): Services {
  const services = use(ServicesContext)
  if (services === null) {
    throw new Error("ServicesProvider is missing above this component")
  }
  return services
}

export function useSession(): Session {
  return useServices().session
}

export function useNotificationJump(jump: Session["jump"]) {
  const { session, onNotification } = useServices()
  const synced = useSessionState((state) => state.synced)
  useEffect(() => {
    if (!synced) return
    return onNotification((id, message) => {
      if (session.getState().buffers.some((room) => room.id === id)) jump(id, message)
    })
  }, [jump, onNotification, session, synced])
}

export function useLookups(): Lookups {
  return useServices().lookups
}

export function useAlerts(): Alerts {
  return useServices().alerts
}

export function useAlertsState(): AlertsState {
  const alerts = useAlerts()
  return useSyncExternalStore(alerts.subscribe, alerts.getState)
}

export function useSessionState<T>(select: (state: SessionState) => T): T {
  const session = useSession()
  return useSyncExternalStore(session.subscribe, () => select(session.getState()))
}
