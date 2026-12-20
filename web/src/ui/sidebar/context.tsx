import { createContext, use, type ReactNode } from "react"

import { sidebarFor } from "@/core/presentation"
import { useSessionState } from "../kit"

function useGroups() {
  const networks = useSessionState(state => state.networks)
  const buffers = useSessionState(state => state.buffers)
  const active = useSessionState(state => state.active)
  const gather = useSessionState(state => state.preferences.gatherMuted)
  return { networks, buffers, active, gather, groups: sidebarFor(networks, buffers, active, gather) }
}

const SidebarContext = createContext<ReturnType<typeof useGroups> | null>(null)

export function SidebarProvider({ children }: { children: ReactNode }) {
  const value = useGroups()
  return <SidebarContext value={value}>{children}</SidebarContext>
}

export function useSidebar() {
  const data = use(SidebarContext)
  if (!data) throw new Error("SidebarProvider is missing above this component")
  return data
}
