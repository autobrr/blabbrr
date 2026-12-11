import { Pencil, Plug, Plus, Trash2, Unplug } from "lucide-react"

import type { NetworkId, NetworkStatus } from "@/protocol"

import { useSessionState } from "../kit"
import { Button } from "../primitives"
import { useNetworkSwitch } from "./switch"

type Props = {
  readonly onAdd: () => void
  readonly onEdit: (network: NetworkId) => void
  readonly onRemove: (network: NetworkId) => void
}

const phases = {
  connecting: "Connecting",
  authenticating: "Signing in",
  joining: "Joining channels",
  ready: "Connected",
  waiting: "Reconnecting",
  stopped: "Switched off",
} as const

export function NetworkSettings({ onAdd, onEdit, onRemove }: Props) {
  const networks = useSessionState((state) => state.networks)
  return (
    <div className="network-settings">
      {networks.length === 0 ? (
        <p className="settings-hint">No networks yet. Add one and blabbrr connects, signs in and joins its channels.</p>
      ) : (
        <ul aria-label="Your networks">
          {networks.map((network) => (
            <li key={network.id}>
              <NetworkRow network={network} onEdit={() => onEdit(network.id)} onRemove={() => onRemove(network.id)} />
            </li>
          ))}
        </ul>
      )}
      <Button type="button" variant="outline" className="sm:justify-self-start" onClick={onAdd}>
        <Plus aria-hidden />
        Add a network
      </Button>
    </div>
  )
}

function NetworkRow({ network, onEdit, onRemove }: { readonly network: NetworkStatus; readonly onEdit: () => void; readonly onRemove: () => void }) {
  const power = useNetworkSwitch(network)
  return (
    <article className="network-card" aria-label={network.name} data-phase={network.phase}>
      <div className="network-card-name">
        <h3>{network.name}</h3>
        <p>
          <span className="phase-dot" aria-hidden />
          {phases[network.phase]}
          {network.nick !== "" && <> as {network.nick}</>}
        </p>
      </div>
      <div className="network-card-actions">
        <Button type="button" variant="ghost" size="sm" onClick={onEdit}>
          <Pencil aria-hidden />
          Edit
        </Button>
        <Button type="button" variant="ghost" size="sm" disabled={power.busy} aria-busy={power.busy} onClick={power.toggle}>
          {power.stopped ? <Plug aria-hidden /> : <Unplug aria-hidden />}
          {power.stopped ? "Connect" : "Disconnect"}
        </Button>
        <Button type="button" variant="ghost" size="sm" className="text-destructive" onClick={onRemove}>
          <Trash2 aria-hidden />
          Remove
        </Button>
      </div>
    </article>
  )
}

export function useNetworksSummary(): string {
  const counts = useSessionState((state) => `${state.networks.length}:${state.networks.filter((network) => network.phase === "stopped").length}`)
  const [total = 0, off = 0] = counts.split(":").map(Number)
  if (total === 0) {
    return "None yet"
  }
  const named = total === 1 ? "1 network" : `${total} networks`
  return off === 0 ? named : `${named}, ${off} switched off`
}
