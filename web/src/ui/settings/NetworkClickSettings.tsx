import { useId } from "react"

import { networkClicks, type NetworkClick } from "@/protocol"

import { useSession, useSessionState } from "../kit"
import { ToggleGroup, ToggleGroupItem } from "../primitives"

const choices: Readonly<Record<NetworkClick, string>> = { messages: "Opens server messages", fold: "Collapses its channels" }

function isClick(value: string): value is NetworkClick {
  return (networkClicks as readonly string[]).includes(value)
}

export function NetworkClickSettings() {
  const session = useSession()
  const click = useSessionState((state) => state.preferences.networkClick)
  const problem = useSessionState((state) => state.preferencesProblem)
  const headingId = useId()
  const hintId = useId()
  return (
    <div className="setting" role="group" aria-labelledby={headingId} aria-describedby={hintId}>
      <h3 id={headingId}>Clicking a network’s name</h3>
      <p id={hintId} className="settings-hint">
        The other choice stays in the network’s menu, one right-click away. This applies on all your devices.
      </p>
      <ToggleGroup
        type="single"
        variant="outline"
        className="w-full"
        aria-label="Clicking a network’s name"
        value={click}
        onValueChange={(value) => {
          if (isClick(value)) {
            session.changePreferences({ networkClick: value })
          }
        }}
      >
        {networkClicks.map((choice) => (
          <ToggleGroupItem key={choice} value={choice} className="flex-1">
            {choices[choice]}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      <p className="form-error" role="alert" data-shown={problem === null ? undefined : ""}>
        {problem}
      </p>
    </div>
  )
}
