import { useState } from "react"

import { networkControls } from "@/core/presentation"
import type { NetworkStatus } from "@/protocol"

import { useSession } from "../kit"
import { toast } from "../primitives"

export function useNetworkSwitch(network: NetworkStatus): { readonly stopped: boolean; readonly busy: boolean; readonly toggle: () => void } {
  const session = useSession()
  const [busy, setBusy] = useState(false)
  const { stopped } = networkControls(network)
  const toggle = () => {
    setBusy(true)
    session
      .setConnected(network.id, stopped)
      .catch((error: unknown) => {
        toast.error(error instanceof Error ? error.message : `${network.name} did not change.`)
      })
      .finally(() => setBusy(false))
  }
  return { stopped, busy, toggle }
}
