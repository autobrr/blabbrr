import { Plus } from "lucide-react"

import { groupLabels, networkControls } from "@/core/presentation"
import type { NetworkId, NetworkStatus } from "@/protocol"

import { networkIcons, useSessionState } from "../kit"
import { Button } from "../primitives"
import { useNetworkSwitch } from "./switch"

type Props = {
  readonly onAdd: () => void
  readonly onEdit: (network: NetworkId) => void
  readonly onRemove: (network: NetworkId) => void
}

export function NetworkSettings({ onAdd, onEdit, onRemove }: Props) {
  const networks = useSessionState((state) => state.networks)
  return (
    <div className="network-settings">
      {networks.length === 0 ? (
        <p className="settings-hint">No networks yet. Add one and blabbrr connects, signs in and joins its channels.</p>
      ) : (
        <ul aria-label={groupLabels.networks}>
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
  const controls = networkControls(network)
  const run = { edit: onEdit, connect: power.toggle, disconnect: power.toggle, remove: onRemove }
  return (
    <article className="network-card" data-network={network.id} aria-label={network.name} data-phase={network.phase}>
      <div className="network-card-name">
        <h3>{network.name}</h3>
        <p title={controls.tooltip}>
          <span className="phase-dot" data-dot={controls.dot} aria-hidden />
          {controls.status}
        </p>
      </div>
      <div className="network-card-actions">
        {controls.actions.map(({ command, label, destructive }) => {
          const Icon = networkIcons[command]
          const isPower = command === controls.power.command
          const busy = isPower ? power.busy : undefined
          return (
            <Button
              key={isPower ? "power" : command}
              type="button"
              variant="ghost"
              size="sm"
              className={destructive ? "text-destructive" : undefined}
              disabled={busy}
              aria-busy={busy}
              onClick={run[command]}
            >
              <Icon aria-hidden />
              {label}
            </Button>
          )
        })}
      </div>
    </article>
  )
}
